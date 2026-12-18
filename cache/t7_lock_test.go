package cache

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

const t7LockWaitTimeout = 10 * time.Second

type t7LockRetireResult struct {
	outcome retireOutcome
	err     error
}

type t7LockSnapshot struct {
	indexed        bool
	hasLedger      bool
	ledger         ledgerRecord
	generation     uint64
	usage          int64
	reserved       int64
	activeRemovals int
	writers        int
	writerPresent  bool
	storeFault     ledgerFault
}

type t7LockState struct {
	generation     uint64
	usage          int64
	activeRemovals int
	writers        int
	storeFault     ledgerFault
}

func t7LockWait[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(t7LockWaitTimeout):
		var zero T
		t.Fatalf("timed out waiting for %s", what)
		return zero
	}
}

func t7LockSnapshotAt(t *testing.T, st *store, id objectIdentity, ledgerID ledgerID) t7LockSnapshot {
	t.Helper()
	if !st.mu.TryRLock() {
		t.Fatal("metadata I/O held s.mu: TryRLock failed")
	}
	defer st.mu.RUnlock()

	_, indexed := st.index.lookup(id)
	rec, hasLedger := st.retiredLedger[ledgerID]
	var ledgerCopy ledgerRecord
	if hasLedger {
		ledgerCopy = *rec
	}
	key := indexKeyFor(id)
	return t7LockSnapshot{
		indexed:        indexed,
		hasLedger:      hasLedger,
		ledger:         ledgerCopy,
		generation:     st.generations[key],
		usage:          st.usage,
		reserved:       st.reserved,
		activeRemovals: st.activeRemovals,
		writers:        len(st.writers),
		writerPresent:  st.writers[key] != nil,
		storeFault:     st.storeFault,
	}
}

func t7LockReadState(t *testing.T, st *store, id objectIdentity) t7LockState {
	t.Helper()
	st.mu.RLock()
	defer st.mu.RUnlock()
	key := indexKeyFor(id)
	return t7LockState{
		generation:     st.generations[key],
		usage:          st.usage,
		activeRemovals: st.activeRemovals,
		writers:        len(st.writers),
		storeFault:     st.storeFault,
	}
}

func t7AssertRetiringSnapshot(t *testing.T, snap t7LockSnapshot, pub publishedObject, wantClaim ledgerClaimKind, wantUncertain, wantWriter bool, initialUsage int64) {
	t.Helper()
	if snap.indexed {
		t.Fatal("retiring object must not remain in serviceable index")
	}
	if !snap.hasLedger {
		t.Fatal("retiring ledger record missing")
	}
	if snap.ledger.Phase != ledgerPhaseRetiring {
		t.Fatalf("ledger phase = %q, want %q", snap.ledger.Phase, ledgerPhaseRetiring)
	}
	if snap.ledger.ClaimKind != wantClaim {
		t.Fatalf("ledger claim = %q, want %q", snap.ledger.ClaimKind, wantClaim)
	}
	if snap.ledger.MetaStateUncertain != wantUncertain {
		t.Fatalf("ledger uncertain = %v, want %v", snap.ledger.MetaStateUncertain, wantUncertain)
	}
	if wantClaim == claimMetadataRetry {
		if snap.ledger.ClaimToken == 0 {
			t.Fatal("active metadata retry claim has zero token")
		}
	} else if snap.ledger.ClaimToken != 0 {
		t.Fatalf("idle retiring ledger token = %d, want 0", snap.ledger.ClaimToken)
	}
	if wantUncertain {
		if snap.ledger.Fault == ledgerFaultNone {
			t.Fatal("uncertain retiring ledger missing fault")
		}
		if snap.storeFault == ledgerFaultNone {
			t.Fatal("uncertain retiring store missing observable fault")
		}
	} else {
		if snap.ledger.Fault != ledgerFaultNone {
			t.Fatalf("retiring ledger fault = %q, want none", snap.ledger.Fault)
		}
		if snap.storeFault != ledgerFaultNone {
			t.Fatalf("store fault = %q, want none", snap.storeFault)
		}
	}
	if snap.ledger.MetadataLength != pub.MetadataLength || snap.ledger.BodyLength != pub.BodyLength {
		t.Fatalf("ledger lengths = metadata %d body %d, want metadata %d body %d",
			snap.ledger.MetadataLength, snap.ledger.BodyLength, pub.MetadataLength, pub.BodyLength)
	}
	if snap.generation != pub.Generation {
		t.Fatalf("generation = %d, want %d", snap.generation, pub.Generation)
	}
	if snap.usage != initialUsage {
		t.Fatalf("usage during retirement = %d, want %d", snap.usage, initialUsage)
	}
	if snap.reserved != 0 {
		t.Fatalf("reserved during retirement = %d, want 0", snap.reserved)
	}
	if snap.activeRemovals != 1 {
		t.Fatalf("active removals = %d, want 1", snap.activeRemovals)
	}
	if wantWriter {
		if !snap.writerPresent || snap.writers != 1 {
			t.Fatalf("writers = %d (present=%v), want one active writer", snap.writers, snap.writerPresent)
		}
	} else if snap.writerPresent || snap.writers != 0 {
		t.Fatalf("writers = %d (present=%v), want no active writer", snap.writers, snap.writerPresent)
	}
}

