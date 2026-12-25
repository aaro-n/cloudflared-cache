package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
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

	errLedgerInvalidGeneration  = errors.New("cache ledger invalid generation")
	errLedgerDuplicate          = errors.New("cache ledger duplicate entry")
	errLedgerPendingConflict    = errors.New("cache ledger pending body conflict")
	errLedgerGenerationMismatch = errors.New("cache ledger generation mismatch")
	errLedgerClaimDenied        = errors.New("cache ledger claim denied")
	errLedgerEntryMissing       = errors.New("cache ledger entry missing")
	errLedgerTokenExhausted     = errors.New("cache ledger claim token exhausted")
	errStoreLedgerFault         = errors.New("cache store ledger fault")
	errRetireStateUncertain     = errors.New("cache retirement metadata state uncertain")
)

// ledgerPhase tracks one retired body through metadata removal and physical
// cleanup. Usage is deducted only when a physical removal is confirmed: metadata
// at metadata retirement, body at body cleanup success.
type ledgerPhase string

const (
	ledgerPhaseRetiring       ledgerPhase = "retiring"
	ledgerPhaseRetired        ledgerPhase = "retired"
	ledgerPhaseCleanupPending ledgerPhase = "cleanupPending"
)

// ledgerClaimKind separates metadata retry from body cleanup so the two async
// operations can share one claim slot without racing each other.
type ledgerClaimKind string

const (
	claimNone          ledgerClaimKind = "none"
	claimMetadataRetry ledgerClaimKind = "metadataRetry"
	claimBodyCleanup   ledgerClaimKind = "bodyCleanup"
)

type ledgerFault string

const (
	ledgerFaultNone               ledgerFault = ""
	ledgerFaultMetadataUnknown    ledgerFault = "metadataUnknown"
	ledgerFaultMetadataUnreadable ledgerFault = "metadataUnreadable"
	ledgerFaultMetadataInvalid    ledgerFault = "metadataInvalid"
	ledgerFaultMetadataMismatch   ledgerFault = "metadataIdentityMismatch"
	ledgerFaultGenerationMismatch ledgerFault = "generationMismatch"
	ledgerFaultTokenOverflow      ledgerFault = "tokenOverflow"
)

// ledgerID is the retirement identity. A body path is generation specific, so
// path alone cannot distinguish two generations of the same key.
type ledgerID struct {
	key        indexKey
	generation uint64
}

func ledgerIDFor(id objectIdentity, generation uint64) ledgerID {
	return ledgerID{key: indexKeyFor(id), generation: generation}
}

type ledgerRecord struct {
	ID                 ledgerID
	Identity           objectIdentity
	BodyPath           string
	BodyLength         int64
	MetadataLength     int64
	Phase              ledgerPhase
	ClaimKind          ledgerClaimKind
	ClaimToken         uint64 // active token, or last issued token when ClaimKind == none
	CleanupInRetry     bool
	MetaStateUncertain bool
	Fault              ledgerFault
	// Invalidated marks a retirement that overlapped PD-06A target URI
	// invalidation. A rolled-back retirement must not resurrect the object.
	Invalidated bool
}

type ledgerClaim struct {
	ID    ledgerID
	Kind  ledgerClaimKind
	Token uint64
}

// beginRetiringLedgerLocked registers the retirement barrier. It does not touch
// usage: the indexed entry's bytes remain counted until physical removals are
// confirmed. The caller holds s.mu and removes the index entry in the same
// critical section.
func (s *store) beginRetiringLedgerLocked(entry indexEntry, bodyPath string) (ledgerID, error) {
	if entry.Generation == 0 {
		return ledgerID{}, errLedgerInvalidGeneration
	}
	key := indexKeyFor(entry.Identity)
	id := ledgerID{key: key, generation: entry.Generation}
	if s.retiredLedger == nil {
		s.retiredLedger = make(map[ledgerID]*ledgerRecord)
	}
	if _, exists := s.retiredLedger[id]; exists {
		return id, errLedgerDuplicate
	}
	if pending := s.pendingBodies[key]; pending != nil {
		if _, exists := pending[entry.Generation]; exists {
			return id, errLedgerPendingConflict
		}
	}
	if s.generations[key] != entry.Generation {
		return id, errLedgerGenerationMismatch
	}
	s.retiredLedger[id] = &ledgerRecord{
		ID:             id,
		Identity:       entry.Identity,
		BodyPath:       bodyPath,
		BodyLength:     entry.BodyLength,
		MetadataLength: entry.MetadataLength,
		Phase:          ledgerPhaseRetiring,
		ClaimKind:      claimNone,
	}
	return id, nil
}

