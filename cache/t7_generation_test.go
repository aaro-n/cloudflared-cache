package cache

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"strings"
	"sync"
	"testing"
)

func t7LedgerStore(t *testing.T, limits storeLimits) *store {
	t.Helper()
	layout := newObjectLayout(t.TempDir())
	return t4eStore(t, layout, newStoreFS(), limits)
}

func t7BeginRetiring(t *testing.T, st *store, id objectIdentity, generation uint64, bodyLen, metaLen int64) ledgerID {
	t.Helper()
	key := indexKeyFor(id)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.generations[key] = generation
	st.addUsageLocked(bodyLen + metaLen)
	entry := indexEntry{
		Identity:       id,
		Generation:     generation,
		BodyLength:     bodyLen,
		MetadataLength: metaLen,
		Status:         200,
	}
	ledgerID, err := st.beginRetiringLedgerLocked(entry, "unused-body-path")
	if err != nil {
		t.Fatalf("begin retiring ledger: %v", err)
	}
	return ledgerID
}

func t7LedgerRecord(t *testing.T, st *store, id ledgerID) (ledgerRecord, bool) {
	t.Helper()
	st.mu.RLock()
	defer st.mu.RUnlock()
	rec, ok := st.retiredLedger[id]
	if !ok {
		return ledgerRecord{}, false
	}
	return *rec, true
}

func t7Usage(t *testing.T, st *store) int64 {
	t.Helper()
	usage, _ := st.usageState()
	return usage
}

func TestT7LedgerRetirementAccountingLifecycle(t *testing.T) {
	st := t7LedgerStore(t, storeLimits{})
	id := t4cIdentityN(1)
	ledgerID := t7BeginRetiring(t, st, id, 1, 5, 10)

	if got := t7Usage(t, st); got != 15 {
		t.Fatalf("usage after begin = %d, want 15", got)
	}
	rec, ok := t7LedgerRecord(t, st, ledgerID)
	if !ok || rec.Phase != ledgerPhaseRetiring || rec.ClaimKind != claimNone || rec.ClaimToken != 0 {
		t.Fatalf("record after begin = %+v", rec)
	}
	if st.generations[indexKeyFor(id)] != 1 {
		t.Fatalf("generation advanced before metadata removal")
	}

	st.mu.Lock()
	_, err := st.claimLedgerLocked(ledgerID, claimMetadataRetry)
	st.mu.Unlock()
	if !errors.Is(err, errLedgerClaimDenied) {
		t.Fatalf("metadata retry claim before uncertainty = %v", err)
	}

	st.mu.Lock()
	if !st.completeMetadataRetirementLocked(ledgerID) {
		st.mu.Unlock()
		t.Fatal("complete metadata retirement = false")
	}
	secondMeta := st.completeMetadataRetirementLocked(ledgerID)
	st.mu.Unlock()
	if secondMeta {
		t.Fatal("second metadata retirement must be a no-op")
	}
	if got := t7Usage(t, st); got != 5 {
		t.Fatalf("usage after metadata removal = %d, want 5", got)
	}
	if st.generations[indexKeyFor(id)] != 2 {
		t.Fatalf("generation = %d, want 2", st.generations[indexKeyFor(id)])
	}
	rec, _ = t7LedgerRecord(t, st, ledgerID)
	if rec.Phase != ledgerPhaseRetired || rec.ClaimKind != claimNone || rec.MetadataLength != 0 {
		t.Fatalf("record after metadata removal = %+v", rec)
	}

	st.mu.Lock()
	claim, err := st.claimLedgerLocked(ledgerID, claimBodyCleanup)
	if err != nil {
		st.mu.Unlock()
		t.Fatalf("body cleanup claim: %v", err)
	}
	if _, err := st.claimLedgerLocked(ledgerID, claimBodyCleanup); !errors.Is(err, errLedgerClaimDenied) {
		st.mu.Unlock()
		t.Fatalf("second body cleanup claim = %v", err)
	}
	if claim.Token != 1 {
		st.mu.Unlock()
		t.Fatalf("first body cleanup token = %d, want 1", claim.Token)
	}
	if !st.completeBodyCleanupClaimLocked(claim) {
		st.mu.Unlock()
		t.Fatal("complete body cleanup = false")
	}
	if st.completeBodyCleanupClaimLocked(claim) {
		st.mu.Unlock()
		t.Fatal("second body cleanup completion must be a no-op")
	}
	st.mu.Unlock()
	if got := t7Usage(t, st); got != 0 {
		t.Fatalf("usage after body cleanup = %d, want 0", got)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerID); ok {
		t.Fatal("ledger record must be removed after body cleanup")
	}
}

