package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"sync"
)

var (
	errStreamClosed         = errors.New("cache stream closed")
	errStreamTooLarge       = errors.New("cache stream object too large")
	errStreamLengthMismatch = errors.New("cache stream length mismatch")
	errStreamTrailer        = errors.New("cache stream trailer present")
	errRefreshBodyMismatch  = errors.New("cache refresh body mismatch")
)

// streamWriter writes one object's Body to a temporary file while the client
// consumes the same bytes. Cache-side failures are swallowed by Write so the
// origin response is never truncated; only finish decides whether to commit.
type streamWriter struct {
	store        *store
	lease        *writeLease
	id           objectIdentity
	key          indexKey
	fence        uint64
	meta         storedMetadata
	file         storeFile
	tmp          string
	hasher       hash.Hash
	n            int64
	max          int64
	reserved     int64
	durability   durabilityMode
	excludeKey   indexKey
	excludeSelf  bool
	verifyLength int64
	verifySHA256 string
	verified     bool

	// PD-06A snapshot captured before the origin fetch (miss path only).
	trackInvalidation bool
	startInvalidation invalidationSnapshot

	mu       sync.Mutex
	failed   bool
	finished bool
	aborted  bool
	failErr  error

	observer func(result, reason string)
	logged   bool
}

// setObserver installs a terminal-outcome hook used for static cache_write
// diagnostics. It must be called before the writer is handed to a body reader.
func (w *streamWriter) setObserver(fn func(result, reason string)) {
	w.mu.Lock()
	w.observer = fn
	w.mu.Unlock()
}

func (w *streamWriter) notifyTerminalLocked(result, reason string) {
	if w.logged {
		return
	}
	w.logged = true
	if w.observer != nil {
		w.observer(result, reason)
	}
}

// beginStream acquires the write lease, reserves capacity and creates the
// temporary body file. A returned error means "do not cache"; the caller must
// continue forwarding the origin response unchanged.
func (s *store) beginStream(ctx context.Context, id objectIdentity, meta storedMetadata, maxObjectSize int64, durability durabilityMode) (*streamWriter, error) {
	return s.beginStreamWithInvalidation(ctx, id, meta, maxObjectSize, durability, s.invalidationSnapshotFor(id.BaseKeyHash))
}

// beginStreamWithInvalidation is beginStream with a PD-06A snapshot captured
// before the origin fetch. The stream writer refuses to commit if the target
// URI was invalidated after that snapshot, even if this variant had no index
// entry or write lease when the invalidation ran.
func (s *store) beginStreamWithInvalidation(ctx context.Context, id objectIdentity, meta storedMetadata, maxObjectSize int64, durability durabilityMode, inv invalidationSnapshot) (*streamWriter, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := id.validate(); err != nil {
		return nil, err
	}
	if !durability.valid() {
		return nil, errPublishInvalid
	}
	lease, err := s.acquireWrite(ctx, id)
	if err != nil {
		return nil, err
	}
	sw, err := s.newStreamWriterWith(ctx, lease, id, meta, maxObjectSize, durability, nil, 0, "")
	if err != nil {
		return nil, err
	}
	sw.trackInvalidation = true
	sw.startInvalidation = inv
	return sw, nil
}

