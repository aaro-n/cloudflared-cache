package cache

import (
	"context"
	"errors"
	"time"
)

// errStoreClosed reports that shutdown has started. Callers must fall back to
// passthrough (LIFE-002 / LIFE-003); it is not a corruption signal.
var errStoreClosed = errors.New("cache store closed")

// shutdown stops new writes and opens, waits (bounded by ctx) for in-flight
// writes and removals to drain, removes temporary files and marks the store not
// ready. It is idempotent.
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
	// Serialize with recover/maintain so neither can republish a ready index or
	// start new removals while we drain. Mark closing before waiting on
	// maintainMu: a lifecycle maintenance pass may hold maintainMu while an
	// active removal drains, and shutdown is that removal's waiter.
	s.recoverMu.Lock()
	defer s.recoverMu.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closing = true
	s.mu.Unlock()
	s.maintainMu.Lock()
	defer s.maintainMu.Unlock()

	err := s.waitDrained(ctx)
	if err == nil {
		// Temporary files are only safe to delete once no writer is mid-publish.
		// On a bounded-timeout return the next recover clears them instead.
		report := recoveryReport{}
		removed := 0
		if clearErr := clearStoreDir(ctx, s.fs, s.layout.tmpDir(), &report, &removed, true); clearErr != nil {
			err = clearErr
		}
	}

	s.mu.Lock()
	s.readyState = false
	s.closed = true
	s.closing = false
	s.mu.Unlock()
	return err
}

// waitDrained polls until no write lease or removal is active. Polling keeps the
// drain bounded by ctx without exposing a condition variable across callers.
func (s *store) waitDrained(ctx context.Context) error {
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		s.mu.RLock()
		busy := len(s.writers) > 0 || s.activeRemovals > 0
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