func TestT7LedgerBodyCleanupRetryTokenLifecycle(t *testing.T) {
	st := t7LedgerStore(t, storeLimits{})
	id := t4cIdentityN(2)
	ledgerID := t7BeginRetiring(t, st, id, 1, 7, 3)

	st.mu.Lock()
	if !st.completeMetadataRetirementLocked(ledgerID) {
		st.mu.Unlock()
		t.Fatal("complete metadata retirement failed")
	}
	claimA, err := st.claimLedgerLocked(ledgerID, claimBodyCleanup)
	if err != nil {
		st.mu.Unlock()
		t.Fatalf("claim A: %v", err)
	}
	if !st.failBodyCleanupClaimLocked(claimA) {
		st.mu.Unlock()
		t.Fatal("fail body cleanup claim A = false")
	}
	if st.failBodyCleanupClaimLocked(claimA) {
		st.mu.Unlock()
		t.Fatal("second failure for claim A must be a no-op")
	}
	rec := st.retiredLedger[ledgerID]
	if rec.Phase != ledgerPhaseCleanupPending || rec.ClaimKind != claimNone || !rec.CleanupInRetry || rec.ClaimToken != claimA.Token {
		st.mu.Unlock()
		t.Fatalf("record after cleanup failure = %+v", rec)
	}
	if !st.ledgerCleanupRetryValidLocked(ledgerID, claimA.Token) {
		st.mu.Unlock()
		t.Fatal("retry item with claim A token must be valid while waiting")
	}
	if st.ledgerCleanupRetryValidLocked(ledgerID, claimA.Token+1) {
		st.mu.Unlock()
		t.Fatal("retry item with unknown token must be invalid")
	}
	claimB, err := st.claimLedgerLocked(ledgerID, claimBodyCleanup)
	if err != nil {
		st.mu.Unlock()
		t.Fatalf("claim B: %v", err)
	}
	if claimB.Token <= claimA.Token {
		st.mu.Unlock()
		t.Fatalf("reclaim token = %d, must exceed %d", claimB.Token, claimA.Token)
	}
	rec = st.retiredLedger[ledgerID]
	if rec.Phase != ledgerPhaseCleanupPending || rec.ClaimKind != claimBodyCleanup || rec.CleanupInRetry {
		st.mu.Unlock()
		t.Fatalf("record after reclaim = %+v", rec)
	}
	if st.ledgerCleanupRetryValidLocked(ledgerID, claimA.Token) {
		st.mu.Unlock()
		t.Fatal("old retry item must not be valid after reclaim")
	}
	if _, ok := st.validLedgerClaimLocked(claimA); ok {
		st.mu.Unlock()
		t.Fatal("old claim A must not be active after reclaim")
	}
	if _, ok := st.validLedgerClaimLocked(claimB); !ok {
		st.mu.Unlock()
		t.Fatal("claim B must be active")
	}
	if !st.failBodyCleanupClaimLocked(claimB) {
		st.mu.Unlock()
		t.Fatal("fail claim B = false")
	}
	if st.retiredLedger[ledgerID].ClaimToken != claimB.Token || !st.ledgerCleanupRetryValidLocked(ledgerID, claimB.Token) {
		st.mu.Unlock()
		t.Fatal("claim B token must be retained for next retry")
	}
	claimC, err := st.claimLedgerLocked(ledgerID, claimBodyCleanup)
	if err != nil {
		st.mu.Unlock()
		t.Fatalf("claim C: %v", err)
	}
	if st.completeBodyCleanupClaimLocked(claimA) {
		st.mu.Unlock()
		t.Fatal("late completion for stale claim A must be a no-op")
	}
	if st.completeBodyCleanupClaimLocked(claimB) {
		st.mu.Unlock()
		t.Fatal("late completion for stale claim B must be a no-op")
	}
	if got := st.usage; got != 7 {
		st.mu.Unlock()
		t.Fatalf("usage after stale completions = %d, want 7", got)
	}
	if !st.completeBodyCleanupClaimLocked(claimC) {
		st.mu.Unlock()
		t.Fatal("complete claim C = false")
	}
	st.mu.Unlock()

	if got := t7Usage(t, st); got != 0 {
		t.Fatalf("usage after claim C completion = %d, want 0", got)
	}
	if st.ledgerCleanupRetryValidLocked(ledgerID, claimC.Token) {
		t.Fatal("removed ledger must not accept retry")
	}
}

