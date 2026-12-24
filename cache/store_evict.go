package cache

import (
	"context"
	"errors"
	"os"
	"time"
)

// pendingDeletion records a body that must be removed after its read refs drop
// to zero. Metadata is always removed immediately at invalidate/evict time.
type pendingDeletion struct {
	BodyLength int64
	UseTrash   bool
}

type retiredRetry struct {
	id        ledgerID
	claimKind ledgerClaimKind
	token     uint64
}

type bodyDeletion struct {
	path      string
	trashPath string
	bytes     int64
	useTrash  bool
	retired   *retiredRetry
}

type evictionCandidate struct {
	entry indexEntry
}

// enforceCapacity evicts in the D52 order until usage is within max_size:
// keep-expired objects first, then LRU. Objects with active readers are removed
// from the index and queued, but their bytes stay counted until deletion.
func (s *store) enforceCapacity(ctx context.Context) error {
	return s.enforceCapacityExcluding(ctx, nil)
}

// enforceCapacityExcluding runs one eviction pass while skipping exclude. An
// excluded key is never chosen as a candidate, so a refresh cannot evict the
// object it is replacing to make room for itself.
func (s *store) enforceCapacityExcluding(ctx context.Context, exclude *indexKey) error {
	if s == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.RLock()
	maxSize := s.limits.MaxSize
	s.mu.RUnlock()
	if maxSize <= 0 {
		return nil
	}
	attempted := make(map[indexKey]struct{})
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.mu.RLock()
		over := s.usage > maxSize
		entries := s.index.snapshot()
		now := s.now()
		s.mu.RUnlock()
		if !over {
			return nil
		}
		candidate, ok := chooseEvictionCandidate(entries, attempted, now, exclude)
		if !ok {
			return nil
		}
		attempted[indexKeyFor(candidate.Identity)] = struct{}{}
		if err := s.evict(ctx, candidate.Identity); err != nil {
			return err
		}
	}
}

func chooseEvictionCandidate(entries []indexEntry, attempted map[indexKey]struct{}, now time.Time, exclude *indexKey) (indexEntry, bool) {
	var best indexEntry
	found := false
	for _, entry := range entries {
		key := indexKeyFor(entry.Identity)
		if exclude != nil && key == *exclude {
			continue
		}
		if _, skip := attempted[key]; skip {
			continue
		}
		if !found || evictsBefore(entry, best, now) {
			best = entry
			found = true
		}
	}
	return best, found
}

func evictsBefore(a, b indexEntry, now time.Time) bool {
	aExpired := keepExpired(a, now)
	bExpired := keepExpired(b, now)
	if aExpired != bExpired {
		return aExpired
	}
	if !a.LastAccess.Equal(b.LastAccess) {
		return a.LastAccess.Before(b.LastAccess)
	}
	if a.Identity.BaseKeyHash != b.Identity.BaseKeyHash {
		return a.Identity.BaseKeyHash < b.Identity.BaseKeyHash
	}
	return a.Identity.VariantHash < b.Identity.VariantHash
}

func keepExpired(entry indexEntry, now time.Time) bool {
	return !entry.Freshness.KeepUntil.IsZero() && !now.Before(entry.Freshness.KeepUntil)
}

// trashBody renames one body into trash and deletes it. Any failure that
// leaves bytes on disk is queued for maintain and the bytes stay counted.
func (s *store) trashBody(key indexKey, generation uint64, bodyPath string, bodyLength int64) error {
	trashPath, err := s.layout.trashBodyPath(identityForKey(key), generation)
	if err != nil {
		return err
	}
	if err := ensurePlainDirectory(s.fs, s.layout.trashDir()); err != nil {
		s.queueBodyRetry(bodyDeletion{path: bodyPath, trashPath: trashPath, bytes: bodyLength, useTrash: true})
		return nil
	}
	if err := s.fs.rename(bodyPath, trashPath); err != nil {
		if os.IsNotExist(err) {
			if _, statErr := s.fs.lstat(bodyPath); os.IsNotExist(statErr) {
				s.subtractUsage(bodyLength)
				return nil
			}
		}
		s.queueBodyRetry(bodyDeletion{path: bodyPath, trashPath: trashPath, bytes: bodyLength, useTrash: true})
		return nil
	}
	if err := s.fs.remove(trashPath); err != nil && !os.IsNotExist(err) {
		s.mu.Lock()
		if s.trashRetry == nil {
			s.trashRetry = make(map[string]int64)
		}
		s.trashRetry[trashPath] = bodyLength
		s.mu.Unlock()
		return nil
	}
	s.subtractUsage(bodyLength)
	return nil
}

func (s *store) deleteBodyDirect(bodyPath string, bodyLength int64) error {
	if err := s.fs.remove(bodyPath); err != nil && !os.IsNotExist(err) {
		s.queueBodyRetry(bodyDeletion{path: bodyPath, bytes: bodyLength})
		return nil
	}
	s.subtractUsage(bodyLength)
	return nil
}

