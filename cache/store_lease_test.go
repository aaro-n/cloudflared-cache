package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

var errT4DInjected = errors.New("t4d injected failure")

func t4dRecovered(t *testing.T, layout objectLayout) *store {
	t.Helper()
	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	return st
}

func t4dMetadata(t *testing.T, id objectIdentity, body string) storedMetadata {
	t.Helper()
	meta := t4aValidMetadata(t)
	meta.Identity = id
	meta.Generation = 0
	meta.BodyLength = int64(len(body))
	sum := sha256.Sum256([]byte(body))
	meta.BodySHA256 = hex.EncodeToString(sum[:])
	meta.LastAccess = t4cNow
	return meta
}

func t4dCommit(t *testing.T, st *store, id objectIdentity, body string) publishedObject {
	t.Helper()
	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire write: %v", err)
	}
	defer lease.release()
	published, err := st.commitObject(
		context.Background(),
		lease,
		t4dMetadata(t, id, body),
		strings.NewReader(body),
		1024,
		durabilityNone,
	)
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	return published
}

func t4dRequireMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("%s must not exist (err=%v)", path, err)
	}
}

func TestT4DWriteLeaseSingleCommitter(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)

	first, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if _, err := st.acquireWrite(context.Background(), id); !errors.Is(err, errWriteLeaseBusy) {
		t.Fatalf("second acquire error = %v", err)
	}
	first.release()
	first.release()

	third, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	third.release()
}

func TestT4DWriteLeaseRequiresReady(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4cNewStore(layout, newStoreFS())
	id := t4cIdentityN(1)

	if _, err := st.acquireWrite(context.Background(), id); !errors.Is(err, errStoreNotReady) {
		t.Fatalf("acquire error = %v", err)
	}
	if _, err := st.openObject(context.Background(), id); !errors.Is(err, errStoreNotReady) {
		t.Fatalf("open error = %v", err)
	}
	if err := st.invalidate(context.Background(), id); !errors.Is(err, errStoreNotReady) {
		t.Fatalf("invalidate error = %v", err)
	}
}

func TestT4DAcquireWriteContextCanceled(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := st.acquireWrite(ctx, t4cIdentityN(1)); !errors.Is(err, context.Canceled) {
		t.Fatalf("acquire error = %v", err)
	}
}

func TestT4DCommitRegistersAndAdvancesGeneration(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)

	first := t4dCommit(t, st, id, "one")
	entry, ok := st.entry(id)
	if !ok || entry.Generation != 1 || entry.BodyLength != 3 {
		t.Fatalf("first entry = %+v ok=%v", entry, ok)
	}

	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != "one" {
		t.Fatalf("body = %q", got)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	second := t4dCommit(t, st, id, "two")
	entry, ok = st.entry(id)
	if !ok || entry.Generation != 2 || entry.BodyLength != 3 {
		t.Fatalf("second entry = %+v ok=%v", entry, ok)
	}
	if second.Generation != 2 {
		t.Fatalf("published generation = %d", second.Generation)
	}
	oldPaths, err := layout.paths(id, first.Generation)
	if err != nil {
		t.Fatalf("old paths: %v", err)
	}
	t4dRequireMissing(t, oldPaths.Body)
	if _, err := os.Stat(second.BodyPath); err != nil {
		t.Fatalf("new body missing: %v", err)
	}
}

func TestT4DCommitKeepsOldBodyForReaders(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)

	first := t4dCommit(t, st, id, "old")
	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	second := t4dCommit(t, st, id, "new")

	oldPaths, err := layout.paths(id, first.Generation)
	if err != nil {
		t.Fatalf("old paths: %v", err)
	}
	if _, err := os.Stat(oldPaths.Body); err != nil {
		t.Fatalf("old body must survive an active reader: %v", err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != "old" {
		t.Fatalf("body = %q", got)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	t4dRequireMissing(t, oldPaths.Body)
	if _, err := os.Stat(second.BodyPath); err != nil {
		t.Fatalf("new body missing: %v", err)
	}
}

func TestT4DStaleCommitAfterInvalidate(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)

	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer lease.release()
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	if _, err := st.commitObject(context.Background(), lease, t4dMetadata(t, id, "stale"), strings.NewReader("stale"), 1024, durabilityNone); !errors.Is(err, errGenerationStale) {
		t.Fatalf("commit error = %v", err)
	}
	paths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4dRequireMissing(t, paths.Metadata)
	t4dRequireMissing(t, paths.Body)
	if got := st.objectCount(); got != 0 {
		t.Fatalf("index count = %d", got)
	}
}

func TestT4DInvalidateDuringCommitRollsBack(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	ctx := context.Background()

	fs := newStoreFS()
	origRename := fs.rename
	interleave := false
	invalidated := false
	var st *store
	fs.rename = func(oldPath, newPath string) error {
		if interleave && !invalidated && strings.HasSuffix(newPath, ".json") {
			invalidated = true
			if err := st.invalidate(ctx, id); err != nil {
				t.Errorf("interleaved invalidate: %v", err)
			}
		}
		return origRename(oldPath, newPath)
	}

	st = t4cNewStore(layout, fs)
	if err := st.recover(ctx); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4dCommit(t, st, id, "first")

	interleave = true
	lease, err := st.acquireWrite(ctx, id)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer lease.release()
	if _, err := st.commitObject(ctx, lease, t4dMetadata(t, id, "second"), strings.NewReader("second"), 1024, durabilityNone); !errors.Is(err, errGenerationStale) {
		t.Fatalf("commit error = %v", err)
	}
	for generation := uint64(1); generation <= 2; generation++ {
		paths, err := layout.paths(id, generation)
		if err != nil {
			t.Fatalf("paths: %v", err)
		}
		t4dRequireMissing(t, paths.Metadata)
		t4dRequireMissing(t, paths.Body)
	}
	if got := st.objectCount(); got != 0 {
		t.Fatalf("index count = %d", got)
	}
}

func TestT4DContextCanceledOperations(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)
	t4dCommit(t, st, id, "hello")

	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer lease.release()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := st.openObject(ctx, id); !errors.Is(err, context.Canceled) {
		t.Fatalf("open error = %v", err)
	}
	if err := st.invalidate(ctx, id); !errors.Is(err, context.Canceled) {
		t.Fatalf("invalidate error = %v", err)
	}
	if _, err := st.commitObject(ctx, lease, t4dMetadata(t, id, "canceled"), strings.NewReader("canceled"), 1024, durabilityNone); !errors.Is(err, context.Canceled) {
		t.Fatalf("commit error = %v", err)
	}
}