func TestT7LedgerMetadataRetryClaimAndOverflow(t *testing.T) {
	st := t7LedgerStore(t, storeLimits{})
	id := t4cIdentityN(3)
	ledgerID := t7BeginRetiring(t, st, id, 1, 4, 6)

	st.mu.Lock()
	if !st.markRetiringUncertainLocked(ledgerID, ledgerFaultMetadataUnknown) {
		st.mu.Unlock()
		t.Fatal("mark retiring uncertain = false")
	}
	claim, err := st.claimLedgerLocked(ledgerID, claimMetadataRetry)
	if err != nil {
		st.mu.Unlock()
		t.Fatalf("metadata retry claim: %v", err)
	}
	if claim.Kind != claimMetadataRetry || claim.Token != 1 {
		st.mu.Unlock()
		t.Fatalf("metadata retry claim = %+v", claim)
	}
	if _, err := st.claimLedgerLocked(ledgerID, claimBodyCleanup); !errors.Is(err, errLedgerClaimDenied) {
		st.mu.Unlock()
		t.Fatalf("body cleanup claim during retiring = %v", err)
	}
	if !st.failMetadataRetryClaimLocked(claim, ledgerFaultMetadataUnreadable) {
		st.mu.Unlock()
		t.Fatal("fail metadata retry claim = false")
	}
	rec := st.retiredLedger[ledgerID]
	if rec.ClaimKind != claimNone || rec.ClaimToken != claim.Token || !rec.MetaStateUncertain || rec.Fault != ledgerFaultMetadataUnreadable {
		st.mu.Unlock()
		t.Fatalf("record after metadata retry failure = %+v", rec)
	}
	claim2, err := st.claimLedgerLocked(ledgerID, claimMetadataRetry)
	if err != nil {
		st.mu.Unlock()
		t.Fatalf("second metadata retry claim: %v", err)
	}
	if claim2.Token != claim.Token+1 {
		st.mu.Unlock()
		t.Fatalf("second metadata retry token = %d", claim2.Token)
	}
	if !st.completeMetadataRetryClaimLocked(claim2) {
		st.mu.Unlock()
		t.Fatal("complete metadata retry claim = false")
	}
	if st.completeMetadataRetryClaimLocked(claim2) {
		st.mu.Unlock()
		t.Fatal("stale metadata retry completion must be a no-op")
	}
	if got := st.usage; got != 4 {
		st.mu.Unlock()
		t.Fatalf("usage after metadata retry completion = %d, want 4", got)
	}
	if st.generations[indexKeyFor(id)] != 2 {
		st.mu.Unlock()
		t.Fatalf("generation after metadata retry completion = %d, want 2", st.generations[indexKeyFor(id)])
	}
	rec = st.retiredLedger[ledgerID]
	if rec.Phase != ledgerPhaseRetired || rec.ClaimKind != claimNone || rec.ClaimToken != 0 || rec.MetaStateUncertain || rec.Fault != ledgerFaultNone {
		st.mu.Unlock()
		t.Fatalf("record after metadata retry completion = %+v", rec)
	}

	rec.ClaimToken = math.MaxUint64
	_, err = st.claimLedgerLocked(ledgerID, claimBodyCleanup)
	if !errors.Is(err, errLedgerTokenExhausted) {
		st.mu.Unlock()
		t.Fatalf("overflow claim error = %v", err)
	}
	rec = st.retiredLedger[ledgerID]
	if rec.ClaimKind != claimNone || rec.ClaimToken != math.MaxUint64 || rec.Fault != ledgerFaultTokenOverflow {
		st.mu.Unlock()
		t.Fatalf("record after overflow = %+v", rec)
	}
	if _, err := st.claimLedgerLocked(ledgerID, claimBodyCleanup); !errors.Is(err, errLedgerTokenExhausted) {
		st.mu.Unlock()
		t.Fatalf("repeat overflow claim error = %v", err)
	}
	st.mu.Unlock()

	metaID := t4cIdentityN(4)
	metaLedger := t7BeginRetiring(t, st, metaID, 1, 2, 3)
	st.mu.Lock()
	if !st.markRetiringUncertainLocked(metaLedger, ledgerFaultMetadataUnknown) {
		st.mu.Unlock()
		t.Fatal("mark second retiring uncertain = false")
	}
	st.retiredLedger[metaLedger].ClaimToken = math.MaxUint64
	if _, err := st.claimLedgerLocked(metaLedger, claimMetadataRetry); !errors.Is(err, errLedgerTokenExhausted) {
		st.mu.Unlock()
		t.Fatalf("metadata overflow claim error = %v", err)
	}
	if st.retiredLedger[metaLedger].ClaimKind != claimNone || st.retiredLedger[metaLedger].Fault != ledgerFaultTokenOverflow {
		st.mu.Unlock()
		t.Fatalf("metadata record after overflow = %+v", st.retiredLedger[metaLedger])
	}
	st.mu.Unlock()
}

func TestT7LedgerRollbackAndBeginGuards(t *testing.T) {
	st := t7LedgerStore(t, storeLimits{})
	id := t4cIdentityN(5)
	ledgerID := t7BeginRetiring(t, st, id, 3, 8, 9)

	st.mu.Lock()
	if st.rollbackRetiringLedgerLocked(ledgerID) != true {
		st.mu.Unlock()
		t.Fatal("rollback retiring ledger = false")
	}
	if st.rollbackRetiringLedgerLocked(ledgerID) {
		st.mu.Unlock()
		t.Fatal("second rollback must be a no-op")
	}
	if st.usage != 17 {
		st.mu.Unlock()
		t.Fatalf("usage after rollback = %d, want 17", st.usage)
	}
	if st.generations[indexKeyFor(id)] != 3 {
		st.mu.Unlock()
		t.Fatalf("generation after rollback = %d, want 3", st.generations[indexKeyFor(id)])
	}
	st.mu.Unlock()

	again := t7BeginRetiring(t, st, id, 3, 8, 9)
	st.mu.Lock()
	if _, err := st.beginRetiringLedgerLocked(indexEntry{Identity: id, Generation: 3, BodyLength: 8, MetadataLength: 9}, "p"); !errors.Is(err, errLedgerDuplicate) {
		st.mu.Unlock()
		t.Fatalf("duplicate begin error = %v", err)
	}
	if !st.markRetiringUncertainLocked(again, ledgerFaultMetadataUnknown) {
		st.mu.Unlock()
		t.Fatal("mark uncertain = false")
	}
	if st.rollbackRetiringLedgerLocked(again) {
		st.mu.Unlock()
		t.Fatal("rollback of uncertain retiring must be denied")
	}
	st.mu.Unlock()

	pendingID := t4cIdentityN(6)
	st.mu.Lock()
	st.generations[indexKeyFor(pendingID)] = 2
	st.addPendingBodyLocked(indexKeyFor(pendingID), 2, pendingDeletion{BodyLength: 1})
	if _, err := st.beginRetiringLedgerLocked(indexEntry{Identity: pendingID, Generation: 2, BodyLength: 1, MetadataLength: 1}, "p"); !errors.Is(err, errLedgerPendingConflict) {
		st.mu.Unlock()
		t.Fatalf("pending conflict begin error = %v", err)
	}
	mismatchID := t4cIdentityN(7)
	st.generations[indexKeyFor(mismatchID)] = 4
	if _, err := st.beginRetiringLedgerLocked(indexEntry{Identity: mismatchID, Generation: 5, BodyLength: 1, MetadataLength: 1}, "p"); !errors.Is(err, errLedgerGenerationMismatch) {
		st.mu.Unlock()
		t.Fatalf("generation mismatch begin error = %v", err)
	}
	if _, err := st.beginRetiringLedgerLocked(indexEntry{Identity: mismatchID, Generation: 0, BodyLength: 1, MetadataLength: 1}, "p"); !errors.Is(err, errLedgerInvalidGeneration) {
		st.mu.Unlock()
		t.Fatalf("zero generation begin error = %v", err)
	}
	st.mu.Unlock()
}