func t7LockAssertNotServiceable(t *testing.T, st *store, id objectIdentity) {
	t.Helper()
	reader, _, err := st.openObjectEntry(context.Background(), id)
	if err == nil {
		_ = reader.Close()
		t.Fatal("retiring object must not be serviceable")
	}
}

func t7LockAssertWritersBlocked(t *testing.T, st *store, id objectIdentity, generation uint64) {
	t.Helper()
	if lease, err := st.acquireWrite(context.Background(), id); err == nil {
		lease.release()
		t.Fatal("acquireWrite succeeded for retiring object")
	} else if !errors.Is(err, errWriteLeaseBusy) {
		t.Fatalf("acquireWrite = %v, want errWriteLeaseBusy", err)
	}
	if lease, err := st.acquireWriteIfGeneration(context.Background(), id, generation); err == nil {
		lease.release()
		t.Fatal("acquireWriteIfGeneration succeeded for retiring object")
	} else if !errors.Is(err, errWriteLeaseBusy) {
		t.Fatalf("acquireWriteIfGeneration = %v, want errWriteLeaseBusy", err)
	}
}

func TestT7MetadataDeleteLockDoesNotHoldStoreLock(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	removeEntered := make(chan struct{}, 1)
	releaseRemove := make(chan error, 1)
	var metaPath string
	fs.remove = func(path string) error {
		if metaPath != "" && path == metaPath {
			removeEntered <- struct{}{}
			if err := <-releaseRemove; err != nil {
				return err
			}
		}
		return origRemove(path)
	}

	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(60)
	pub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	metaPath = pub.MetadataPath
	ledgerID := ledgerIDFor(id, pub.Generation)
	initialUsage := t7Usage(t, st)
	t.Cleanup(func() {
		select {
		case releaseRemove <- errT4DInjected:
		default:
		}
	})

	done := make(chan t7LockRetireResult, 1)
	go func() {
		outcome, err := st.retireObjectIfGeneration(context.Background(), id, pub.Generation)
		done <- t7LockRetireResult{outcome: outcome, err: err}
	}()
	t7LockWait(t, removeEntered, "sync retirement metadata delete")

	snap := t7LockSnapshotAt(t, st, id, ledgerID)
	t7AssertRetiringSnapshot(t, snap, pub, claimNone, false, true, initialUsage)
	if !st.ready() {
		t.Fatal("store must remain ready during normal retirement I/O")
	}
	if _, err := os.Stat(pub.MetadataPath); err != nil {
		t.Fatalf("metadata must remain while delete I/O is blocked: %v", err)
	}
	t7LockAssertNotServiceable(t, st, id)
	t7LockAssertWritersBlocked(t, st, id, pub.Generation)
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate during retiring: %v", err)
	}
	snap = t7LockSnapshotAt(t, st, id, ledgerID)
	t7AssertRetiringSnapshot(t, snap, pub, claimNone, false, true, initialUsage)

	releaseRemove <- nil
	res := t7LockWait(t, done, "sync retirement completion")
	if res.err != nil || res.outcome != retireOutcomeRetired {
		t.Fatalf("retire outcome=%v err=%v, want retired/nil", res.outcome, res.err)
	}
	if _, err := os.Stat(pub.MetadataPath); !os.IsNotExist(err) {
		t.Fatalf("metadata must be removed after retirement: %v", err)
	}
	if _, err := os.Stat(pub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("body must be cleaned synchronously when no readers remain: %v", err)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerID); ok {
		t.Fatal("ledger must be removed after body cleanup")
	}
	state := t7LockReadState(t, st, id)
	if state.generation != pub.Generation+1 {
		t.Fatalf("generation = %d, want %d", state.generation, pub.Generation+1)
	}
	if state.usage != 0 {
		t.Fatalf("usage after retirement = %d, want 0", state.usage)
	}
	if state.activeRemovals != 0 || state.writers != 0 || state.storeFault != ledgerFaultNone {
		t.Fatalf("post-retirement state = %+v", state)
	}
	if !st.ready() || st.recoveryError() != nil {
		t.Fatal("store must be ready after successful retirement")
	}
	if entry, ok := st.entry(id); ok {
		t.Fatalf("retired object must not remain indexed: %+v", entry)
	}

	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain after cleanup: %v", err)
	}
}