func (s *store) queueBodyRetry(deletion bodyDeletion) {
	s.mu.Lock()
	s.addBodyRetryLocked(deletion)
	s.mu.Unlock()
}

func (s *store) addBodyRetryLocked(deletion bodyDeletion) {
	if s.bodyRetry == nil {
		s.bodyRetry = make(map[string]bodyDeletion)
	}
	s.bodyRetry[deletion.path] = deletion
}

// dropBodyRetryLocked discards a stale retired retry item only when the map
// entry still carries the same token, so a newer execution is never dropped.
func (s *store) dropBodyRetryLocked(path string, token uint64) {
	existing, ok := s.bodyRetry[path]
	if !ok || existing.retired == nil || existing.retired.token != token {
		return
	}
	delete(s.bodyRetry, path)
}

func (s *store) retryBodyDeletion(deletion bodyDeletion) {
	if deletion.retired != nil {
		s.retryRetiredBodyDeletion(deletion)
		return
	}
	if deletion.useTrash {
		if err := ensurePlainDirectory(s.fs, s.layout.trashDir()); err != nil {
			return
		}
		if err := s.fs.rename(deletion.path, deletion.trashPath); err != nil {
			if os.IsNotExist(err) {
				if _, statErr := s.fs.lstat(deletion.path); os.IsNotExist(statErr) {
					s.finishBodyRetry(deletion)
				}
			}
			return
		}
		if err := s.fs.remove(deletion.trashPath); err != nil && !os.IsNotExist(err) {
			s.mu.Lock()
			if _, ok := s.bodyRetry[deletion.path]; ok {
				delete(s.bodyRetry, deletion.path)
				s.trashRetry[deletion.trashPath] = deletion.bytes
			}
			s.mu.Unlock()
			return
		}
		s.finishBodyRetry(deletion)
		return
	}
	if err := s.fs.remove(deletion.path); err != nil && !os.IsNotExist(err) {
		return
	}
	s.finishBodyRetry(deletion)
}

func (s *store) finishBodyRetry(deletion bodyDeletion) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if _, ok := s.bodyRetry[deletion.path]; ok {
		delete(s.bodyRetry, deletion.path)
		s.subUsageLocked(deletion.bytes)
		if key, ok := s.keyFromDeletionPathLocked(deletion.path); ok {
			s.markGenerationReclaimableLocked(key)
		}
	}
	s.mu.Unlock()
}

// retryRetiredBodyDeletion re-claims the ledger record with a new token before
// each physical delete. Waiting items validate against the retained historical
// token; active deletion uses the new token. Success deducts usage once through
// the ledger completion; failure keeps the ledger and accounting intact.
func (s *store) retryRetiredBodyDeletion(deletion bodyDeletion) {
	r := deletion.retired
	if r == nil {
		return
	}
	s.mu.Lock()
	if s.closedLocked() || !s.readyState {
		s.mu.Unlock()
		return
	}
	if !s.ledgerCleanupRetryValidLocked(r.id, r.token) {
		s.dropBodyRetryLocked(deletion.path, r.token)
		s.mu.Unlock()
		return
	}
	claim, err := s.claimLedgerLocked(r.id, claimBodyCleanup)
	if err != nil {
		if errors.Is(err, errLedgerEntryMissing) {
			s.dropBodyRetryLocked(deletion.path, r.token)
		}
		s.mu.Unlock()
		return
	}
	if existing, ok := s.bodyRetry[deletion.path]; ok && existing.retired != nil && existing.retired.id == r.id {
		existing.retired = &retiredRetry{id: r.id, claimKind: claim.Kind, token: claim.Token}
		s.bodyRetry[deletion.path] = existing
	}
	rec := s.retiredLedger[r.id]
	bodyPath := rec.BodyPath
	bodyLength := rec.BodyLength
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

	removeErr := s.fs.remove(bodyPath)
	if removeErr == nil || os.IsNotExist(removeErr) {
		s.mu.Lock()
		if s.closed {
			s.activeRemovals--
			active = false
			s.mu.Unlock()
			return
		}
		s.completeBodyCleanupClaimLocked(claim)
		delete(s.bodyRetry, deletion.path)
		s.activeRemovals--
		active = false
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	if s.closed {
		s.activeRemovals--
		active = false
		s.mu.Unlock()
		return
	}
	if s.failBodyCleanupClaimLocked(claim) {
		updated := deletion
		updated.path = bodyPath
		updated.bytes = bodyLength
		updated.retired = &retiredRetry{id: r.id, claimKind: claimBodyCleanup, token: claim.Token}
		s.addBodyRetryLocked(updated)
	}
	s.activeRemovals--
	active = false
	s.mu.Unlock()
}

func (s *store) subtractUsage(bytes int64) {
	s.mu.Lock()
	s.subUsageLocked(bytes)
	s.mu.Unlock()
}
