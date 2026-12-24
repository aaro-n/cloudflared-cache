package cache

import (
	"context"
	"errors"
	"time"
)

// errStoreClosed reports that shutdown has started. Callers must fall back to
// passthrough (LIFE-002 / LIFE-003); it is not a corruption signal.
var errStoreClosed = errors.New("cache store closed")

// Store coordination uses one-slot channel semaphores instead of sync.Mutex so
// waiting for recover or maintenance is context-cancellable. A filesystem
// syscall already in progress still cannot be interrupted; only the lock wait
// and the loops between operations honor the context.
func acquireGate(ctx context.Context, gate chan struct{}) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func tryAcquireGate(gate chan struct{}) bool {
	select {
	case gate <- struct{}{}:
		return true
	default:
		return false
	}
}

func releaseGate(gate chan struct{}) {
	<-gate
}

func (s *store) acquireRecover(ctx context.Context) error {
	return acquireGate(ctx, s.recoverGate)
}

func (s *store) tryAcquireRecover() bool {
	return tryAcquireGate(s.recoverGate)
}

func (s *store) releaseRecover() {
	releaseGate(s.recoverGate)
}

func (s *store) acquireMaintain(ctx context.Context) error {
	return acquireGate(ctx, s.maintainGate)
}

func (s *store) tryAcquireMaintain() bool {
	return tryAcquireGate(s.maintainGate)
}

func (s *store) releaseMaintain() {
	releaseGate(s.maintainGate)
}

func (s *store) maintenanceStopping() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.closedLocked()
}

// shutdown stops new writes and opens, waits (bounded by ctx) for in-flight
// writes and removals to drain, removes temporary files and marks the store not
// ready. It is idempotent. Lock waits honor ctx; a blocking filesystem syscall
// already entered by another caller is only waited on until ctx expires.
//
// T4 does not rewrite metadata on close: last access stays memory-only and a
// restart falls back to the metadata mtime. Bounded metadata snapshotting on
// graceful close is a T5 lifecycle concern.
func (s *store) shutdown(ctx context.Context) error {
	if s == nil {
		return errStoreFSInvalid
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := s.acquireRecover(ctx); err != nil {
		return err
	}
	defer s.releaseRecover()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closing = true
	s.mu.Unlock()

	var err error
	if gateErr := s.acquireMaintain(ctx); gateErr != nil {
		err = gateErr
	} else {
		defer s.releaseMaintain()
		err = s.waitDrained(ctx)
		if err == nil {
			// Temporary files are only safe to delete once no writer is mid-publish.
			// On a bounded-timeout return the next recover clears them instead.
			report := recoveryReport{}
			removed := 0
			if clearErr := clearStoreDir(ctx, s.fs, s.layout.tmpDir(), &report, &removed, true); clearErr != nil {
				err = clearErr
			}
		}
	}

	s.mu.Lock()
	s.readyState = false
	s.closed = true
	s.closing = false
	s.mu.Unlock()
	return err
}

// waitDrained polls until no write lease or removal is active. Polling keeps
// the drain bounded by ctx without exposing a condition variable across
// callers. Read leases are intentionally not waited: a client may keep a
// response Body open indefinitely, and a late release only performs local
// cleanup while the store is closed.
func (s *store) waitDrained(ctx context.Context) error {
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		s.mu.RLock()
		busy := len(s.writers) > 0 || s.activeRemovals > 0 || s.activeKeyRemovalCountLocked() > 0
		s.mu.RUnlock()
		if !busy {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// closedLocked reports whether shutdown has started or finished. Callers hold
// store.mu.
func (s *store) closedLocked() bool {
	return s.closing || s.closed
}
