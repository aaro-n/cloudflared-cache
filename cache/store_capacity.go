package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var (
	errCapacityExceeded   = errors.New("cache capacity exceeded")
	errFreeSpaceLow       = errors.New("cache free space below minimum")
	errDiskCheckFailed    = errors.New("cache disk space check failed")
	errStorageUnavailable = errors.New("cache storage unavailable")
)

func (s *store) resetCapacityLocked() {
	s.usage = 0
	s.reserved = 0
	s.writable = true
	s.quotaBlocked = false
	s.trashRetry = make(map[string]int64)
	s.bodyRetry = make(map[string]bodyDeletion)
}

func (s *store) writableState() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.writable
}

func (s *store) usageState() (usage, reserved int64) {
	if s == nil {
		return 0, 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.usage, s.reserved
}

// computeStoreUsage rebuilds the byte ledger from the recovered index and the
// trash directory. Temporary files are removed by recovery and are not counted.
func computeStoreUsage(index *storeIndex, fs storeFS, layout objectLayout) (int64, map[string]int64, error) {
	total := int64(0)
	for _, entry := range index.snapshot() {
		total += entry.BodyLength + entry.MetadataLength
	}
	trash := make(map[string]int64)
	err := walkStore(fs, layout.trashDir(), func(path string, entry os.DirEntry) error {
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := fs.stat(path)
		if err != nil {
			return err
		}
		trash[path] = info.Size()
		total += info.Size()
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return total, trash, nil
}

func effectiveMaxObjectSize(request, limit int64) int64 {
	switch {
	case request > 0 && limit > 0:
		if request < limit {
			return request
		}
		return limit
	case request > 0:
		return request
	default:
		return limit
	}
}

// estimateMetadataLength returns an upper bound for the serialized metadata
// envelope. The body length uses the reservation limit, whose decimal digits
// are at least as long as the actual length's, so the estimate covers any body
// up to bodyLimit.
func estimateMetadataLength(meta storedMetadata, bodyLimit int64) int64 {
	if bodyLimit > 0 {
		meta.BodyLength = bodyLimit
	}
	meta.BodySHA256 = strings.Repeat("0", 64)
	raw, err := json.Marshal(meta)
	if err != nil {
		return maxRecoveryMetadataBytes
	}
	return int64(len(raw))
}

func sumExceeds(usage, reserved, needed, limit int64) bool {
	if limit <= 0 {
		return false
	}
	if usage >= limit {
		return true
	}
	remaining := limit - usage
	if reserved >= remaining {
		return true
	}
	return needed > remaining-reserved
}

// reserveCommitCapacity checks max_size and MinFreeBytes, runs one eviction
// pass if needed, then reserves space for an in-flight commit. A rejection
// never writes files.
func (s *store) reserveCommitCapacity(ctx context.Context, needed int64) (int64, error) {
	return s.reserveCommitCapacityExcluding(ctx, needed, nil)
}

// reserveCommitCapacityExcluding is reserveCommitCapacity with an optional key
// that capacity enforcement must not evict. Ordinary writes pass nil.
func (s *store) reserveCommitCapacityExcluding(ctx context.Context, needed int64, exclude *indexKey) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if needed < 0 {
		needed = 0
	}
	// Advance any pending cleanup or writable recovery before deciding that
	// the store cannot accept a new write. This is a cheap state check when
	// there is no pending work and never runs an unconditional full scan.
	s.tryProductionMaintenance(ctx)
	enforceTried := false
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		s.mu.Lock()
		if !s.readyState {
			s.mu.Unlock()
			return 0, errStoreNotReady
		}
		if !s.writable {
			s.mu.Unlock()
			return 0, errStorageUnavailable
		}
		if s.limits.MaxSize > 0 && !enforceTried && sumExceeds(s.usage, s.reserved, needed, s.limits.MaxSize) {
			s.mu.Unlock()
			enforceTried = true
			if err := s.enforceCapacityExcluding(ctx, exclude); err != nil {
				return 0, err
			}
			continue
		}
		if s.limits.MaxSize > 0 && sumExceeds(s.usage, s.reserved, needed, s.limits.MaxSize) {
			s.mu.Unlock()
			return 0, errCapacityExceeded
		}
		if s.limits.MinFreeBytes > 0 {
			free, err := s.fs.freeBytes(s.layout.root)
			if err != nil {
				s.mu.Unlock()
				return 0, fmt.Errorf("%w: %v", errDiskCheckFailed, err)
			}
			required := uint64(s.limits.MinFreeBytes) + uint64(s.reserved) + uint64(needed)
			if free < required {
				s.mu.Unlock()
				return 0, errFreeSpaceLow
			}
		}
		s.reserved += needed
		s.mu.Unlock()
		return needed, nil
	}
}

func (s *store) settleReservationLocked(reserved int64) {
	s.reserved -= reserved
	if s.reserved < 0 {
		s.reserved = 0
	}
}

func (s *store) settleReservation(reserved int64) {
	s.mu.Lock()
	s.settleReservationLocked(reserved)
	s.mu.Unlock()
}

func (s *store) addUsageLocked(bytes int64) {
	if bytes > 0 {
		s.usage += bytes
	}
}

func (s *store) subUsageLocked(bytes int64) {
	if bytes <= 0 {
		return
	}
	s.usage -= bytes
	if s.usage < 0 {
		s.usage = 0
	}
}

// recordPublishErrorLocked distinguishes quota/space exhaustion from transient
// file-descriptor exhaustion. Only the former disables new writes.
func (s *store) recordPublishErrorLocked(err error) {
	wasWritable := s.writable
	reason := ""
	switch {
	case isQuotaError(err):
		s.writable = false
		s.quotaBlocked = true
		reason = "disk_quota"
	case isNoSpaceError(err):
		s.writable = false
		s.quotaBlocked = false
		reason = "disk_space"
	default:
		return
	}
	if wasWritable && s.stateLog != nil {
		s.stateLog(false, reason)
	}
}

// maintain retries pending deletions, attempts to re-enable writes after an
// ENOSPC (statfs) or EDQUOT (controlled write probe) stop, and enforces
// capacity. The probe runs outside store.mu so a hung filesystem does not
// stall cache reads. It remains the explicit full-maintenance entry point;
// lifecycle hooks use the same drain/recovery helpers under maintainMu.
func (s *store) maintain(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.maintainMu.Lock()
	defer s.maintainMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.drainPendingMaintenance(ctx); err != nil {
		return err
	}
	enforceErr := s.enforceCapacity(ctx)
	s.recoverWritable(ctx)
	return enforceErr
}

// drainPendingMaintenance retries uncertain metadata retirements, all queued
// body deletions (retired and ordinary), trash deletions, and retired body
// cleanup. Callers must hold maintainMu so shutdown serializes with it.
func (s *store) drainPendingMaintenance(ctx context.Context) error {
	if err := s.retryLedgerMetadata(ctx); err != nil {
		return err
	}

	s.mu.RLock()
	bodies := make([]bodyDeletion, 0, len(s.bodyRetry))
	for _, deletion := range s.bodyRetry {
		bodies = append(bodies, deletion)
	}
	trash := make([]string, 0, len(s.trashRetry))
	for path := range s.trashRetry {
		trash = append(trash, path)
	}
	s.mu.RUnlock()

	for _, deletion := range bodies {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.retryBodyDeletion(deletion)
	}
	for _, path := range trash {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := s.fs.remove(path)
		if err != nil && !os.IsNotExist(err) {
			continue
		}
		s.mu.Lock()
		if bytes, ok := s.trashRetry[path]; ok {
			delete(s.trashRetry, path)
			s.subUsageLocked(bytes)
		}
		s.mu.Unlock()
	}

	return s.retryLedgerBodyCleanup(ctx)
}

// recoverWritable re-probes the store after a quota or space stop. Callers
// must hold maintainMu; the probe itself runs outside store.mu.
func (s *store) recoverWritable(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return
	}
	s.mu.RLock()
	needProbe := !s.writable && s.quotaBlocked
	needStatfs := !s.writable && !s.quotaBlocked
	s.mu.RUnlock()
	if needProbe {
		if s.probeWritable() {
			var fn func(bool, string)
			s.mu.Lock()
			if !s.writable && s.quotaBlocked {
				s.writable = true
				s.quotaBlocked = false
				fn = s.stateLog
			}
			s.mu.Unlock()
			if fn != nil {
				fn(true, "quota_probe_recovered")
			}
		}
		return
	}
	if needStatfs {
		var fn func(bool, string)
		s.mu.Lock()
		if !s.writable && !s.quotaBlocked && s.freeSpaceRecoveredLocked() {
			s.writable = true
			fn = s.stateLog
		}
		s.mu.Unlock()
		if fn != nil {
			fn(true, "space_recovered")
		}
	}
}

