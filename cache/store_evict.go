package cache

import (
	"context"
	"os"
	"time"
)

// pendingDeletion records a body that must be removed after its read refs drop
// to zero. Metadata is always removed immediately at invalidate/evict time.
type pendingDeletion struct {
	BodyLength int64
	UseTrash   bool
}

type bodyDeletion struct {
	path      string
	trashPath string
	bytes     int64
	useTrash  bool
}

type evictionCandidate struct {
	entry indexEntry
}

// enforceCapacity evicts in the D52 order until usage is within max_size:
// keep-expired objects first, then LRU. Objects with active readers are removed
// from the index and queued, but their bytes stay counted until deletion.
func (s *store) enforceCapacity(ctx context.Context) error {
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
		candidate, ok := chooseEvictionCandidate(entries, attempted, now)
		if !ok {
			return nil
		}
		attempted[indexKeyFor(candidate.Identity)] = struct{}{}
		if err := s.evict(ctx, candidate.Identity); err != nil {
			return err
		}
	}
}

func chooseEvictionCandidate(entries []indexEntry, attempted map[indexKey]struct{}, now time.Time) (indexEntry, bool) {
	var best indexEntry
	found := false
	for _, entry := range entries {
		if _, skip := attempted[indexKeyFor(entry.Identity)]; skip {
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
	if err := s.fs.mkdirAll(s.layout.trashDir(), 0o700); err != nil {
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
	if s.bodyRetry == nil {
		s.bodyRetry = make(map[string]bodyDeletion)
	}
	s.bodyRetry[deletion.path] = deletion
	s.mu.Unlock()
}

func (s *store) retryBodyDeletion(deletion bodyDeletion) {
	if deletion.useTrash {
		if err := s.fs.mkdirAll(s.layout.trashDir(), 0o700); err != nil {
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
	if _, ok := s.bodyRetry[deletion.path]; ok {
		delete(s.bodyRetry, deletion.path)
		s.subUsageLocked(deletion.bytes)
	}
	s.mu.Unlock()
}

func (s *store) subtractUsage(bytes int64) {
	s.mu.Lock()
	s.subUsageLocked(bytes)
	s.mu.Unlock()
}