// claimLedgerLocked acquires the single claim slot for one ledger record. A
// phase only accepts its matching operation kind. Token overflow fails closed:
// the record keeps its state and usage, and the token never wraps.
func (s *store) claimLedgerLocked(id ledgerID, kind ledgerClaimKind) (ledgerClaim, error) {
	if s.closedLocked() {
		return ledgerClaim{}, errStoreClosed
	}
	rec, ok := s.retiredLedger[id]
	if !ok {
		return ledgerClaim{}, errLedgerEntryMissing
	}
	if !rec.canClaim(kind) {
		return ledgerClaim{}, errLedgerClaimDenied
	}
	if rec.ClaimToken == math.MaxUint64 {
		rec.Fault = ledgerFaultTokenOverflow
		s.refreshStoreFaultLocked()
		return ledgerClaim{}, errLedgerTokenExhausted
	}
	rec.ClaimToken++
	rec.ClaimKind = kind
	if kind == claimBodyCleanup {
		rec.CleanupInRetry = false
	}
	return ledgerClaim{ID: id, Kind: kind, Token: rec.ClaimToken}, nil
}

func (rec *ledgerRecord) canClaim(kind ledgerClaimKind) bool {
	if rec == nil || rec.ClaimKind != claimNone {
		return false
	}
	switch rec.Phase {
	case ledgerPhaseRetiring:
		return kind == claimMetadataRetry && rec.MetaStateUncertain
	case ledgerPhaseRetired:
		return kind == claimBodyCleanup
	case ledgerPhaseCleanupPending:
		return kind == claimBodyCleanup && rec.CleanupInRetry
	default:
		return false
	}
}

func (s *store) validLedgerClaimLocked(c ledgerClaim) (*ledgerRecord, bool) {
	if c.Kind == claimNone {
		return nil, false
	}
	rec, ok := s.retiredLedger[c.ID]
	if !ok || rec.ClaimKind != c.Kind || rec.ClaimToken != c.Token {
		return nil, false
	}
	return rec, true
}

// completeMetadataRetirementLocked finishes the synchronous retirement path.
// It deducts metadata bytes once, advances the generation fence, and moves the
// record to retired while body bytes stay counted.
func (s *store) completeMetadataRetirementLocked(id ledgerID) bool {
	rec, ok := s.retiredLedger[id]
	if !ok || rec.Phase != ledgerPhaseRetiring || rec.ClaimKind != claimNone {
		return false
	}
	return s.finishMetadataRemovalLocked(rec)
}

func (s *store) completeMetadataRetryClaimLocked(c ledgerClaim) bool {
	rec, ok := s.validLedgerClaimLocked(c)
	if !ok || c.Kind != claimMetadataRetry || rec.Phase != ledgerPhaseRetiring {
		return false
	}
	if s.finishMetadataRemovalLocked(rec) {
		return true
	}
	// Completion failed (for example a generation mismatch). Release the
	// active claim and keep the record uncertain/faulted so it is isolated and
	// cannot permanently occupy the single claim slot.
	rec.ClaimKind = claimNone
	rec.ClaimToken = 0
	rec.MetaStateUncertain = true
	if rec.Fault == ledgerFaultNone {
		rec.Fault = ledgerFaultMetadataUnknown
	}
	s.refreshStoreFaultLocked()
	return false
}

func (s *store) finishMetadataRemovalLocked(rec *ledgerRecord) bool {
	if s.generations[rec.ID.key] != rec.ID.generation {
		rec.Fault = ledgerFaultGenerationMismatch
		s.refreshStoreFaultLocked()
		return false
	}
	s.subUsageLocked(rec.MetadataLength)
	rec.MetadataLength = 0
	s.generations[rec.ID.key] = rec.ID.generation + 1
	rec.Phase = ledgerPhaseRetired
	rec.ClaimKind = claimNone
	rec.ClaimToken = 0
	rec.CleanupInRetry = false
	rec.MetaStateUncertain = false
	rec.Fault = ledgerFaultNone
	s.refreshStoreFaultLocked()
	return true
}

// rollbackRetiringLedgerLocked removes the retirement barrier only when the
// object state is still known-good. Usage and generation stay untouched.
func (s *store) rollbackRetiringLedgerLocked(id ledgerID) bool {
	rec, ok := s.retiredLedger[id]
	if !ok || rec.Phase != ledgerPhaseRetiring || rec.ClaimKind != claimNone {
		return false
	}
	if rec.MetaStateUncertain || rec.Fault != ledgerFaultNone {
		return false
	}
	delete(s.retiredLedger, id)
	s.refreshStoreFaultLocked()
	return true
}