// runPendingMaintenance drains pending deletions and attempts writable
// recovery. Callers must hold maintainMu.
func (s *store) runPendingMaintenance(ctx context.Context) error {
	if err := s.drainPendingMaintenance(ctx); err != nil {
		return err
	}
	s.recoverWritable(ctx)
	return nil
}

func (s *store) freeSpaceRecoveredLocked() bool {
	free, err := s.fs.freeBytes(s.layout.root)
	if err != nil {
		return false
	}
	if s.limits.MinFreeBytes <= 0 {
		return free > 0
	}
	required := uint64(s.limits.MinFreeBytes) + uint64(s.reserved)
	return free >= required
}

type retireOutcome uint8

const (
	retireOutcomeNoop retireOutcome = iota
	retireOutcomeRetired
	retireOutcomeRolledBack
	retireOutcomeUncertain
)

type metadataDeleteState uint8

const (
	metadataStateExistsMatching metadataDeleteState = iota
	metadataStateNotExist
	metadataStateMismatch
	metadataStateInvalid
	metadataStateUnreadable
	metadataStateUnknown
)

// retireObjectIfGeneration acquires the expected-generation lease and retires
// the indexed object. The lease is never held across a network request and is
// always released before returning; an uncertain record keeps its retiring
// ledger barrier to block new writers for the same key.
func (s *store) retireObjectIfGeneration(ctx context.Context, id objectIdentity, expected uint64) (retireOutcome, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	lease, err := s.acquireWriteIfGeneration(ctx, id, expected)
	if err != nil {
		return retireOutcomeNoop, err
	}
	defer lease.release()
	return s.retireObjectWithLease(ctx, id, expected, lease)
}