func TestT7MetadataReverifyLockDoesNotHoldStoreLock(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	origOpen := fs.open
	removeEntered := make(chan struct{}, 1)
	releaseRemove := make(chan error, 1)
	verifyEntered := make(chan struct{}, 1)
	releaseVerify := make(chan error, 1)
	var metaPath string
	fs.remove = func(path string) error {
		if metaPath != "" && path == metaPath {
			removeEntered <- struct{}{}
			if err := <-releaseRemove; err != nil {
				return err
			}
		}
		return origRemove(path)
	}
	fs.open = func(path string) (storeReadFile, error) {
		if metaPath != "" && path == metaPath {
			verifyEntered <- struct{}{}
			if err := <-releaseVerify; err != nil {
				return nil, err
			}
		}
		return origOpen(path)
	}

	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(61)
	pub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	metaPath = pub.MetadataPath
	ledgerID := ledgerIDFor(id, pub.Generation)
	initialUsage := t7Usage(t, st)
	t.Cleanup(func() {
		select {
		case releaseRemove <- errT4DInjected:
		default:
		}
		select {
		case releaseVerify <- errT4DInjected:
		default:
		}
	})

	done := make(chan t7LockRetireResult, 1)
	go func() {
		outcome, err := st.retireObjectIfGeneration(context.Background(), id, pub.Generation)
		done <- t7LockRetireResult{outcome: outcome, err: err}
	}()
	t7LockWait(t, removeEntered, "sync retirement metadata delete")
	snap := t7LockSnapshotAt(t, st, id, ledgerID)
	t7AssertRetiringSnapshot(t, snap, pub, claimNone, false, true, initialUsage)

	releaseRemove <- errT4DInjected
	t7LockWait(t, verifyEntered, "sync retirement metadata reverify")
	snap = t7LockSnapshotAt(t, st, id, ledgerID)
	t7AssertRetiringSnapshot(t, snap, pub, claimNone, false, true, initialUsage)
	if !st.ready() {
		t.Fatal("store must remain ready during metadata reverify I/O")
	}
	if _, err := os.Stat(pub.MetadataPath); err != nil {
		t.Fatalf("metadata must remain during failed-delete reverify: %v", err)
	}
	t7LockAssertNotServiceable(t, st, id)
	t7LockAssertWritersBlocked(t, st, id, pub.Generation)

	releaseVerify <- nil
	res := t7LockWait(t, done, "sync retirement rollback")
	if res.outcome != retireOutcomeRolledBack || !errors.Is(res.err, errT4DInjected) {
		t.Fatalf("retire outcome=%v err=%v, want rolledBack/injected", res.outcome, res.err)
	}
	if _, err := os.Stat(pub.MetadataPath); err != nil {
		t.Fatalf("metadata must remain after rollback: %v", err)
	}
	if _, err := os.Stat(pub.BodyPath); err != nil {
		t.Fatalf("body must remain after rollback: %v", err)
	}
	entry, ok := st.entry(id)
	if !ok || entry.Generation != pub.Generation {
		t.Fatalf("restored index entry = %+v ok=%v", entry, ok)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerID); ok {
		t.Fatal("ledger must be removed after rollback")
	}
	state := t7LockReadState(t, st, id)
	if state.generation != pub.Generation || state.usage != initialUsage ||
		state.activeRemovals != 0 || state.writers != 0 || state.storeFault != ledgerFaultNone {
		t.Fatalf("post-rollback state = %+v, want generation %d usage %d", state, pub.Generation, initialUsage)
	}
	if !st.ready() || st.recoveryError() != nil {
		t.Fatal("store must be ready after rollback")
	}
	reader, _, err := st.openObjectEntry(context.Background(), id)
	if err != nil {
		t.Fatalf("open after rollback: %v", err)
	}
	_ = reader.Close()
	lease, err := st.acquireWriteIfGeneration(context.Background(), id, pub.Generation)
	if err != nil {
		t.Fatalf("expected-generation writer after rollback: %v", err)
	}
	lease.release()
}