func (s *store) markRetiringUncertainLocked(id ledgerID, fault ledgerFault) bool {
	rec, ok := s.retiredLedger[id]
	if !ok || rec.Phase != ledgerPhaseRetiring || rec.ClaimKind != claimNone {
		return false
	}
	rec.MetaStateUncertain = true
	rec.Fault = fault
	s.refreshStoreFaultLocked()
	return true
}

func (s *store) failMetadataRetryClaimLocked(c ledgerClaim, fault ledgerFault) bool {
	rec, ok := s.validLedgerClaimLocked(c)
	if !ok || c.Kind != claimMetadataRetry || rec.Phase != ledgerPhaseRetiring {
		return false
	}
	rec.ClaimKind = claimNone
	rec.MetaStateUncertain = true
	rec.Fault = fault
	s.refreshStoreFaultLocked()
	return true
}

// completeBodyCleanupClaimLocked removes the ledger record and deducts its body
// bytes exactly once. Stale tokens no-op without touching usage.
func (s *store) completeBodyCleanupClaimLocked(c ledgerClaim) bool {
	rec, ok := s.validLedgerClaimLocked(c)
	if !ok || c.Kind != claimBodyCleanup {
		return false
	}
	if rec.Phase != ledgerPhaseRetired && rec.Phase != ledgerPhaseCleanupPending {
		rec.ClaimKind = claimNone
		rec.ClaimToken = 0
		rec.CleanupInRetry = true
		return false
	}
	s.subUsageLocked(rec.BodyLength)
	delete(s.retiredLedger, c.ID)
	s.refreshStoreFaultLocked()
	s.markGenerationReclaimableLocked(c.ID.key)
	return true
}

// failBodyCleanupClaimLocked releases the active claim and records that a
// failed physical delete needs a maintenance re-claim with a new token.
func (s *store) failBodyCleanupClaimLocked(c ledgerClaim) bool {
	rec, ok := s.validLedgerClaimLocked(c)
	if !ok || c.Kind != claimBodyCleanup {
		return false
	}
	if rec.Phase != ledgerPhaseRetired && rec.Phase != ledgerPhaseCleanupPending {
		return false
	}
	rec.Phase = ledgerPhaseCleanupPending
	rec.ClaimKind = claimNone
	rec.CleanupInRetry = true
	return true
}

// ledgerCleanupRetryValidLocked validates a queued body retry item while it is
// waiting for maintenance. After a re-claim the item must be updated to the new
// active token, so the old token no longer validates.
func (s *store) ledgerCleanupRetryValidLocked(id ledgerID, token uint64) bool {
	rec, ok := s.retiredLedger[id]
	if !ok {
		return false
	}
	return rec.Phase == ledgerPhaseCleanupPending &&
		rec.ClaimKind == claimNone &&
		rec.CleanupInRetry &&
		rec.ClaimToken == token
}

func (s *store) refreshStoreFaultLocked() {
	fault := ledgerFaultNone
	for _, rec := range s.retiredLedger {
		if rec.Fault != ledgerFaultNone {
			fault = rec.Fault
			break
		}
		if rec.MetaStateUncertain {
			fault = ledgerFaultMetadataUnknown
			break
		}
	}
	s.storeFault = fault
}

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
	if s.metadataRemovals[key] > 0 {
		return nil, errWriteLeaseBusy
	}
	if s.hasRetiringLedgerLocked(key) {
		return nil, errWriteLeaseBusy
	}
	lease := &writeLease{store: s, id: id, key: key, fence: s.generations[key]}
	s.writers[key] = lease
	return lease, nil
}

// acquireWriteIfGeneration acquires a write lease only when the indexed object
// still exists at expected. The existence, generation, writer slot and retiring
// barrier checks all happen in one s.mu critical section; any failure leaves no
// lease behind. It is for refreshing an existing object, not for publishing the
// first generation after retirement.
func (s *store) acquireWriteIfGeneration(ctx context.Context, id objectIdentity, expected uint64) (*writeLease, error) {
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
	if s.metadataRemovals[key] > 0 {
		return nil, errWriteLeaseBusy
	}
	if s.hasRetiringLedgerLocked(key) {
		return nil, errWriteLeaseBusy
	}
	entry, ok := s.index.lookup(id)
	if !ok || entry.Generation != expected {
		return nil, errGenerationStale
	}
	lease := &writeLease{store: s, id: id, key: key, fence: expected}
	s.writers[key] = lease
	return lease, nil
}