// retireObjectWithLease performs the retirement using an already-held expected
// generation lease. Index removal and ledger registration happen in one s.mu
// critical section; metadata deletion and re-verification happen outside s.mu.
func (s *store) retireObjectWithLease(ctx context.Context, id objectIdentity, expected uint64, lease *writeLease) (retireOutcome, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return retireOutcomeNoop, err
	}
	if lease == nil || lease.store != s || lease.id != id || lease.fence != expected {
		return retireOutcomeNoop, errWriteLeaseInvalid
	}
	key := indexKeyFor(id)
	metaPath, err := s.layout.metadataPath(id)
	if err != nil {
		return retireOutcomeNoop, err
	}
	bodyPath, err := s.layout.bodyPath(id, expected)
	if err != nil {
		return retireOutcomeNoop, err
	}

	lease.mu.Lock()
	defer lease.mu.Unlock()
	if lease.released {
		return retireOutcomeNoop, errWriteLeaseReleased
	}

	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return retireOutcomeNoop, err
	}
	if s.closedLocked() {
		s.mu.Unlock()
		return retireOutcomeNoop, errStoreClosed
	}
	if !s.readyState {
		s.mu.Unlock()
		return retireOutcomeNoop, errStoreNotReady
	}
	if s.writers[key] != lease {
		s.mu.Unlock()
		return retireOutcomeNoop, errWriteLeaseReleased
	}
	entry, ok := s.index.lookup(id)
	if !ok || entry.Generation != expected {
		s.mu.Unlock()
		return retireOutcomeNoop, errGenerationStale
	}
	ledgerID, err := s.beginRetiringLedgerLocked(entry, bodyPath)
	if err != nil {
		s.mu.Unlock()
		return retireOutcomeNoop, err
	}
	s.index.remove(id)
	s.activeRemovals++
	active := true
	s.mu.Unlock()
	defer func() {
		if active {
			s.mu.Lock()
			s.activeRemovals--
			s.mu.Unlock()
		}
	}()

	finishRetired := func() (retireOutcome, error) {
		s.mu.Lock()
		completed := s.completeMetadataRetirementLocked(ledgerID)
		if !completed {
			s.activeRemovals--
			active = false
			s.mu.Unlock()
			return retireOutcomeUncertain, errRetireStateUncertain
		}
		s.mu.Unlock()
		// Keep this removal registered while synchronously reclaiming the body.
		// retryPendingRetirements also advances any earlier pending retries.
		s.retryPendingRetirements(ctx)
		s.mu.Lock()
		s.activeRemovals--
		active = false
		s.mu.Unlock()
		return retireOutcomeRetired, nil
	}

	removeErr := s.fs.remove(metaPath)
	if removeErr == nil || os.IsNotExist(removeErr) {
		return finishRetired()
	}

	state, fault := s.inspectMetadataForRetirement(ledgerID, id)
	switch state {
	case metadataStateNotExist:
		return finishRetired()
	case metadataStateExistsMatching:
		s.mu.Lock()
		rolledBack := s.rollbackRetiringLedgerLocked(ledgerID)
		if rolledBack {
			s.index.upsert(entry)
		}
		s.activeRemovals--
		active = false
		s.mu.Unlock()
		if !rolledBack {
			return retireOutcomeUncertain, errRetireStateUncertain
		}
		return retireOutcomeRolledBack, removeErr
	default:
		s.mu.Lock()
		_ = s.markRetiringUncertainLocked(ledgerID, fault)
		s.activeRemovals--
		active = false
		s.mu.Unlock()
		return retireOutcomeUncertain, errRetireStateUncertain
	}
}

