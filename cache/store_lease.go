package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

var (
	errStoreNotReady      = errors.New("cache store not ready")
	errStoreBusy          = errors.New("cache store has active leases")
	errObjectNotFound     = errors.New("cache object not found")
	errWriteLeaseBusy     = errors.New("cache write lease busy")
	errWriteLeaseInvalid  = errors.New("cache write lease invalid")
	errWriteLeaseReleased = errors.New("cache write lease released")
	errGenerationStale    = errors.New("cache generation stale")
)

// writeLease serializes commits for one baseKey||variant. It only fences
// commits; it is not request coalescing or singleflight (T6).
type writeLease struct {
	store *store
	id    objectIdentity
	key   indexKey
	fence uint64

	mu       sync.Mutex
	released bool
}

func (s *store) acquireWrite(ctx context.Context, id objectIdentity) (*writeLease, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := id.validate(); err != nil {
		return nil, err
	}
	key := indexKeyFor(id)

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.closedLocked() {
		return nil, errStoreClosed
	}
	if !s.readyState {
		return nil, errStoreNotReady
	}
	if _, busy := s.writers[key]; busy {
		return nil, errWriteLeaseBusy
	}
	lease := &writeLease{store: s, id: id, key: key, fence: s.generations[key]}
	s.writers[key] = lease
	return lease, nil
}

// release is idempotent. The caller must not commit after release.
func (l *writeLease) release() {
	if l == nil || l.store == nil {
		return
	}
	l.mu.Lock()
	if l.released {
		l.mu.Unlock()
		return
	}
	l.released = true
	l.mu.Unlock()

	l.store.mu.Lock()
	if l.store.writers[l.key] == l {
		delete(l.store.writers, l.key)
	}
	l.store.mu.Unlock()
}

// commitObject publishes a new generation and registers it only if the write
// lease fence still matches. A concurrent invalidate/evict advances the fence,
// so a stale commit rolls its files back instead of overwriting a newer state.
func (s *store) commitObject(
	ctx context.Context,
	lease *writeLease,
	meta storedMetadata,
	body io.Reader,
	maxObjectSize int64,
	durability durabilityMode,
) (publishedObject, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return publishedObject{}, err
	}
	if lease == nil || lease.store != s {
		return publishedObject{}, errWriteLeaseInvalid
	}
	// Hold the lease lock for the whole commit so release cannot free the
	// writer slot and let a second committer publish the same generation.
	lease.mu.Lock()
	defer lease.mu.Unlock()
	if lease.released {
		return publishedObject{}, errWriteLeaseReleased
	}
	fence := lease.fence
	id := lease.id
	key := lease.key

	s.mu.RLock()
	ready := s.readyState
	current := s.generations[key]
	maxObjectLimit := s.limits.MaxObjectSize
	maxSizeLimit := s.limits.MaxSize
	s.mu.RUnlock()
	if !ready {
		return publishedObject{}, errStoreNotReady
	}
	if current != fence {
		return publishedObject{}, errGenerationStale
	}

	if meta.Schema == "" {
		meta.Schema = diskSchemaVersion
	}
	if meta.MetadataFormat == "" {
		meta.MetadataFormat = metadataFormatVersion
	}
	meta.Identity = id
	meta.Generation = fence + 1
	if meta.LastAccess.IsZero() {
		meta.LastAccess = s.now()
	}

	effective := effectiveMaxObjectSize(maxObjectSize, maxObjectLimit)
	if effective <= 0 && maxSizeLimit > 0 {
		effective = maxSizeLimit
	}
	needed := effective + estimateMetadataLength(meta, effective)
	reserved, err := s.reserveCommitCapacity(ctx, needed)
	if err != nil {
		return publishedObject{}, err
	}

	// Capacity enforcement may have evicted this key (and advanced its fence).
	s.mu.RLock()
	ready = s.readyState
	current = s.generations[key]
	s.mu.RUnlock()
	if !ready {
		s.settleReservation(reserved)
		return publishedObject{}, errStoreNotReady
	}
	if current != fence {
		s.settleReservation(reserved)
		return publishedObject{}, errGenerationStale
	}

	published, err := publishObject(ctx, s.fs, s.layout, meta, body, effective, durability)
	if err != nil {
		s.mu.Lock()
		s.settleReservationLocked(reserved)
		s.recordPublishErrorLocked(err)
		s.mu.Unlock()
		if isNoSpaceError(err) {
			return publishedObject{}, fmt.Errorf("%w: %w", errStorageUnavailable, err)
		}
		return publishedObject{}, err
	}

	var oldBodies []string
	var oldBodyLengths []int64
	s.mu.Lock()
	if !s.readyState || s.generations[key] != fence || s.writers[key] != lease {
		storeReady := s.readyState
		writerOK := s.writers[key] == lease
		s.settleReservationLocked(reserved)
		s.mu.Unlock()
		s.rollbackPublished(published)
		if !storeReady {
			return publishedObject{}, errStoreNotReady
		}
		if !writerOK {
			return publishedObject{}, errWriteLeaseReleased
		}
		return publishedObject{}, errGenerationStale
	}
	if old, ok := s.index.lookup(id); ok && old.Generation != published.Generation {
		s.subUsageLocked(old.MetadataLength)
		oldBody, pathErr := s.layout.bodyPath(old.Identity, old.Generation)
		if pathErr != nil {
			s.addPendingBodyLocked(key, old.Generation, pendingDeletion{BodyLength: old.BodyLength})
		} else if s.readRefs[key][old.Generation] == 0 {
			oldBodies = append(oldBodies, oldBody)
			oldBodyLengths = append(oldBodyLengths, old.BodyLength)
		} else {
			s.addPendingBodyLocked(key, old.Generation, pendingDeletion{BodyLength: old.BodyLength})
		}
	}
	s.addUsageLocked(published.BodyLength + published.MetadataLength)
	s.settleReservationLocked(reserved)
	s.index.upsert(indexEntry{
		Identity:       id,
		Generation:     published.Generation,
		Revision:       meta.Revision,
		Status:         meta.Status,
		BodyLength:     meta.BodyLength,
		MetadataLength: published.MetadataLength,
		Freshness:      meta.Freshness,
		LastAccess:     meta.LastAccess,
	})
	s.generations[key] = published.Generation
	needEnforce := s.limits.MaxSize > 0
	s.mu.Unlock()

	for i, path := range oldBodies {
		_ = s.deleteBodyDirect(path, oldBodyLengths[i])
	}
	if needEnforce {
		_ = s.enforceCapacity(ctx)
	}
	return published, nil
}

