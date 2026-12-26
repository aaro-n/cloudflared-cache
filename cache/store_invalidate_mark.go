package cache

import (
	"encoding/json"
	"os"
)

// PD-06A invalidation marking (RFC 9111 section 4.4). Before a stored variant
// is physically deleted, its metadata file is atomically rewritten with
// Freshness.Revalidate=true and the in-memory index entry is marked the same
// way. "Mark as invalid (cannot be reused without successful revalidation)"
// is one of the two invalidation forms section 4.4 allows, and the mark is the
// persisted invalidation: if the metadata delete then fails, or the process
// stops between mark and delete, the object can no longer serve as an
// ordinary fresh HIT in-process (indexEntry.serviceable rejects Revalidate)
// or after restart (recovery restores the bit from the metadata file).
//
// storedFreshness.Revalidate is an existing schema field used by the
// response-side no-cache handling, so the on-disk format, recovery
// recognition and older metadata readers need no migration.
//
// The rewrite uses rename visibility, matching the guarantee level of the
// delete it precedes (neither invalidation step fsyncs). A hard crash can lose
// an unsynced mark rename, which degrades to the pre-mark state and is never
// worse than not marking at all.
func (s *store) markVariantInvalidated(id objectIdentity, generation uint64) (persisted bool) {
	if s == nil {
		return false
	}
	// Serialize the read→rewrite against concurrent publishes for this key:
	// metadataRemovals blocks new write leases and in-flight commits for the
	// whole window, so a replacement publish can never be clobbered by this
	// mark writing back an older snapshot.
	s.mu.Lock()
	if s.closedLocked() || !s.readyState {
		s.mu.Unlock()
		return false
	}
	key := indexKeyFor(id)
	s.metadataRemovals[key]++
	s.mu.Unlock()
	persisted = true
	meta, err := s.readMetadata(id)
	if err == nil && meta.Identity == id && meta.Generation == generation && !meta.Freshness.Revalidate {
		// Only the exact observed generation is marked. A newer generation
		// belongs to a post-invalidation fill; the generation-guarded removal
		// below no-ops on it and so does the generation-guarded index mark.
		meta.Freshness.Revalidate = true
		if err := s.rewriteVariantMetadata(id, meta); err != nil {
			persisted = false
		}
	} else if err != nil {
		persisted = false
	}
	s.mu.Lock()
	if !s.closedLocked() {
		s.endMetadataRemovalLocked(key)
	}
	s.mu.Unlock()
	// The in-memory mark applies even when the persisted rewrite failed: it
	// keeps this process from serving the object fresh. The removal error
	// reported to the engine is the one that matters for observability.
	s.markIndexedVariantInvalidated(id, generation)
	return persisted
}

// rewriteVariantMetadata atomically replaces one variant's metadata file with
// the given record (temp file + rename, the D52 publish ordering without the
// body). It performs no backup: the previous content is exactly the state the
// caller is invalidating, so a rollback target is not needed.
func (s *store) rewriteVariantMetadata(id objectIdentity, meta storedMetadata) error {
	if err := id.validate(); err != nil {
		return err
	}
	if err := ensurePlainDirectory(s.fs, s.layout.tmpDir()); err != nil {
		return err
	}
	metaPath, err := s.layout.metadataPath(id)
	if err != nil {
		return err
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	metaFile, err := s.fs.createTemp(s.layout.tmpDir(), "meta-*.meta")
	if err != nil {
		return err
	}
	temp := metaFile.Name()
	published := false
	defer func() {
		_ = metaFile.Close()
		if !published {
			_ = s.fs.remove(temp)
		}
	}()
	if _, err := metaFile.Write(metaBytes); err != nil {
		return err
	}
	if err := metaFile.Close(); err != nil {
		return err
	}
	if err := s.fs.rename(temp, metaPath); err != nil {
		return err
	}
	published = true
	return nil
}

// salvageInvalidatedBody removes the pinned generation's body after a double
// I/O failure (persisted mark write failed AND metadata delete failed). The
// object stays physically incomplete, so even a restart that re-registers
// the leftover metadata cannot serve it: the first use hits a missing body and
// invalidates that generation. A failed body delete lands in the existing
// bodyRetry queue; the leftover metadata is self-healed by the next traffic on
// the URI (the next invalidation re-marks it, or a replacement publish
// renames over it). removed reports whether the body file is actually gone,
// which is what decides the journal record's fate.
func (s *store) salvageInvalidatedBody(id objectIdentity, generation uint64) (removed bool) {
	if s == nil {
		return false
	}
	s.mu.Lock()
	if s.closedLocked() || !s.readyState {
		s.mu.Unlock()
		return false
	}
	entry, ok := s.index.lookup(id)
	if !ok || entry.Generation != generation {
		// A concurrent replacement published a newer generation; the body
		// of the invalidated generation belongs to the normal retire flow.
		s.mu.Unlock()
		return true
	}
	bodyPath, err := s.layout.bodyPath(id, generation)
	if err != nil {
		s.mu.Unlock()
		return false
	}
	bodyLength := entry.BodyLength
	s.mu.Unlock()
	// deleteBodyDirect subtracts the body usage and, on failure, queues the
	// existing bodyRetry so maintenance retries the salvage. The queue alone
	// is not restart-safe, so verify the file is actually gone.
	_ = s.deleteBodyDirect(bodyPath, bodyLength)
	if _, statErr := s.fs.stat(bodyPath); os.IsNotExist(statErr) {
		return true
	}
	return false
}

// markIndexedVariantInvalidated flags one indexed generation as
// must-revalidate. The generation guard keeps a concurrent replacement's
// newer entry untouched.
func (s *store) markIndexedVariantInvalidated(id objectIdentity, generation uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closedLocked() {
		return
	}
	if cur, ok := s.index.lookup(id); ok && cur.Generation == generation {
		cur.Freshness.Revalidate = true
		s.index.upsert(cur)
	}
}