// beginRefreshStream pins the old generation, acquires the expected-generation
// lease, and prepares a stream writer that verifies the copied body against
// oldMeta before publishing. EOF on the returned reader releases its pin.
func (s *store) beginRefreshStream(ctx context.Context, id objectIdentity, oldMeta storedMetadata, newMeta storedMetadata, maxObjectSize int64, durability durabilityMode) (*streamWriter, *objectReader, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := id.validate(); err != nil {
		return nil, nil, err
	}
	if !durability.valid() {
		return nil, nil, errPublishInvalid
	}
	if oldMeta.Identity != id || oldMeta.Generation == 0 || !validHashHex(oldMeta.BodySHA256) || oldMeta.BodyLength < 0 {
		return nil, nil, errMetadataInvalid
	}
	expected := oldMeta.Generation
	reader, entry, err := s.openObjectEntry(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if entry.Generation != expected || entry.BodyLength != oldMeta.BodyLength {
		_ = reader.Close()
		return nil, nil, errGenerationStale
	}
	lease, err := s.acquireWriteIfGeneration(ctx, id, expected)
	if err != nil {
		_ = reader.Close()
		return nil, nil, err
	}
	key := indexKeyFor(id)
	sw, err := s.newStreamWriterWith(ctx, lease, id, newMeta, maxObjectSize, durability, &key, oldMeta.BodyLength, oldMeta.BodySHA256)
	if err != nil {
		_ = reader.Close()
		return nil, nil, err
	}
	return sw, reader, nil
}

// beginRevalidate200Stream acquires an expected-generation lease for a 200/203
// revalidation replacement and prepares the stream writer. Capacity enforcement
// excludes the current key so the object being replaced cannot be evicted to
// make room for its own replacement.
func (s *store) beginRevalidate200Stream(ctx context.Context, id objectIdentity, expected uint64, meta storedMetadata, maxObjectSize int64, durability durabilityMode) (*streamWriter, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := id.validate(); err != nil {
		return nil, err
	}
	if !durability.valid() {
		return nil, errPublishInvalid
	}
	lease, err := s.acquireWriteIfGeneration(ctx, id, expected)
	if err != nil {
		return nil, err
	}
	key := indexKeyFor(id)
	return s.newStreamWriterWith(ctx, lease, id, meta, maxObjectSize, durability, &key, 0, "")
}

func (s *store) newStreamWriterWith(ctx context.Context, lease *writeLease, id objectIdentity, meta storedMetadata, maxObjectSize int64, durability durabilityMode, exclude *indexKey, verifyLength int64, verifySHA256 string) (*streamWriter, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.RLock()
	ready := s.readyState
	maxObjectLimit := s.limits.MaxObjectSize
	maxSizeLimit := s.limits.MaxSize
	s.mu.RUnlock()
	if !ready {
		lease.release()
		return nil, errStoreNotReady
	}

	effective := effectiveMaxObjectSize(maxObjectSize, maxObjectLimit)
	if effective <= 0 && maxSizeLimit > 0 {
		effective = maxSizeLimit
	}

	meta.Schema = diskSchemaVersion
	meta.MetadataFormat = metadataFormatVersion
	meta.Identity = id
	meta.Generation = lease.fence + 1
	if meta.LastAccess.IsZero() {
		meta.LastAccess = s.now()
	}
	needed := effective + estimateMetadataLength(meta, effective)
	reserved, err := s.reserveCommitCapacityExcluding(ctx, needed, exclude)
	if err != nil {
		lease.release()
		return nil, err
	}

	if err := ensurePlainDirectory(s.fs, s.layout.tmpDir()); err != nil {
		s.settleReservation(reserved)
		lease.release()
		return nil, err
	}
	file, err := s.fs.createTemp(s.layout.tmpDir(), "body-*.body")
	if err != nil {
		s.settleReservation(reserved)
		lease.release()
		return nil, err
	}
	w := &streamWriter{
		store:        s,
		lease:        lease,
		id:           id,
		key:          indexKeyFor(id),
		fence:        lease.fence,
		meta:         meta,
		file:         file,
		tmp:          file.Name(),
		hasher:       sha256.New(),
		max:          effective,
		reserved:     reserved,
		durability:   durability,
		verifyLength: verifyLength,
		verifySHA256: verifySHA256,
	}
	if exclude != nil {
		w.excludeKey = *exclude
		w.excludeSelf = true
	}
	return w, nil
}

// Write always reports success to the reader chain. A cache-side failure stops
// further caching but keeps the origin bytes flowing to the client.
func (w *streamWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failed || w.finished || w.aborted {
		return len(p), nil
	}
	if w.max > 0 && int64(len(p)) > w.max-w.n {
		w.abortLocked(errStreamTooLarge)
		return len(p), nil
	}
	if _, err := w.file.Write(p); err != nil {
		w.abortLocked(err)
		return len(p), nil
	}
	_, _ = w.hasher.Write(p)
	w.n += int64(len(p))
	return len(p), nil
}

// finish commits the staged body only after the EOF, length and trailer checks
// pass. It never registers a partial object.
func (w *streamWriter) finish(ctx context.Context, expectedLength int64, trailerOK bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finished || w.aborted {
		return errStreamClosed
	}
	w.finished = true
	if w.failed {
		return w.failErr
	}
	if !trailerOK {
		w.abortLocked(errStreamTrailer)
		return errStreamTrailer
	}
	if expectedLength >= 0 && w.n != expectedLength {
		w.abortLocked(errStreamLengthMismatch)
		return errStreamLengthMismatch
	}
	if w.durability == durabilitySync {
		if err := w.file.Sync(); err != nil {
			w.abortLocked(err)
			return err
		}
	}
	if err := w.file.Close(); err != nil {
		w.abortLocked(err)
		return err
	}
	w.meta.BodyLength = w.n
	w.meta.BodySHA256 = hex.EncodeToString(w.hasher.Sum(nil))
	if w.verifySHA256 != "" && (w.meta.BodyLength != w.verifyLength || w.meta.BodySHA256 != w.verifySHA256) {
		w.abortLocked(errRefreshBodyMismatch)
		return errRefreshBodyMismatch
	}
	w.verified = true
	if err := w.meta.validate(w.max); err != nil {
		w.abortLocked(err)
		return err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			w.abortLocked(err)
			return err
		}
	}
	err := w.store.commitStream(ctx, w)
	if err != nil {
		if !w.logged {
			result, reason := classifyWriteError(err)
			w.notifyTerminalLocked(result, reason)
		}
		return err
	}
	w.notifyTerminalLocked("committed", "ok")
	return nil
}

// abort discards an in-progress write. It is safe to call after finish.
func (w *streamWriter) abort() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finished || w.aborted {
		return
	}
	w.aborted = true
	w.abortLocked(errStreamClosed)
}