// invalidate and evict share the same mechanics in T4d. T4e owns eviction
// policy and trash; generation fencing is already applied here.
func (s *store) invalidate(ctx context.Context, id objectIdentity) error {
	return s.removeObject(ctx, id, false)
}

func (s *store) evict(ctx context.Context, id objectIdentity) error {
	return s.removeObject(ctx, id, true)
}

func (s *store) removeObject(ctx context.Context, id objectIdentity, useTrash bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := id.validate(); err != nil {
		return err
	}
	key := indexKeyFor(id)

	var bodyPath, metaPath string
	var bodyLength, metaLength int64
	var generation uint64
	var deleteBody bool

	s.mu.Lock()
	if s.closedLocked() {
		s.mu.Unlock()
		return errStoreClosed
	}
	if !s.readyState {
		s.mu.Unlock()
		return errStoreNotReady
	}
	s.activeRemovals++
	defer func() {
		s.mu.Lock()
		s.activeRemovals--
		s.mu.Unlock()
	}()
	entry, found := s.index.lookup(id)
	if found {
		var err error
		metaPath, err = s.layout.metadataPath(entry.Identity)
		if err != nil {
			s.mu.Unlock()
			return err
		}
		bodyPath, err = s.layout.bodyPath(entry.Identity, entry.Generation)
		if err != nil {
			s.mu.Unlock()
			return err
		}
		bodyLength = entry.BodyLength
		metaLength = entry.MetadataLength
		generation = entry.Generation
		// Remove metadata before mutating the index. If this fails, leave the
		// object fully intact so a restart cannot resurrect a half-invalidated
		// object.
		if removeErr := s.fs.remove(metaPath); removeErr != nil && !os.IsNotExist(removeErr) {
			s.mu.Unlock()
			return removeErr
		}
	}
	// Advance the fence even when no entry exists, so a writer that acquired a
	// lease before this invalidation cannot later publish over it.
	s.generations[key]++
	if found {
		s.index.remove(id)
		s.subUsageLocked(metaLength)
		if s.readRefs[key][generation] == 0 {
			deleteBody = true
		} else {
			s.addPendingBodyLocked(key, generation, pendingDeletion{BodyLength: bodyLength, UseTrash: useTrash})
		}
	}
	s.mu.Unlock()

	if !deleteBody {
		return nil
	}
	if useTrash {
		return s.trashBody(key, generation, bodyPath, bodyLength)
	}
	return s.deleteBodyDirect(bodyPath, bodyLength)
}

func (s *store) rollbackPublished(published publishedObject) {
	_ = s.fs.remove(published.MetadataPath)
	_ = s.fs.remove(published.BodyPath)
}

func (s *store) addPendingBodyLocked(key indexKey, generation uint64, deletion pendingDeletion) {
	if s.pendingBodies == nil {
		s.pendingBodies = make(map[indexKey]map[uint64]pendingDeletion)
	}
	pending := s.pendingBodies[key]
	if pending == nil {
		pending = make(map[uint64]pendingDeletion)
		s.pendingBodies[key] = pending
	}
	pending[generation] = deletion
}

func (s *store) resetLeaseStateLocked() {
	s.generations = make(map[indexKey]uint64)
	s.writers = make(map[indexKey]*writeLease)
	s.readRefs = make(map[indexKey]map[uint64]int)
	s.pendingBodies = make(map[indexKey]map[uint64]pendingDeletion)
}