// hasRetiringLedgerLocked reports whether a same-key retirement still blocks
// new writers. Retired/cleanupPending records do not block a new generation;
// they only keep their own body bytes accounted until cleanup succeeds.
func (s *store) hasRetiringLedgerLocked(key indexKey) bool {
	for id, rec := range s.retiredLedger {
		if id.key == key && rec.Phase == ledgerPhaseRetiring {
			return true
		}
	}
	return false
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
	l.store.markGenerationReclaimableLocked(l.key)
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

	published, err := publishObjectGuarded(ctx, s.fs, s.layout, meta, body, effective, durability,
		func(pub publishedObject) error { return s.rollbackPublishedAtFence(pub, fence) })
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
	if !s.readyState || s.generations[key] != fence || s.writers[key] != lease || s.metadataRemovals[key] > 0 {
		storeReady := s.readyState
		writerOK := s.writers[key] == lease
		fenceOK := s.generations[key] == fence && s.metadataRemovals[key] == 0
		s.settleReservationLocked(reserved)
		s.mu.Unlock()
		_ = s.rollbackPublished(published, fence, !fenceOK)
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

	dropPublishedBackup(s.fs, published)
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
	return s.removeObjectGeneration(ctx, id, 0, useTrash)
}

// removeObjectIfGeneration removes an object only when its indexed generation
// still matches want. A zero want keeps the unconditional invalidate/evict
// semantics. F8 uses this so a delayed corruption invalidation cannot delete a
// generation published after the corrupt one was observed.
func (s *store) removeObjectIfGeneration(ctx context.Context, id objectIdentity, want uint64) error {
	return s.removeObjectGeneration(ctx, id, want, false)
}

func (s *store) removeObjectGeneration(ctx context.Context, id objectIdentity, want uint64, useTrash bool) error {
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

	s.mu.Lock()
	if s.closedLocked() {
		s.mu.Unlock()
		return errStoreClosed
	}
	if !s.readyState {
		s.mu.Unlock()
		return errStoreNotReady
	}
	if s.hasRetiringLedgerLocked(key) {
		s.mu.Unlock()
		return nil
	}
	entry, found := s.index.lookup(id)
	if want != 0 && (!found || entry.Generation != want) {
		// The pinned generation is gone or was replaced: no-op without touching
		// the fence, metadata, index, or usage.
		s.mu.Unlock()
		return nil
	}
	if !found {
		// Advance the fence even when no entry exists, so a writer that acquired
		// a lease before this invalidation cannot later publish over it.
		s.generations[key]++
		s.markGenerationReclaimableLocked(key)
		s.mu.Unlock()
		return nil
	}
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
	s.activeRemovals++
	s.metadataRemovals[key]++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.activeRemovals--
		s.mu.Unlock()
	}()

	// D52 removes metadata before mutating the index. Filesystem work runs
	// outside store.mu; metadataRemovals blocks new writers and retirements for
	// this key so the captured entry cannot change underneath the removal. If
	// the remove fails, the object remains fully intact in the index.
	if removeErr := s.fs.remove(metaPath); removeErr != nil && !os.IsNotExist(removeErr) {
		s.mu.Lock()
		s.endMetadataRemovalLocked(key)
		s.mu.Unlock()
		return removeErr
	}

	var deleteBody bool
	s.mu.Lock()
	s.endMetadataRemovalLocked(key)
	if s.closed {
		// Shutdown timed out while the metadata remove was in flight; leave
		// index/usage repair to restart recovery instead of mutating a closed
		// store. The metadata is already gone, so recovery removes the orphan
		// body rather than resurrecting the object.
		s.mu.Unlock()
		return errStoreClosed
	}
	// Advance the fence so a writer that acquired a lease before this
	// invalidation cannot later publish over it.
	s.generations[key]++
	if cur, ok := s.index.lookup(id); ok && cur.Generation == generation {
		s.index.remove(id)
		s.subUsageLocked(metaLength)
		if s.readRefs[key][generation] == 0 {
			deleteBody = true
		} else {
			s.addPendingBodyLocked(key, generation, pendingDeletion{BodyLength: bodyLength, UseTrash: useTrash})
		}
	}
	if !deleteBody {
		s.markGenerationReclaimableLocked(key)
		s.mu.Unlock()
		return nil
	}
	s.beginKeyRemovalLocked(key)
	s.mu.Unlock()

	var removeErr error
	if useTrash {
		removeErr = s.trashBody(key, generation, bodyPath, bodyLength)
	} else {
		removeErr = s.deleteBodyDirect(bodyPath, bodyLength)
	}
	s.endKeyRemoval(key)
	return removeErr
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
	s.retiredLedger = make(map[ledgerID]*ledgerRecord)
	s.storeFault = ledgerFaultNone
	s.activeKeyRemovals = make(map[indexKey]int)
	s.metadataRemovals = make(map[indexKey]int)
	s.generationReclaimCandidates = nil
	s.generationReclaimQueued = make(map[indexKey]struct{})
}