func TestT7AcquireWriteIfGenerationRequiresMatchingIndexedGeneration(t *testing.T) {
	st := t7LedgerStore(t, storeLimits{})
	id := t4cIdentityN(10)

	if _, err := st.acquireWriteIfGeneration(context.Background(), id, 1); !errors.Is(err, errGenerationStale) {
		t.Fatalf("missing object error = %v, want errGenerationStale", err)
	}

	pub, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if pub.Generation != 1 {
		t.Fatalf("published generation = %d, want 1", pub.Generation)
	}

	lease, err := st.acquireWriteIfGeneration(context.Background(), id, 1)
	if err != nil {
		t.Fatalf("acquire expected generation: %v", err)
	}
	if lease.fence != 1 || lease.key != indexKeyFor(id) {
		t.Fatalf("lease = %+v", lease)
	}
	st.mu.RLock()
	busy := st.writers[indexKeyFor(id)] == lease
	st.mu.RUnlock()
	if !busy {
		t.Fatal("lease must occupy writer slot")
	}
	if _, err := st.acquireWriteIfGeneration(context.Background(), id, 1); !errors.Is(err, errWriteLeaseBusy) {
		t.Fatalf("second expected acquire = %v, want errWriteLeaseBusy", err)
	}
	if _, err := st.acquireWrite(context.Background(), id); !errors.Is(err, errWriteLeaseBusy) {
		t.Fatalf("ordinary acquire while expected lease held = %v", err)
	}
	lease.release()

	if _, err := st.acquireWriteIfGeneration(context.Background(), id, 2); !errors.Is(err, errGenerationStale) {
		t.Fatalf("wrong expected generation error = %v, want errGenerationStale", err)
	}
	if _, err := st.acquireWriteIfGeneration(context.Background(), id, 0); !errors.Is(err, errGenerationStale) {
		t.Fatalf("zero expected generation error = %v, want errGenerationStale", err)
	}
	st.mu.RLock()
	leftover := len(st.writers)
	st.mu.RUnlock()
	if leftover != 0 {
		t.Fatalf("failed acquires must not leave leases: %d", leftover)
	}
}

func TestT7AcquireWriteIfGenerationRejectsRetiringBarrierAndAllowsRetiredCleanup(t *testing.T) {
	st := t7LedgerStore(t, storeLimits{})
	id := t4cIdentityN(11)
	if _, err := t4eTryCommit(t, st, id, "old"); err != nil {
		t.Fatalf("commit: %v", err)
	}
	entry, ok := st.entry(id)
	if !ok {
		t.Fatal("entry missing after commit")
	}

	st.mu.Lock()
	ledgerID, err := st.beginRetiringLedgerLocked(entry, "body-path")
	if err != nil {
		st.mu.Unlock()
		t.Fatalf("begin retiring: %v", err)
	}
	st.index.remove(id)
	st.mu.Unlock()

	if _, err := st.acquireWrite(context.Background(), id); !errors.Is(err, errWriteLeaseBusy) {
		t.Fatalf("ordinary acquire during retiring = %v, want errWriteLeaseBusy", err)
	}
	if _, err := st.acquireWriteIfGeneration(context.Background(), id, entry.Generation); !errors.Is(err, errWriteLeaseBusy) {
		t.Fatalf("expected acquire during retiring = %v, want errWriteLeaseBusy", err)
	}
	st.mu.RLock()
	writers := len(st.writers)
	st.mu.RUnlock()
	if writers != 0 {
		t.Fatalf("retiring rejection left writers: %d", writers)
	}

	st.mu.Lock()
	if !st.completeMetadataRetirementLocked(ledgerID) {
		st.mu.Unlock()
		t.Fatal("complete metadata retirement failed")
	}
	st.mu.Unlock()

	newLease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("ordinary acquire with retired cleanup pending: %v", err)
	}
	if newLease.fence != entry.Generation+1 {
		t.Fatalf("new writer fence = %d, want %d", newLease.fence, entry.Generation+1)
	}
	newLease.release()
	if _, err := st.acquireWriteIfGeneration(context.Background(), id, entry.Generation+1); !errors.Is(err, errGenerationStale) {
		t.Fatalf("expected acquire without indexed object = %v, want errGenerationStale", err)
	}
}

func TestT7AcquireWriteIfGenerationConcurrentSingleWinner(t *testing.T) {
	st := t7LedgerStore(t, storeLimits{})
	id := t4cIdentityN(12)
	if _, err := t4eTryCommit(t, st, id, "old"); err != nil {
		t.Fatalf("commit: %v", err)
	}

	const workers = 16
	var wg sync.WaitGroup
	leases := make(chan *writeLease, workers)
	errs := make(chan error, workers)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			lease, err := st.acquireWriteIfGeneration(context.Background(), id, 1)
			if err != nil {
				errs <- err
				return
			}
			leases <- lease
		}()
	}
	close(start)
	wg.Wait()
	close(leases)
	close(errs)

	winners := 0
	for lease := range leases {
		winners++
		lease.release()
	}
	for err := range errs {
		if !errors.Is(err, errWriteLeaseBusy) {
			t.Fatalf("concurrent acquire error = %v, want errWriteLeaseBusy", err)
		}
	}
	if winners != 1 {
		t.Fatalf("winner count = %d, want 1", winners)
	}
	st.mu.RLock()
	left := len(st.writers)
	st.mu.RUnlock()
	if left != 0 {
		t.Fatalf("released leases left writers: %d", left)
	}
}