func t7SetupUncertainRetiringStore(t *testing.T, n byte) (*store, objectIdentity, publishedObject) {
	t.Helper()
	layout := newObjectLayout(t.TempDir())
	baseFS := newStoreFS()
	fs := baseFS
	origRemove := fs.remove
	origOpen := fs.open
	var metaPath string
	failMeta := false
	fs.remove = func(path string) error {
		if failMeta && path == metaPath {
			return errT4DInjected
		}
		return origRemove(path)
	}
	fs.open = func(path string) (storeReadFile, error) {
		if failMeta && path == metaPath {
			return nil, errT4DInjected
		}
		return origOpen(path)
	}

	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(n)
	pub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	metaPath = pub.MetadataPath
	failMeta = true
	outcome, err := st.retireObjectIfGeneration(context.Background(), id, pub.Generation)
	if outcome != retireOutcomeUncertain || !errors.Is(err, errRetireStateUncertain) {
		t.Fatalf("setup uncertain retire outcome=%v err=%v, want uncertain/nil-state", outcome, err)
	}
	if st.ready() {
		t.Fatal("setup uncertain retiring store must not be ready")
	}
	st.fs.remove = baseFS.remove
	st.fs.open = baseFS.open
	return st, id, pub
}

func TestT7MaintenanceMetadataDeleteLockDoesNotHoldStoreLock(t *testing.T) {
	st, id, pub := t7SetupUncertainRetiringStore(t, 62)
	ledgerID := ledgerIDFor(id, pub.Generation)
	initialUsage := t7Usage(t, st)
	baseRemove := st.fs.remove
	deleteEntered := make(chan struct{}, 1)
	releaseDelete := make(chan error, 1)
	st.fs.remove = func(path string) error {
		if path == pub.MetadataPath {
			deleteEntered <- struct{}{}
			if err := <-releaseDelete; err != nil {
				return err
			}
		}
		return baseRemove(path)
	}
	t.Cleanup(func() {
		select {
		case releaseDelete <- errT4DInjected:
		default:
		}
	})

	done := make(chan error, 1)
	go func() {
		done <- st.maintain(context.Background())
	}()
	t7LockWait(t, deleteEntered, "maintenance metadata delete")

	snap := t7LockSnapshotAt(t, st, id, ledgerID)
	t7AssertRetiringSnapshot(t, snap, pub, claimMetadataRetry, true, false, initialUsage)
	if st.ready() {
		t.Fatal("store must not be ready during uncertain maintenance retry")
	}
	if _, err := os.Stat(pub.MetadataPath); err != nil {
		t.Fatalf("metadata must remain while maintenance delete is blocked: %v", err)
	}
	if _, err := os.Stat(pub.BodyPath); err != nil {
		t.Fatalf("body must remain while maintenance delete is blocked: %v", err)
	}
	t7LockAssertNotServiceable(t, st, id)
	t7LockAssertWritersBlocked(t, st, id, pub.Generation)

	releaseDelete <- nil
	if err := t7LockWait(t, done, "maintenance metadata retirement"); err != nil {
		t.Fatalf("maintain after metadata retirement: %v", err)
	}
	if _, err := os.Stat(pub.MetadataPath); !os.IsNotExist(err) {
		t.Fatalf("metadata must be removed after maintenance retry: %v", err)
	}
	if _, err := os.Stat(pub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("retired body must be cleaned after maintenance retry: %v", err)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerID); ok {
		t.Fatal("ledger must be removed after maintenance cleanup")
	}
	state := t7LockReadState(t, st, id)
	if state.generation != pub.Generation+1 || state.usage != 0 ||
		state.activeRemovals != 0 || state.writers != 0 || state.storeFault != ledgerFaultNone {
		t.Fatalf("post-maintenance state = %+v", state)
	}
	if !st.ready() || st.recoveryError() != nil {
		t.Fatal("store must be ready after maintenance heals retirement")
	}
}

