package cache

import (
	"context"
	"io"
	"sync"
)

// openObject increments a per-generation read reference before opening the
// body, so Invalidate/Evict cannot delete the file between lookup and open.
func (s *store) openObject(ctx context.Context, id objectIdentity) (*objectReader, error) {
	reader, _, err := s.openObjectEntry(ctx, id)
	return reader, err
}

// openObjectEntry is openObject plus the index entry snapshot pinned by the
// returned read reference. HIT synthesis uses it so headers, status and length
// always describe the same generation the body reader protects.
func (s *store) openObjectEntry(ctx context.Context, id objectIdentity) (*objectReader, indexEntry, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, indexEntry{}, err
	}
	if err := id.validate(); err != nil {
		return nil, indexEntry{}, err
	}
	key := indexKeyFor(id)

	s.mu.Lock()
	if s.closedLocked() {
		s.mu.Unlock()
		return nil, indexEntry{}, errStoreClosed
	}
	if !s.readyState {
		s.mu.Unlock()
		return nil, indexEntry{}, errStoreNotReady
	}
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return nil, indexEntry{}, err
	}
	entry, ok := s.index.lookup(id)
	if !ok {
		s.mu.Unlock()
		return nil, indexEntry{}, errObjectNotFound
	}
	entry.LastAccess = s.now()
	s.index.upsert(entry)
	if s.readRefs[key] == nil {
		s.readRefs[key] = make(map[uint64]int)
	}
	s.readRefs[key][entry.Generation]++
	s.mu.Unlock()

	paths, err := s.layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		_ = s.releaseRead(key, entry.Generation)
		return nil, indexEntry{}, err
	}
	file, err := s.fs.open(paths.Body)
	if err != nil {
		_ = s.releaseRead(key, entry.Generation)
		return nil, indexEntry{}, err
	}
	return &objectReader{
		file:       file,
		store:      s,
		key:        key,
		generation: entry.Generation,
	}, entry, nil
}

// readMetadata loads the allowlisted metadata for one variant. It is read on
// demand so the in-memory index stays a lightweight, rebuildable view (D52).
func (s *store) readMetadata(id objectIdentity) (storedMetadata, error) {
	path, err := s.layout.metadataPath(id)
	if err != nil {
		return storedMetadata{}, err
	}
	return readStoredMetadata(s.fs, path)
}

// peekEntry returns the current index entry without taking a read reference. It
// lets HIT synthesis skip opening objects already known to be unserviceable;
// the post-open serviceable recheck stays authoritative against races.
func (s *store) peekEntry(id objectIdentity) (indexEntry, bool) {
	if s == nil {
		return indexEntry{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closedLocked() || !s.readyState {
		return indexEntry{}, false
	}
	return s.index.lookup(id)
}

// objectReader holds one read reference until EOF, a read error, or Close.
// Close is idempotent and releases the reference exactly once.
type objectReader struct {
	file       io.ReadCloser
	store      *store
	key        indexKey
	generation uint64

	once     sync.Once
	closeErr error
}

func (r *objectReader) Read(p []byte) (int, error) {
	n, err := r.file.Read(p)
	if err != nil {
		// EOF and read errors both end the lease; Close remains idempotent.
		_ = r.close()
	}
	return n, err
}

func (r *objectReader) Close() error {
	return r.close()
}

func (r *objectReader) close() error {
	r.once.Do(func() {
		r.closeErr = r.file.Close()
		if releaseErr := r.store.releaseRead(r.key, r.generation); releaseErr != nil && r.closeErr == nil {
			r.closeErr = releaseErr
		}
	})
	return r.closeErr
}

// releaseRead drops one reference for a generation and deletes that body only
// when both its references and any pending replacement are resolved.
func (s *store) releaseRead(key indexKey, generation uint64) error {
	var bodyPath string
	var deletion pendingDeletion

	s.mu.Lock()
	if refs := s.readRefs[key]; refs != nil {
		remaining := refs[generation] - 1
		if remaining <= 0 {
			delete(refs, generation)
		} else {
			refs[generation] = remaining
		}
		if len(refs) == 0 {
			delete(s.readRefs, key)
		}
	}
	if pending := s.pendingBodies[key]; pending != nil {
		if d, ok := pending[generation]; ok && s.readRefs[key][generation] == 0 {
			delete(pending, generation)
			if len(pending) == 0 {
				delete(s.pendingBodies, key)
			}
			path, err := s.layout.bodyPath(identityForKey(key), generation)
			if err != nil {
				pending[generation] = d
				s.pendingBodies[key] = pending
				s.mu.Unlock()
				return err
			}
			bodyPath = path
			deletion = d
		}
	}
	s.mu.Unlock()

	if bodyPath == "" {
		return nil
	}
	if deletion.UseTrash {
		return s.trashBody(key, generation, bodyPath, deletion.BodyLength)
	}
	if err := s.deleteBodyDirect(bodyPath, deletion.BodyLength); err != nil {
		s.mu.Lock()
		s.addPendingBodyLocked(key, generation, deletion)
		s.mu.Unlock()
		return err
	}
	return nil
}

func identityForKey(key indexKey) objectIdentity {
	return objectIdentity{
		BaseKeyVersion:     baseKeyVersion,
		BaseKeyHash:        key.BaseKeyHash,
		VariantHashVersion: variantHashVersionString,
		VariantHash:        key.VariantHash,
	}
}