func TestT7AcquireWriteIfGenerationCommitPublishesExpectedPlusOne(t *testing.T) {
	st := t7LedgerStore(t, storeLimits{})
	id := t4cIdentityN(13)
	if _, err := t4eTryCommit(t, st, id, "old"); err != nil {
		t.Fatalf("seed commit: %v", err)
	}

	lease, err := st.acquireWriteIfGeneration(context.Background(), id, 1)
	if err != nil {
		t.Fatalf("acquire expected: %v", err)
	}
	pub, err := st.commitObject(
		context.Background(),
		lease,
		t4dMetadata(t, id, "new"),
		strings.NewReader("new"),
		1024,
		durabilityNone,
	)
	if err != nil {
		lease.release()
		t.Fatalf("commit with expected lease: %v", err)
	}
	lease.release()
	if pub.Generation != 2 {
		t.Fatalf("published generation = %d, want 2", pub.Generation)
	}
	if _, ok := st.entry(id); !ok {
		t.Fatal("updated index entry missing")
	}
	if _, err := st.acquireWriteIfGeneration(context.Background(), id, 1); !errors.Is(err, errGenerationStale) {
		t.Fatalf("stale expected after commit = %v, want errGenerationStale", err)
	}
	next, err := st.acquireWriteIfGeneration(context.Background(), id, 2)
	if err != nil {
		t.Fatalf("acquire new generation: %v", err)
	}
	next.release()
}

func TestT7AcquireWriteIfGenerationContextAndStoreState(t *testing.T) {
	st := t7LedgerStore(t, storeLimits{})
	id := t4cIdentityN(14)
	if _, err := t4eTryCommit(t, st, id, "old"); err != nil {
		t.Fatalf("seed commit: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := st.acquireWriteIfGeneration(ctx, id, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context error = %v", err)
	}
	st.mu.RLock()
	leaked := len(st.writers)
	st.mu.RUnlock()
	if leaked != 0 {
		t.Fatalf("canceled acquire left writers: %d", leaked)
	}

	notReady := newStore(newObjectLayout(t.TempDir()), newStoreFS(), nil)
	if _, err := notReady.acquireWriteIfGeneration(context.Background(), id, 1); !errors.Is(err, errStoreNotReady) {
		t.Fatalf("not-ready error = %v, want errStoreNotReady", err)
	}

	if err := st.shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if _, err := st.acquireWriteIfGeneration(context.Background(), id, 1); !errors.Is(err, errStoreClosed) {
		t.Fatalf("closed error = %v, want errStoreClosed", err)
	}
}

func TestT7RetireObjectMetadataNotExistTreatedAsRetired(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(21)
	pub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := os.Remove(pub.MetadataPath); err != nil {
		t.Fatalf("remove metadata before retire: %v", err)
	}

	outcome, err := st.retireObjectIfGeneration(context.Background(), id, pub.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire outcome=%v err=%v, want retired/nil", outcome, err)
	}
	if _, err := os.Stat(pub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("body must be cleaned when no readers remain: %v", err)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerIDFor(id, pub.Generation)); ok {
		t.Fatal("ledger must be removed after body cleanup")
	}
	if got := t7Usage(t, st); got != 0 {
		t.Fatalf("usage = %d, want 0", got)
	}
	if st.generations[indexKeyFor(id)] != pub.Generation+1 {
		t.Fatalf("generation = %d, want %d", st.generations[indexKeyFor(id)], pub.Generation+1)
	}
}