func TestT7MaintenanceMetadataReverifyLockDoesNotHoldStoreLock(t *testing.T) {
	st, id, pub := t7SetupUncertainRetiringStore(t, 63)
	ledgerID := ledgerIDFor(id, pub.Generation)
	initialUsage := t7Usage(t, st)
	baseRemove := st.fs.remove
	baseOpen := st.fs.open
	st.fs.remove = func(path string) error {
		if path == pub.MetadataPath {
			return errT4DInjected
		}
		return baseRemove(path)
	}
	verifyEntered := make(chan struct{}, 1)
	releaseVerify := make(chan struct{}, 1)
	openCalls := 0
	st.fs.open = func(path string) (storeReadFile, error) {
		if path == pub.MetadataPath {
			openCalls++
			if openCalls == 2 {
				verifyEntered <- struct{}{}
				<-releaseVerify
			}
		}
		return baseOpen(path)
	}
	t.Cleanup(func() {
		select {
		case releaseVerify <- struct{}{}:
		default:
		}
	})

	done := make(chan error, 1)
	go func() {
		done <- st.maintain(context.Background())
	}()
	t7LockWait(t, verifyEntered, "maintenance metadata reverify")

	snap := t7LockSnapshotAt(t, st, id, ledgerID)
	t7AssertRetiringSnapshot(t, snap, pub, claimMetadataRetry, true, false, initialUsage)
	if st.ready() {
		t.Fatal("store must not be ready during maintenance metadata reverify")
	}
	if _, err := os.Stat(pub.MetadataPath); err != nil {
		t.Fatalf("metadata must remain during maintenance reverify: %v", err)
	}
	if _, err := os.Stat(pub.BodyPath); err != nil {
		t.Fatalf("body must remain during maintenance reverify: %v", err)
	}
	t7LockAssertNotServiceable(t, st, id)
	t7LockAssertWritersBlocked(t, st, id, pub.Generation)

	releaseVerify <- struct{}{}
	if err := t7LockWait(t, done, "maintenance metadata reverify failure"); err != nil {
		t.Fatalf("maintain after failed metadata reverify: %v", err)
	}
	if _, err := os.Stat(pub.MetadataPath); err != nil {
		t.Fatalf("metadata must remain after failed maintenance reverify: %v", err)
	}
	if _, err := os.Stat(pub.BodyPath); err != nil {
		t.Fatalf("body must remain after failed maintenance reverify: %v", err)
	}
	rec, ok := t7LedgerRecord(t, st, ledgerID)
	if !ok || rec.Phase != ledgerPhaseRetiring || rec.ClaimKind != claimNone ||
		!rec.MetaStateUncertain || rec.Fault == ledgerFaultNone || rec.CleanupInRetry {
		t.Fatalf("ledger after failed maintenance reverify = %+v ok=%v", rec, ok)
	}
	state := t7LockReadState(t, st, id)
	if state.generation != pub.Generation || state.usage != initialUsage ||
		state.activeRemovals != 0 || state.writers != 0 || state.storeFault == ledgerFaultNone {
		t.Fatalf("post-failed-reverify state = %+v, want generation %d usage %d", state, pub.Generation, initialUsage)
	}
	if st.ready() {
		t.Fatal("store must remain not ready after failed maintenance reverify")
	}
	if st.recoveryError() == nil {
		t.Fatal("failed maintenance reverify must keep observable store fault")
	}
	if entry, ok := st.entry(id); ok {
		t.Fatalf("uncertain retiring object must not be indexed: %+v", entry)
	}
	t7LockAssertNotServiceable(t, st, id)
	t7LockAssertWritersBlocked(t, st, id, pub.Generation)
}