func TestT4DRecoverInitializesGenerationFence(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	old := t4cObject(t, layout, id, 5, "old", nil)

	st := t4dRecovered(t, layout)
	entry, ok := st.entry(id)
	if !ok || entry.Generation != 5 {
		t.Fatalf("entry = %+v ok=%v", entry, ok)
	}
	published := t4dCommit(t, st, id, "new")
	if published.Generation != 6 {
		t.Fatalf("generation = %d, want 6", published.Generation)
	}
	t4dRequireMissing(t, old.Body)
}

func TestT4DRecoverRejectsActiveLease(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)

	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := st.recover(context.Background()); !errors.Is(err, errStoreBusy) {
		t.Fatalf("recover error = %v", err)
	}
	if !st.ready() {
		t.Fatal("store must stay ready when a re-scan is rejected")
	}
	lease.release()
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover after release: %v", err)
	}
}

func TestT4DCommitRequiresValidLease(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)

	if _, err := st.commitObject(context.Background(), nil, t4dMetadata(t, id, "x"), strings.NewReader("x"), 1024, durabilityNone); !errors.Is(err, errWriteLeaseInvalid) {
		t.Fatalf("nil lease error = %v", err)
	}

	other := t4dRecovered(t, newObjectLayout(t.TempDir()))
	foreign, err := other.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("foreign acquire: %v", err)
	}
	defer foreign.release()
	if _, err := st.commitObject(context.Background(), foreign, t4dMetadata(t, id, "x"), strings.NewReader("x"), 1024, durabilityNone); !errors.Is(err, errWriteLeaseInvalid) {
		t.Fatalf("foreign lease error = %v", err)
	}

	released, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	released.release()
	if _, err := st.commitObject(context.Background(), released, t4dMetadata(t, id, "x"), strings.NewReader("x"), 1024, durabilityNone); !errors.Is(err, errWriteLeaseReleased) {
		t.Fatalf("released lease error = %v", err)
	}
}

func TestT4DConcurrentRecoverSerialized(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := st.recover(context.Background()); err != nil {
				t.Errorf("recover: %v", err)
			}
		}()
	}
	wg.Wait()
	if !st.ready() {
		t.Fatal("store must be ready after serialized scans")
	}
	t4cRequireCount(t, st, 0)
}

func TestT4DConcurrentWriteLeaseSingleWinner(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)

	const workers = 16
	start := make(chan struct{})
	leases := make(chan *writeLease, workers)
	var wg sync.WaitGroup
	var winners atomic.Int32
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			lease, err := st.acquireWrite(context.Background(), id)
			if err == nil {
				winners.Add(1)
				leases <- lease
				return
			}
			if !errors.Is(err, errWriteLeaseBusy) {
				t.Errorf("acquire: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := winners.Load(); got != 1 {
		t.Fatalf("winners = %d, want 1", got)
	}
	lease := <-leases
	published, err := st.commitObject(context.Background(), lease, t4dMetadata(t, id, "winner"), strings.NewReader("winner"), 1024, durabilityNone)
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	lease.release()
	if published.Generation != 1 {
		t.Fatalf("generation = %d", published.Generation)
	}

	next, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	next.release()
}

func TestT4DConcurrentIndexUpdates(t *testing.T) {
	index := newStoreIndex()
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(n byte) {
			defer wg.Done()
			id := t4cIdentityN(n)
			for i := 0; i < 100; i++ {
				index.upsert(indexEntry{Identity: id, Generation: uint64(i + 1)})
				_, _ = index.lookup(id)
				_ = index.len()
				_ = index.snapshot()
			}
		}(byte(worker + 1))
	}
	wg.Wait()
	if got := index.len(); got != 8 {
		t.Fatalf("index len = %d, want 8", got)
	}
}
