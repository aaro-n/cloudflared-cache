package cache

import (
	"context"
	"sync"
	"time"
)

// recoveryReport counts objects registered and cleaned during one scan. It is
// diagnostic only; the rebuilt index is the authoritative result.
type recoveryReport struct {
	Registered      int
	RemovedMetadata int
	RemovedBodies   int
	RemovedTemp     int
	RemovedTrash    int
	CleanupFailures int
}

// store owns the in-memory index, readiness contract and T4d lease state.
// T4d still does not wire the store into the Engine.
type store struct {
	layout objectLayout
	fs     storeFS
	now    func() time.Time

	mu         sync.RWMutex
	recoverMu  sync.Mutex
	maintainMu sync.Mutex
	readyState bool
	closing    bool
	closed     bool
	index      *storeIndex
	report     recoveryReport
	lastErr    error

	activeRemovals int

	// T4d lease and generation state. All maps are guarded by mu.
	generations   map[indexKey]uint64
	writers       map[indexKey]*writeLease
	readRefs      map[indexKey]map[uint64]int
	pendingBodies map[indexKey]map[uint64]pendingDeletion
	retiredLedger map[ledgerID]*ledgerRecord
	storeFault    ledgerFault

	// T4e capacity state. All fields are guarded by mu.
	limits       storeLimits
	usage        int64
	reserved     int64
	writable     bool
	quotaBlocked bool
	trashRetry   map[string]int64
	bodyRetry    map[string]bodyDeletion

	// stateLog optionally reports writable state transitions. It is set once by
	// the Engine and must be a static logging callback that never re-enters the
	// store.
	stateLog func(writable bool, reason string)
}

func (s *store) setStateLog(fn func(bool, string)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.stateLog = fn
	s.mu.Unlock()
}

// storeLimits are the resolved capacity limits. Zero means unlimited/disabled.
type storeLimits struct {
	MaxSize       int64
	MaxObjectSize int64
	MinFreeBytes  int64
}

func newStore(layout objectLayout, fs storeFS, now func() time.Time) *store {
	return newStoreWithLimits(layout, fs, now, storeLimits{})
}

func newStoreWithLimits(layout objectLayout, fs storeFS, now func() time.Time, limits storeLimits) *store {
	if now == nil {
		now = time.Now
	}
	s := &store{
		layout: layout,
		fs:     fs,
		now:    now,
		index:  newStoreIndex(),
		limits: limits,
	}
	s.resetLeaseStateLocked()
	s.resetCapacityLocked()
	return s
}

// recover rebuilds the index from disk. The store is never ready while a scan
// runs and stays not ready if the scan fails. A failed scan drops any previous
// index so recovery cannot expose a partially rebuilt view.
func (s *store) recover(ctx context.Context) error {
	if s == nil {
		return errStoreFSInvalid
	}
	// Serialize scans so a second recover cannot overwrite lease state after
	// another scan has already published a ready index.
	s.recoverMu.Lock()
	defer s.recoverMu.Unlock()
	s.maintainMu.Lock()
	defer s.maintainMu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if len(s.writers) > 0 || len(s.readRefs) > 0 || s.activeRemovals > 0 || len(s.retiredLedger) > 0 {
		s.mu.Unlock()
		return errStoreBusy
	}
	s.readyState = false
	s.closing = false
	s.closed = false
	s.index = newStoreIndex()
	s.report = recoveryReport{}
	s.lastErr = nil
	s.resetLeaseStateLocked()
	s.resetCapacityLocked()
	s.mu.Unlock()

	if !s.fs.valid() {
		return s.fail(errStoreFSInvalid)
	}
	if err := ctx.Err(); err != nil {
		return s.fail(err)
	}

	index, report, err := recoverStore(ctx, s.fs, s.layout)
	if err != nil {
		return s.fail(err)
	}
	usage, trash, err := computeStoreUsage(index, s.fs, s.layout)
	if err != nil {
		return s.fail(err)
	}

	s.mu.Lock()
	s.index = index
	s.report = report
	s.lastErr = nil
	s.resetLeaseStateLocked()
	s.resetCapacityLocked()
	s.usage = usage
	s.trashRetry = trash
	for _, entry := range index.snapshot() {
		s.generations[indexKeyFor(entry.Identity)] = entry.Generation
	}
	s.readyState = true
	s.mu.Unlock()
	return nil
}

func (s *store) fail(err error) error {
	s.mu.Lock()
	s.index = newStoreIndex()
	s.report = recoveryReport{}
	s.lastErr = err
	s.resetLeaseStateLocked()
	s.resetCapacityLocked()
	s.readyState = false
	s.closing = false
	s.closed = false
	s.mu.Unlock()
	return err
}

func (s *store) ready() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readyState && s.storeFault == ledgerFaultNone
}

func (s *store) recoveryError() error {
	if s == nil {
		return errStoreFSInvalid
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.lastErr != nil {
		return s.lastErr
	}
	if s.storeFault != ledgerFaultNone {
		return errStoreLedgerFault
	}
	return nil
}

func (s *store) recoveryStats() recoveryReport {
	if s == nil {
		return recoveryReport{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.report
}

func (s *store) objectCount() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.index.len()
}

func (s *store) entry(id objectIdentity) (indexEntry, bool) {
	if s == nil {
		return indexEntry{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.index.lookup(id)
}