// abortWithOutcome discards an in-progress write and records a static terminal
// outcome instead of classifying the cause. Callers that know why the stream
// stopped (client close, origin read error, refresh copy failure) use this so
// logs do not misclassify every abort as client_closed. It is safe after finish.
func (w *streamWriter) abortWithOutcome(result, reason string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finished || w.aborted {
		return
	}
	w.aborted = true
	w.abortLockedWithOutcome(errStreamClosed, result, reason)
}

// abortLocked cleans up the temporary file, reservation and lease. Callers hold
// w.mu.
func (w *streamWriter) abortLocked(cause error) {
	result, reason := classifyWriteError(cause)
	w.abortLockedWithOutcome(cause, result, reason)
}

func (w *streamWriter) abortLockedWithOutcome(cause error, result, reason string) {
	if !w.failed {
		w.failed = true
		w.failErr = cause
	}
	if !w.logged {
		if result == "" || reason == "" {
			result, reason = classifyWriteError(cause)
		}
		w.notifyTerminalLocked(result, reason)
	}
	// Resource errors (ENOSPC/EDQUOT) must flip the store unwritable just like
	// the T4 commit path; non-resource errors are ignored by the classifier.
	w.store.recordPublishFailure(cause)
	_ = w.file.Close()
	if w.tmp != "" {
		_ = w.store.fs.remove(w.tmp)
		w.tmp = ""
	}
	w.releaseResourcesLocked()
}

func (w *streamWriter) releaseResourcesLocked() {
	if w.reserved > 0 {
		w.store.settleReservation(w.reserved)
		w.reserved = 0
	}
	if w.lease != nil {
		w.lease.release()
		w.lease = nil
	}
}

// recordPublishFailure mirrors commitObject's ENOSPC/EDQUOT handling for the
// streaming path. Other errors leave the writable flag unchanged.
func (s *store) recordPublishFailure(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	s.recordPublishErrorLocked(err)
	s.mu.Unlock()
}

// commitStream publishes the staged body+metadata and registers the index entry
// under the generation fence. Any error rolls back the published files.
func (s *store) commitStream(ctx context.Context, w *streamWriter) error {
	published, err := publishStagedBodyGuarded(ctx, s.fs, s.layout, w.meta, w.tmp, w.durability,
		func(pub publishedObject) error { return s.rollbackPublishedAtFence(pub, w.fence) })
	if err != nil {
		w.abortLocked(err)
		return err
	}
	w.tmp = ""

	var oldBodies []string
	var oldBodyLengths []int64
	s.mu.Lock()
	seqOK := !w.trackInvalidation || s.invalidationStillCurrentLocked(w.id.BaseKeyHash, w.startInvalidation)
	fenceOK := s.generations[w.key] == w.fence && s.metadataRemovals[w.key] == 0
	if !s.readyState || !fenceOK || s.writers[w.key] != w.lease || !seqOK {
		storeReady := s.readyState
		writerOK := s.writers[w.key] == w.lease
		s.mu.Unlock()
		// A sequence-only rejection must restore any previous metadata rather
		// than leaving an index entry pointing at a deleted file.
		_ = s.rollbackPublished(published, w.fence, !fenceOK)
		w.releaseResourcesLocked()
		if !storeReady {
			return errStoreNotReady
		}
		if !writerOK {
			return errWriteLeaseReleased
		}
		return errGenerationStale
	}
	if old, ok := s.index.lookup(w.id); ok && old.Generation != published.Generation {
		s.subUsageLocked(old.MetadataLength)
		oldBody, pathErr := s.layout.bodyPath(old.Identity, old.Generation)
		if pathErr != nil {
			s.addPendingBodyLocked(w.key, old.Generation, pendingDeletion{BodyLength: old.BodyLength})
		} else if s.readRefs[w.key][old.Generation] == 0 {
			oldBodies = append(oldBodies, oldBody)
			oldBodyLengths = append(oldBodyLengths, old.BodyLength)
		} else {
			s.addPendingBodyLocked(w.key, old.Generation, pendingDeletion{BodyLength: old.BodyLength})
		}
	}
	s.addUsageLocked(published.BodyLength + published.MetadataLength)
	if w.reserved > 0 {
		s.settleReservationLocked(w.reserved)
		w.reserved = 0
	}
	s.index.upsert(indexEntry{
		Identity:       w.id,
		Generation:     published.Generation,
		Revision:       w.meta.Revision,
		Status:         w.meta.Status,
		BodyLength:     w.meta.BodyLength,
		MetadataLength: published.MetadataLength,
		Freshness:      w.meta.Freshness,
		LastAccess:     w.meta.LastAccess,
	})
	s.generations[w.key] = published.Generation
	needEnforce := s.limits.MaxSize > 0
	s.mu.Unlock()

	dropPublishedBackup(s.fs, published)
	for i, path := range oldBodies {
		_ = s.deleteBodyDirect(path, oldBodyLengths[i])
	}
	if w.lease != nil {
		w.lease.release()
		w.lease = nil
	}
	if needEnforce {
		if w.excludeSelf {
			_ = s.enforceCapacityExcluding(ctx, &w.excludeKey)
		} else {
			_ = s.enforceCapacity(ctx)
		}
	}
	return nil
}

// compile-time guard: streamWriter is an io.Writer for the tee.
var _ io.Writer = (*streamWriter)(nil)