// inspectMetadataForRetirement re-proves ownership of the metadata file. Only
// metadata that is readable and matches the ledger identity/generation may be
// deleted; every other state is a distinct fault.
func (s *store) inspectMetadataForRetirement(id ledgerID, identity objectIdentity) (metadataDeleteState, ledgerFault) {
	path, err := s.layout.metadataPath(identity)
	if err != nil {
		return metadataStateUnknown, ledgerFaultMetadataUnknown
	}
	meta, err := readStoredMetadata(s.fs, path)
	if err != nil {
		if os.IsNotExist(err) {
			return metadataStateNotExist, ledgerFaultNone
		}
		if isInvalidStoredMetadata(err) {
			return metadataStateInvalid, ledgerFaultMetadataInvalid
		}
		if _, statErr := s.fs.lstat(path); statErr != nil {
			if os.IsNotExist(statErr) {
				return metadataStateNotExist, ledgerFaultNone
			}
			return metadataStateUnknown, ledgerFaultMetadataUnknown
		}
		return metadataStateUnreadable, ledgerFaultMetadataUnreadable
	}
	expectedPath, pathErr := s.layout.metadataPath(meta.Identity)
	if pathErr != nil || filepath.Clean(expectedPath) != filepath.Clean(path) ||
		meta.Identity != identity || meta.Generation != id.generation {
		return metadataStateMismatch, ledgerFaultMetadataMismatch
	}
	return metadataStateExistsMatching, ledgerFaultNone
}

// retryLedgerMetadata gives maintenance a chance to resolve retiring records
// whose metadata delete state became uncertain. It always re-proves ownership
// before any delete and never deletes unreadable, invalid or mismatched files.
func (s *store) retryLedgerMetadata(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.RLock()
	ids := make([]ledgerID, 0)
	for id, rec := range s.retiredLedger {
		if rec.Phase == ledgerPhaseRetiring && rec.MetaStateUncertain && rec.ClaimKind == claimNone {
			ids = append(ids, id)
		}
	}
	s.mu.RUnlock()
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.retryOneLedgerMetadata(ctx, id)
	}
	return nil
}

// hasPendingMaintenanceLocked reports whether any production maintenance work
// is queued. Callers hold store.mu.
func (s *store) hasPendingMaintenanceLocked() bool {
	if !s.writable {
		return true
	}
	if len(s.bodyRetry) > 0 || len(s.trashRetry) > 0 {
		return true
	}
	for id, rec := range s.retiredLedger {
		if rec.ClaimKind != claimNone {
			continue
		}
		switch rec.Phase {
		case ledgerPhaseRetiring:
			if rec.MetaStateUncertain {
				return true
			}
		case ledgerPhaseRetired:
			if !rec.CleanupInRetry && s.readRefs[id.key][id.generation] == 0 {
				return true
			}
		}
	}
	return false
}

func (s *store) maintenanceNeeded() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return !s.closedLocked() && s.readyState && s.hasPendingMaintenanceLocked()
}