func TestT7RetireObjectMetadataErrorRollsBack(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	var metaPath string
	failRemove := false
	fs.remove = func(path string) error {
		if failRemove && path == metaPath {
			return errT4DInjected
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(22)
	pub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	metaPath = pub.MetadataPath
	beforeUsage := t7Usage(t, st)

	failRemove = true
	outcome, err := st.retireObjectIfGeneration(context.Background(), id, pub.Generation)
	if outcome != retireOutcomeRolledBack || !errors.Is(err, errT4DInjected) {
		t.Fatalf("retire outcome=%v err=%v, want rolledBack/injected", outcome, err)
	}
	if _, err := os.Stat(pub.MetadataPath); err != nil {
		t.Fatalf("metadata must remain after rollback: %v", err)
	}
	if _, err := os.Stat(pub.BodyPath); err != nil {
		t.Fatalf("body must remain after rollback: %v", err)
	}
	entry, ok := st.entry(id)
	if !ok || entry.Generation != pub.Generation {
		t.Fatalf("restored entry = %+v ok=%v", entry, ok)
	}
	if len(st.retiredLedger) != 0 {
		t.Fatalf("ledger must be rolled back: %d entries", len(st.retiredLedger))
	}
	if st.generations[indexKeyFor(id)] != pub.Generation {
		t.Fatalf("generation changed on rollback: %d", st.generations[indexKeyFor(id)])
	}
	if got := t7Usage(t, st); got != beforeUsage {
		t.Fatalf("usage changed on rollback: %d want %d", got, beforeUsage)
	}
	st.mu.RLock()
	writers := len(st.writers)
	st.mu.RUnlock()
	if writers != 0 {
		t.Fatalf("retire rollback left writers: %d", writers)
	}
	reader, _, err := st.openObjectEntry(context.Background(), id)
	if err != nil {
		t.Fatalf("open after rollback: %v", err)
	}
	_ = reader.Close()

	failRemove = false
	outcome, err = st.retireObjectIfGeneration(context.Background(), id, pub.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire after rollback outcome=%v err=%v", outcome, err)
	}
}

func TestT7RetireObjectMetadataErrorButFileGoneTreatedAsRetired(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	var metaPath string
	failRemove := false
	fs.remove = func(path string) error {
		if failRemove && path == metaPath {
			_ = origRemove(path)
			return errT4DInjected
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(23)
	pub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	metaPath = pub.MetadataPath
	failRemove = true

	outcome, err := st.retireObjectIfGeneration(context.Background(), id, pub.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire outcome=%v err=%v, want retired/nil", outcome, err)
	}
	if _, err := os.Stat(pub.MetadataPath); !os.IsNotExist(err) {
		t.Fatalf("metadata must be gone: %v", err)
	}
	if _, err := os.Stat(pub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("body must be cleaned when no readers remain: %v", err)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("index entry must be gone")
	}
	if _, ok := t7LedgerRecord(t, st, ledgerIDFor(id, pub.Generation)); ok {
		t.Fatal("ledger must be removed after body cleanup")
	}
	if got := t7Usage(t, st); got != 0 {
		t.Fatalf("usage = %d, want 0", got)
	}
	if st.generations[indexKeyFor(id)] != pub.Generation+1 {
		t.Fatalf("generation = %d, want %d", st.generations[indexKeyFor(id)], pub.Generation+1)
	}
}

func TestT7RetireObjectMetadataUncertainFailsClosedAndMaintainHeals(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	origOpen := fs.open
	var metaPath string
	blockMeta := false
	failRemove := false
	fs.remove = func(path string) error {
		if failRemove && path == metaPath {
			return errT4DInjected
		}
		return origRemove(path)
	}
	fs.open = func(path string) (storeReadFile, error) {
		if blockMeta && path == metaPath {
			return nil, errT4DInjected
		}
		return origOpen(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(24)
	pub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	metaPath = pub.MetadataPath
	beforeUsage := t7Usage(t, st)
	blockMeta = true
	failRemove = true

	outcome, err := st.retireObjectIfGeneration(context.Background(), id, pub.Generation)
	if outcome != retireOutcomeUncertain || !errors.Is(err, errRetireStateUncertain) {
		t.Fatalf("retire outcome=%v err=%v, want uncertain/errRetireStateUncertain", outcome, err)
	}
	if _, err := os.Stat(pub.MetadataPath); err != nil {
		t.Fatalf("metadata must remain on uncertainty: %v", err)
	}
	if _, err := os.Stat(pub.BodyPath); err != nil {
		t.Fatalf("body must remain on uncertainty: %v", err)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("index entry must not be restored on uncertainty")
	}
	ledgerID := ledgerIDFor(id, pub.Generation)
	rec, ok := t7LedgerRecord(t, st, ledgerID)
	if !ok || rec.Phase != ledgerPhaseRetiring || !rec.MetaStateUncertain || rec.Fault != ledgerFaultMetadataUnreadable {
		t.Fatalf("ledger record = %+v ok=%v", rec, ok)
	}
	if st.generations[indexKeyFor(id)] != pub.Generation {
		t.Fatalf("generation advanced on uncertainty: %d", st.generations[indexKeyFor(id)])
	}
	if got := t7Usage(t, st); got != beforeUsage {
		t.Fatalf("usage changed on uncertainty: %d want %d", got, beforeUsage)
	}
	st.mu.RLock()
	writers := len(st.writers)
	st.mu.RUnlock()
	if writers != 0 {
		t.Fatalf("uncertain retire must release lease: %d", writers)
	}
	if st.ready() {
		t.Fatal("store must not report ready with an uncertain retiring ledger")
	}
	if st.recoveryError() == nil {
		t.Fatal("store fault must be observable via recoveryError")
	}
	if _, err := st.acquireWrite(context.Background(), id); !errors.Is(err, errWriteLeaseBusy) {
		t.Fatalf("writer during uncertain retiring = %v, want errWriteLeaseBusy", err)
	}
	if _, err := st.acquireWriteIfGeneration(context.Background(), id, pub.Generation); !errors.Is(err, errWriteLeaseBusy) {
		t.Fatalf("expected writer during uncertain retiring = %v, want errWriteLeaseBusy", err)
	}
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate during retiring: %v", err)
	}
	if st.generations[indexKeyFor(id)] != pub.Generation {
		t.Fatalf("invalidate advanced retiring generation: %d", st.generations[indexKeyFor(id)])
	}
	if err := st.recover(context.Background()); !errors.Is(err, errStoreBusy) {
		t.Fatalf("recover with ledger = %v, want errStoreBusy", err)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerID); !ok {
		t.Fatal("recover attempt must not drop retiring ledger")
	}

	blockMeta = false
	failRemove = false
	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain: %v", err)
	}
	if _, err := os.Stat(pub.MetadataPath); !os.IsNotExist(err) {
		t.Fatalf("maintain must remove verified metadata: %v", err)
	}
	if _, err := os.Stat(pub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("maintain must clean retired body with no readers: %v", err)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerID); ok {
		t.Fatal("ledger must be removed after maintain cleanup")
	}
	if st.generations[indexKeyFor(id)] != pub.Generation+1 {
		t.Fatalf("generation after maintain = %d, want %d", st.generations[indexKeyFor(id)], pub.Generation+1)
	}
	if got := t7Usage(t, st); got != 0 {
		t.Fatalf("usage after maintain = %d, want 0", got)
	}
	if !st.ready() {
		t.Fatal("store must be ready after fault resolved")
	}
	if st.recoveryError() != nil {
		t.Fatalf("recoveryError after heal = %v", st.recoveryError())
	}
}

func TestT7RetireObjectMetadataMismatchOrInvalidNeverDeletes(t *testing.T) {
	cases := []struct {
		name  string
		write func(t *testing.T, path string, id objectIdentity, generation uint64)
		fault ledgerFault
	}{
		{
			name: "identity mismatch",
			write: func(t *testing.T, path string, _ objectIdentity, generation uint64) {
				meta := t4dMetadata(t, t4cIdentityN(99), "hello")
				meta.Generation = generation
				data, err := json.Marshal(meta)
				if err != nil {
					t.Fatalf("marshal metadata: %v", err)
				}
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatalf("write metadata: %v", err)
				}
			},
			fault: ledgerFaultMetadataMismatch,
		},
		{
			name: "generation mismatch",
			write: func(t *testing.T, path string, id objectIdentity, generation uint64) {
				meta := t4dMetadata(t, id, "hello")
				meta.Generation = generation + 1
				data, err := json.Marshal(meta)
				if err != nil {
					t.Fatalf("marshal metadata: %v", err)
				}
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatalf("write metadata: %v", err)
				}
			},
			fault: ledgerFaultMetadataMismatch,
		},
		{
			name: "invalid metadata",
			write: func(t *testing.T, path string, _ objectIdentity, _ uint64) {
				if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
					t.Fatalf("write metadata: %v", err)
				}
			},
			fault: ledgerFaultMetadataInvalid,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layout := newObjectLayout(t.TempDir())
			fs := newStoreFS()
			origRemove := fs.remove
			var metaPath string
			failRemove := false
			removeAttempts := 0
			fs.remove = func(path string) error {
				if path == metaPath {
					removeAttempts++
					if failRemove {
						return errT4DInjected
					}
				}
				return origRemove(path)
			}
			st := t4eStore(t, layout, fs, storeLimits{})
			id := t4cIdentityN(25)
			pub, err := t4eTryCommit(t, st, id, "hello")
			if err != nil {
				t.Fatalf("commit: %v", err)
			}
			metaPath = pub.MetadataPath
			tc.write(t, metaPath, id, pub.Generation)
			beforeUsage := t7Usage(t, st)
			failRemove = true

			outcome, err := st.retireObjectIfGeneration(context.Background(), id, pub.Generation)
			if outcome != retireOutcomeUncertain || !errors.Is(err, errRetireStateUncertain) {
				t.Fatalf("retire outcome=%v err=%v, want uncertain", outcome, err)
			}
			if _, err := os.Stat(metaPath); err != nil {
				t.Fatalf("mismatched metadata must remain: %v", err)
			}
			ledgerID := ledgerIDFor(id, pub.Generation)
			rec, ok := t7LedgerRecord(t, st, ledgerID)
			if !ok || rec.Phase != ledgerPhaseRetiring || !rec.MetaStateUncertain || rec.Fault != tc.fault {
				t.Fatalf("ledger record = %+v ok=%v, want fault %s", rec, ok, tc.fault)
			}
			if st.generations[indexKeyFor(id)] != pub.Generation {
				t.Fatalf("generation advanced: %d", st.generations[indexKeyFor(id)])
			}
			if got := t7Usage(t, st); got != beforeUsage {
				t.Fatalf("usage changed: %d want %d", got, beforeUsage)
			}
			if st.ready() {
				t.Fatal("store must not be ready on uncertain retiring")
			}

			failRemove = false
			removeAttempts = 0
			if err := st.maintain(context.Background()); err != nil {
				t.Fatalf("maintain: %v", err)
			}
			if removeAttempts != 0 {
				t.Fatalf("maintain attempted to delete unowned metadata %d times", removeAttempts)
			}
			if _, err := os.Stat(metaPath); err != nil {
				t.Fatalf("unowned metadata must not be deleted: %v", err)
			}
			rec, ok = t7LedgerRecord(t, st, ledgerID)
			if !ok || rec.Phase != ledgerPhaseRetiring || rec.Fault != tc.fault {
				t.Fatalf("ledger after maintain = %+v ok=%v", rec, ok)
			}
			if st.ready() {
				t.Fatal("store must remain not ready after refused metadata delete")
			}
		})
	}
}

