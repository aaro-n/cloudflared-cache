package cache

import (
	"context"
	"errors"
	"os"
	"testing"
)

func TestT7RetiredCleanupFailureRetriedByProductionLifecycle(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	var oldBodyPath string
	failRemove := false
	fs.remove = func(path string) error {
		if failRemove && path == oldBodyPath {
			return errT4DInjected
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(47)
	oldPub, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("commit old: %v", err)
	}
	oldBodyPath = oldPub.BodyPath
	failRemove = true
	outcome, err := st.retireObjectIfGeneration(context.Background(), id, oldPub.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire outcome=%v err=%v", outcome, err)
	}
	ledgerID := ledgerIDFor(id, oldPub.Generation)
	rec, ok := t7LedgerRecord(t, st, ledgerID)
	if !ok || rec.Phase != ledgerPhaseCleanupPending || !rec.CleanupInRetry {
		t.Fatalf("ledger after failed cleanup = %+v ok=%v", rec, ok)
	}
	if _, err := os.Stat(oldPub.BodyPath); err != nil {
		t.Fatalf("body must remain after failed cleanup: %v", err)
	}
	if got := t7Usage(t, st); got != oldPub.BodyLength {
		t.Fatalf("usage after failed cleanup = %d, want %d", got, oldPub.BodyLength)
	}

	// The next production retirement retries queued cleanup without maintain.
	failRemove = false
	id2 := t4cIdentityN(48)
	newPub, err := t4eTryCommit(t, st, id2, "new")
	if err != nil {
		t.Fatalf("commit new: %v", err)
	}
	outcome, err = st.retireObjectIfGeneration(context.Background(), id2, newPub.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire new outcome=%v err=%v", outcome, err)
	}
	if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("production lifecycle must retry old body cleanup: %v", err)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerID); ok {
		t.Fatal("old ledger must be removed after retry success")
	}
	if _, ok := t7RetryItem(t, st, oldPub.BodyPath); ok {
		t.Fatal("retry item must be removed after retry success")
	}
	if _, err := os.Stat(newPub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("new retired body must be cleaned: %v", err)
	}
	if got := t7Usage(t, st); got != 0 {
		t.Fatalf("usage after retries = %d, want 0", got)
	}
}

func TestT7MetadataRetryFromProductionLifecycle(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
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
	id := t4cIdentityN(49)
	pub, err := t4eTryCommit(t, st, id, "one")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	metaPath = pub.MetadataPath
	failMeta = true
	outcome, err := st.retireObjectIfGeneration(context.Background(), id, pub.Generation)
	if outcome != retireOutcomeUncertain || !errors.Is(err, errRetireStateUncertain) {
		t.Fatalf("retire outcome=%v err=%v, want uncertain", outcome, err)
	}
	ledgerID := ledgerIDFor(id, pub.Generation)
	if _, ok := t7LedgerRecord(t, st, ledgerID); !ok {
		t.Fatal("uncertain retirement must keep ledger")
	}
	if st.ready() {
		t.Fatal("store must not be ready while uncertain")
	}

	// Restore the filesystem and trigger the production retry path with an
	// unrelated retirement. No explicit maintain call is involved.
	failMeta = false
	id2 := t4cIdentityN(50)
	pub2, err := t4eTryCommit(t, st, id2, "two")
	if err != nil {
		t.Fatalf("commit second: %v", err)
	}
	outcome, err = st.retireObjectIfGeneration(context.Background(), id2, pub2.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire second outcome=%v err=%v", outcome, err)
	}
	for _, path := range []string{pub.MetadataPath, pub.BodyPath, pub2.MetadataPath, pub2.BodyPath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("retried retirement must remove %s: %v", path, err)
		}
	}
	if _, ok := t7LedgerRecord(t, st, ledgerID); ok {
		t.Fatal("healed ledger must be removed")
	}
	if !st.ready() {
		t.Fatal("store must be ready after production retry heals metadata")
	}
	if got := t7Usage(t, st); got != 0 {
		t.Fatalf("usage after heal = %d, want 0", got)
	}
}

func TestT7RetireObjectCleansBodyWhenNoReaders(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(20)
	pub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}

	outcome, err := st.retireObjectIfGeneration(context.Background(), id, pub.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire outcome=%v err=%v, want retired/nil", outcome, err)
	}
	if _, err := os.Stat(pub.MetadataPath); !os.IsNotExist(err) {
		t.Fatalf("metadata must be removed: %v", err)
	}
	if _, err := os.Stat(pub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("retired body must be cleaned synchronously without readers: %v", err)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("index entry must be removed synchronously")
	}
	if rec, ok := t7LedgerRecord(t, st, ledgerIDFor(id, pub.Generation)); ok {
		t.Fatalf("ledger must be removed after body cleanup: %+v", rec)
	}
	if st.generations[indexKeyFor(id)] != pub.Generation+1 {
		t.Fatalf("generation = %d, want %d", st.generations[indexKeyFor(id)], pub.Generation+1)
	}
	if got := t7Usage(t, st); got != 0 {
		t.Fatalf("usage = %d, want 0 after body cleanup", got)
	}
	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("new generation writer after retirement: %v", err)
	}
	if lease.fence != pub.Generation+1 {
		t.Fatalf("new writer fence = %d, want %d", lease.fence, pub.Generation+1)
	}
	lease.release()
	if _, _, err := st.openObjectEntry(context.Background(), id); !errors.Is(err, errObjectNotFound) {
		t.Fatalf("open retired object error = %v, want errObjectNotFound", err)
	}
}