// tryProductionMaintenance advances queued deletions and writable recovery
// from deterministic lifecycle points (retirement, reader release, and the
// next write reservation). It uses TryLock so a lifecycle hook can never
// deadlock shutdown, which holds maintainMu while waiting for active work to
// drain; when another maintenance pass is already running, that pass owns the
// queued work.
func (s *store) tryProductionMaintenance(ctx context.Context) {
	if s == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return
	}
	if !s.maintenanceNeeded() {
		return
	}
	if !s.maintainMu.TryLock() {
		return
	}
	defer s.maintainMu.Unlock()
	s.mu.RLock()
	allowed := !s.closedLocked() && s.readyState
	s.mu.RUnlock()
	if !allowed {
		return
	}
	_ = s.runPendingMaintenance(ctx)
}

// retryPendingRetirements is the deterministic production retry hook used by
// retirement and read-release lifecycle points. It advances all pending store
// maintenance (uncertain metadata, retired and ordinary body deletions, trash
// deletions, retired cleanup, and writable recovery) without adding a
// background maintenance goroutine. Ledger claims serialize each record, and
// shutdown rejects new work.
func (s *store) retryPendingRetirements(ctx context.Context) {
	s.tryProductionMaintenance(ctx)
}

// retryLedgerBodyCleanup gives retired records with no readers a chance to be
// cleaned without waiting for another reader release. Queued cleanup retries
// stay in bodyRetry and are handled by retryRetiredBodyDeletion.
func (s *store) retryLedgerBodyCleanup(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.RLock()
	ids := make([]ledgerID, 0)
	for id, rec := range s.retiredLedger {
		if rec.Phase == ledgerPhaseRetired && rec.ClaimKind == claimNone &&
			!rec.CleanupInRetry && s.readRefs[id.key][id.generation] == 0 {
			ids = append(ids, id)
		}
	}
	s.mu.RUnlock()
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.tryCleanupRetiredBody(id.key, id.generation)
	}
	return nil
}

func (s *store) retryOneLedgerMetadata(ctx context.Context, id ledgerID) {
	s.mu.Lock()
	if s.closedLocked() || !s.readyState {
		s.mu.Unlock()
		return
	}
	claim, err := s.claimLedgerLocked(id, claimMetadataRetry)
	if err != nil {
		s.mu.Unlock()
		return
	}
	rec := s.retiredLedger[id]
	identity := rec.Identity
	s.activeRemovals++
	active := true
	s.mu.Unlock()
	defer func() {
		if active {
			s.mu.Lock()
			s.activeRemovals--
			s.mu.Unlock()
		}
	}()

	finishComplete := func() {
		s.mu.Lock()
		s.completeMetadataRetryClaimLocked(claim)
		s.activeRemovals--
		active = false
		s.mu.Unlock()
	}
	finishFault := func(fault ledgerFault) {
		s.mu.Lock()
		s.failMetadataRetryClaimLocked(claim, fault)
		s.activeRemovals--
		active = false
		s.mu.Unlock()
	}

	state, fault := s.inspectMetadataForRetirement(id, identity)
	switch state {
	case metadataStateNotExist:
		finishComplete()
		return
	case metadataStateExistsMatching:
		metaPath, err := s.layout.metadataPath(identity)
		if err != nil {
			finishFault(ledgerFaultMetadataUnknown)
			return
		}
		removeErr := s.fs.remove(metaPath)
		if removeErr == nil || os.IsNotExist(removeErr) {
			finishComplete()
			return
		}
		state, fault = s.inspectMetadataForRetirement(id, identity)
		if state == metadataStateNotExist {
			finishComplete()
			return
		}
		if state == metadataStateExistsMatching {
			fault = ledgerFaultMetadataUnknown
		}
		finishFault(fault)
		return
	default:
		finishFault(fault)
		return
	}
}

// probeWritable verifies that a small write is allowed. A probe whose cleanup
// fails is not counted as success.
func (s *store) probeWritable() bool {
	file, err := s.fs.createTemp(s.layout.tmpDir(), "probe-*.tmp")
	if err != nil {
		return false
	}
	name := file.Name()
	_, writeErr := file.Write([]byte{'x'})
	closeErr := file.Close()
	removeErr := s.fs.remove(name)
	return writeErr == nil && closeErr == nil && removeErr == nil
}