func TestT7RetireObjectRestartRecoveryCleansOrphanBody(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	var bodyPath string
	failBody := true
	fs.remove = func(path string) error {
		if failBody && path == bodyPath {
			return errT4DInjected
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(26)
	pub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	bodyPath = pub.BodyPath
	outcome, err := st.retireObjectIfGeneration(context.Background(), id, pub.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire outcome=%v err=%v", outcome, err)
	}
	if _, err := os.Stat(pub.BodyPath); err != nil {
		t.Fatalf("body must remain after injected cleanup failure: %v", err)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerIDFor(id, pub.Generation)); !ok {
		t.Fatal("failed body cleanup must keep the ledger record")
	}

	restarted := t4eStore(t, layout, newStoreFS(), storeLimits{})
	if _, err := os.Stat(pub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("recovery must remove orphan retired body: %v", err)
	}
	if restarted.objectCount() != 0 {
		t.Fatalf("restarted object count = %d, want 0", restarted.objectCount())
	}
	if got := t7Usage(t, restarted); got != 0 {
		t.Fatalf("restarted usage = %d, want 0", got)
	}

	layout2 := newObjectLayout(t.TempDir())
	fs2base := newStoreFS()
	origRemove2 := fs2base.remove
	var bodyPath2 string
	failBody2 := true
	fs2base.remove = func(path string) error {
		if failBody2 && path == bodyPath2 {
			return errT4DInjected
		}
		return origRemove2(path)
	}
	st2 := t4eStore(t, layout2, fs2base, storeLimits{})
	id2 := t4cIdentityN(27)
	pub2, err := t4eTryCommit(t, st2, id2, "hello")
	if err != nil {
		t.Fatalf("commit2: %v", err)
	}
	bodyPath2 = pub2.BodyPath
	outcome, err = st2.retireObjectIfGeneration(context.Background(), id2, pub2.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire2 outcome=%v err=%v", outcome, err)
	}
	fs2 := newStoreFS()
	origRemoveAll := fs2.removeAll
	fs2.removeAll = func(path string) error {
		if path == pub2.BodyPath {
			return errT4DInjected
		}
		return origRemoveAll(path)
	}
	bad := newStore(layout2, fs2, nil)
	if err := bad.recover(context.Background()); !errors.Is(err, errT4DInjected) {
		t.Fatalf("recover cleanup failure = %v, want injected", err)
	}
	if bad.ready() {
		t.Fatal("store must not be ready after recovery cleanup failure")
	}
	if bad.recoveryError() == nil {
		t.Fatal("recovery cleanup failure must be observable")
	}
	if _, err := os.Stat(pub2.BodyPath); err != nil {
		t.Fatalf("orphan body must remain after failed recovery cleanup: %v", err)
	}
}

func TestT7LedgerSameKeyDifferentGenerationsCoexist(t *testing.T) {
	st := t7LedgerStore(t, storeLimits{})
	id := t4cIdentityN(8)

	oldLedger := t7BeginRetiring(t, st, id, 1, 4, 2)
	st.mu.Lock()
	if !st.completeMetadataRetirementLocked(oldLedger) {
		st.mu.Unlock()
		t.Fatal("complete old metadata retirement = false")
	}
	st.mu.Unlock()
	if st.generations[indexKeyFor(id)] != 2 {
		t.Fatalf("generation after old retirement = %d, want 2", st.generations[indexKeyFor(id)])
	}

	st.mu.Lock()
	st.addUsageLocked(6 + 3)
	st.mu.Unlock()
	newEntry := indexEntry{Identity: id, Generation: 2, BodyLength: 6, MetadataLength: 3}
	st.mu.Lock()
	newLedger, err := st.beginRetiringLedgerLocked(newEntry, "new-body")
	if err != nil {
		st.mu.Unlock()
		t.Fatalf("begin new retiring: %v", err)
	}
	if newLedger == oldLedger {
		st.mu.Unlock()
		t.Fatal("ledger identity must include generation")
	}
	if len(st.retiredLedger) != 2 {
		st.mu.Unlock()
		t.Fatalf("ledger count = %d, want 2", len(st.retiredLedger))
	}
	oldRec, oldOK := st.retiredLedger[oldLedger]
	newRec, newOK := st.retiredLedger[newLedger]
	if !oldOK || !newOK || oldRec.Phase != ledgerPhaseRetired || newRec.Phase != ledgerPhaseRetiring {
		st.mu.Unlock()
		t.Fatalf("coexisting records: old=%+v new=%+v", oldRec, newRec)
	}
	oldClaim, err := st.claimLedgerLocked(oldLedger, claimBodyCleanup)
	if err != nil {
		st.mu.Unlock()
		t.Fatalf("old claim: %v", err)
	}
	if _, err := st.claimLedgerLocked(newLedger, claimBodyCleanup); !errors.Is(err, errLedgerClaimDenied) {
		st.mu.Unlock()
		t.Fatalf("new body claim during retiring = %v", err)
	}
	if !st.completeMetadataRetirementLocked(newLedger) {
		st.mu.Unlock()
		t.Fatal("complete new metadata retirement = false")
	}
	newClaim, err := st.claimLedgerLocked(newLedger, claimBodyCleanup)
	if err != nil {
		st.mu.Unlock()
		t.Fatalf("new claim: %v", err)
	}
	if oldClaim.Token != 1 || newClaim.Token != 1 {
		st.mu.Unlock()
		t.Fatalf("per-generation tokens: old=%d new=%d", oldClaim.Token, newClaim.Token)
	}
	if !st.failBodyCleanupClaimLocked(oldClaim) {
		st.mu.Unlock()
		t.Fatal("fail old claim = false")
	}
	if st.retiredLedger[newLedger].Phase != ledgerPhaseRetired {
		st.mu.Unlock()
		t.Fatal("old cleanup failure must not change new generation")
	}
	if !st.completeBodyCleanupClaimLocked(newClaim) {
		st.mu.Unlock()
		t.Fatal("complete new cleanup = false")
	}
	if got := st.usage; got != 4 {
		st.mu.Unlock()
		t.Fatalf("usage after new cleanup = %d, want 4", got)
	}
	if _, ok := st.retiredLedger[oldLedger]; !ok {
		st.mu.Unlock()
		t.Fatal("old ledger must remain after new cleanup")
	}
	oldReclaim, err := st.claimLedgerLocked(oldLedger, claimBodyCleanup)
	if err != nil {
		st.mu.Unlock()
		t.Fatalf("old reclaim: %v", err)
	}
	if st.completeBodyCleanupClaimLocked(oldClaim) {
		st.mu.Unlock()
		t.Fatal("late old token completion must be a no-op")
	}
	if !st.completeBodyCleanupClaimLocked(oldReclaim) {
		st.mu.Unlock()
		t.Fatal("complete old reclaim = false")
	}
	if len(st.retiredLedger) != 0 || st.usage != 0 {
		st.mu.Unlock()
		t.Fatalf("after all cleanup: ledger=%d usage=%d", len(st.retiredLedger), st.usage)
	}
	st.mu.Unlock()
}
