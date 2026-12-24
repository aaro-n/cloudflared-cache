package cache

// CC-01: generation-fence reclamation is bounded and eligibility based. A
// fence stays in memory while a key is indexed or referenced by a writer,
// reader, pending deletion, removal, ledger, or retry entry. Reclaiming only
// after all references clear prevents an old writer from committing over a
// newer generation (no ABA).

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func cc01Identity(i int) objectIdentity {
	var base, variant [32]byte
	binary.BigEndian.PutUint32(base[1:5], uint32(i))
	for j := 5; j < len(base); j++ {
		base[j] = byte(i) ^ byte(j*13)
	}
	for j := 1; j < len(variant); j++ {
		variant[j] = byte(i>>uint(j%4*8)) ^ byte(j*29)
	}
	return newObjectIdentity(base, variant)
}

func cc01Keys(ids []objectIdentity) []indexKey {
	keys := make([]indexKey, len(ids))
	for i, id := range ids {
		keys[i] = indexKeyFor(id)
	}
	return keys
}

func cc01Fence(st *store, id objectIdentity) uint64 {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.generations[indexKeyFor(id)]
}

func cc01GenerationCount(st *store) int {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return len(st.generations)
}

func cc01ReadAll(t *testing.T, st *store, id objectIdentity) string {
	t.Helper()
	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return string(data)
}

func TestCC01GenerationFencesAreReclaimedAfterUniqueKeysEvict(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	total := generationReclaimBatch*3 + 37
	ids := make([]objectIdentity, total)
	for i := range ids {
		ids[i] = cc01Identity(i)
		if _, err := t4eTryCommit(t, st, ids[i], "body"); err != nil {
			t.Fatalf("commit %d: %v", i, err)
		}
	}
	if got := cc01GenerationCount(st); got != total {
		t.Fatalf("generation fences after commits = %d, want %d", got, total)
	}
	for i, id := range ids {
		if err := st.invalidate(context.Background(), id); err != nil {
			t.Fatalf("invalidate %d: %v", i, err)
		}
	}
	// Batch-driven reclamation may leave fewer than one batch queued.
	if got := cc01GenerationCount(st); got > generationReclaimBatch {
		t.Fatalf("generation fences after eviction = %d, want <= %d", got, generationReclaimBatch)
	}
	// One final eligibility pass proves every evicted key is reclaimable.
	st.reclaimGenerationsForTest(cc01Keys(ids)...)
	if got := cc01GenerationCount(st); got != 0 {
		t.Fatalf("generation fences after reclaim = %d, want 0", got)
	}
	if got := st.objectCount(); got != 0 {
		t.Fatalf("object count = %d, want 0", got)
	}
}

func TestCC01ActiveWriterBlocksReclaimAndStaleCommitRejected(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := cc01Identity(1)
	published, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire write: %v", err)
	}
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	fence := cc01Fence(st, id)
	if fence == 0 {
		t.Fatal("fence must exist after invalidate")
	}
	st.reclaimGenerationsForTest(indexKeyFor(id))
	if got := cc01Fence(st, id); got != fence {
		t.Fatalf("fence reclaimed while writer active: got %d, want %d", got, fence)
	}

	_, err = st.commitObject(
		context.Background(),
		lease,
		t4dMetadata(t, id, "stale"),
		strings.NewReader("stale"),
		1024,
		durabilityNone,
	)
	if !errors.Is(err, errGenerationStale) {
		t.Fatalf("stale commit = %v, want errGenerationStale", err)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("stale commit must not publish an index entry")
	}
	if _, statErr := os.Stat(published.MetadataPath); !os.IsNotExist(statErr) {
		t.Fatalf("stale commit must not recreate metadata: %v", statErr)
	}

	lease.release()
	st.reclaimGenerationsForTest(indexKeyFor(id))
	if got := cc01Fence(st, id); got != 0 {
		t.Fatalf("fence after release+reclaim = %d, want reclaimed", got)
	}
}

func TestCC01ReclaimThenRewriteStartsFreshGeneration(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := cc01Identity(2)
	if _, err := t4eTryCommit(t, st, id, "old"); err != nil {
		t.Fatalf("first commit: %v", err)
	}
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	st.reclaimGenerationsForTest(indexKeyFor(id))
	if got := cc01Fence(st, id); got != 0 {
		t.Fatalf("fence after reclaim = %d, want reclaimed", got)
	}
	published, err := t4eTryCommit(t, st, id, "new")
	if err != nil {
		t.Fatalf("second commit: %v", err)
	}
	if published.Generation != 1 {
		t.Fatalf("generation after reclamation = %d, want 1", published.Generation)
	}
	if got := cc01ReadAll(t, st, id); got != "new" {
		t.Fatalf("body = %q, want %q", got, "new")
	}
}

func TestCC01ReaderReferenceBlocksReclaimUntilClose(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := cc01Identity(3)
	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	st.reclaimGenerationsForTest(indexKeyFor(id))
	if got := cc01Fence(st, id); got == 0 {
		t.Fatal("fence reclaimed while reader reference is active")
	}
	if _, err := os.Stat(published.BodyPath); err != nil {
		t.Fatalf("body deleted while reader active: %v", err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(data) != "hello" {
		t.Fatalf("body = %q, want hello", data)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := os.Stat(published.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("body must be deleted after last reader closes: %v", err)
	}
	st.reclaimGenerationsForTest(indexKeyFor(id))
	if got := cc01Fence(st, id); got != 0 {
		t.Fatalf("fence after reader release+reclaim = %d, want 0", got)
	}
}

func TestCC01GenerationReclaimHonorsEveryReferenceKind(t *testing.T) {
	type refKind struct {
		name  string
		add   func(t *testing.T, st *store, layout objectLayout, key indexKey, id objectIdentity)
		clear func(st *store, layout objectLayout, key indexKey, id objectIdentity)
	}
	kinds := []refKind{
		{
			name: "index",
			add: func(_ *testing.T, st *store, _ objectLayout, _ indexKey, id objectIdentity) {
				st.mu.Lock()
				st.index.upsert(indexEntry{Identity: id, Generation: 3})
				st.mu.Unlock()
			},
			clear: func(st *store, _ objectLayout, _ indexKey, id objectIdentity) {
				st.mu.Lock()
				st.index.remove(id)
				st.mu.Unlock()
			},
		},
		{
			name: "writer",
			add: func(_ *testing.T, st *store, _ objectLayout, key indexKey, id objectIdentity) {
				st.mu.Lock()
				st.writers[key] = &writeLease{store: st, id: id, key: key}
				st.mu.Unlock()
			},
			clear: func(st *store, _ objectLayout, key indexKey, _ objectIdentity) {
				st.mu.Lock()
				delete(st.writers, key)
				st.mu.Unlock()
			},
		},
		{
			name: "readRef",
			add: func(_ *testing.T, st *store, _ objectLayout, key indexKey, _ objectIdentity) {
				st.mu.Lock()
				st.readRefs[key] = map[uint64]int{2: 1}
				st.mu.Unlock()
			},
			clear: func(st *store, _ objectLayout, key indexKey, _ objectIdentity) {
				st.mu.Lock()
				delete(st.readRefs, key)
				st.mu.Unlock()
			},
		},
		{
			name: "pendingBody",
			add: func(_ *testing.T, st *store, _ objectLayout, key indexKey, _ objectIdentity) {
				st.mu.Lock()
				st.addPendingBodyLocked(key, 2, pendingDeletion{BodyLength: 5})
				st.mu.Unlock()
			},
			clear: func(st *store, _ objectLayout, key indexKey, _ objectIdentity) {
				st.mu.Lock()
				delete(st.pendingBodies, key)
				st.mu.Unlock()
			},
		},
		{
			name: "activeKeyRemoval",
			add: func(_ *testing.T, st *store, _ objectLayout, key indexKey, _ objectIdentity) {
				st.mu.Lock()
				st.beginKeyRemovalLocked(key)
				st.mu.Unlock()
			},
			clear: func(st *store, _ objectLayout, key indexKey, _ objectIdentity) {
				st.mu.Lock()
				delete(st.activeKeyRemovals, key)
				st.mu.Unlock()
			},
		},
		{
			name: "retiredLedger",
			add: func(_ *testing.T, st *store, _ objectLayout, key indexKey, _ objectIdentity) {
				st.mu.Lock()
				st.retiredLedger[ledgerID{key: key, generation: 2}] = &ledgerRecord{}
				st.mu.Unlock()
			},
			clear: func(st *store, _ objectLayout, key indexKey, _ objectIdentity) {
				st.mu.Lock()
				delete(st.retiredLedger, ledgerID{key: key, generation: 2})
				st.mu.Unlock()
			},
		},
		{
			name: "bodyRetry",
			add: func(t *testing.T, st *store, layout objectLayout, _ indexKey, id objectIdentity) {
				t.Helper()
				path, err := layout.bodyPath(id, 2)
				if err != nil {
					t.Fatalf("body path: %v", err)
				}
				st.mu.Lock()
				st.bodyRetry = map[string]bodyDeletion{path: {path: path}}
				st.mu.Unlock()
			},
			clear: func(st *store, _ objectLayout, _ indexKey, _ objectIdentity) {
				st.mu.Lock()
				st.bodyRetry = nil
				st.mu.Unlock()
			},
		},
		{
			name: "trashRetry",
			add: func(t *testing.T, st *store, layout objectLayout, _ indexKey, id objectIdentity) {
				t.Helper()
				path, err := layout.trashBodyPath(id, 2)
				if err != nil {
					t.Fatalf("trash path: %v", err)
				}
				st.mu.Lock()
				st.trashRetry = map[string]int64{path: 5}
				st.mu.Unlock()
			},
			clear: func(st *store, _ objectLayout, _ indexKey, _ objectIdentity) {
				st.mu.Lock()
				st.trashRetry = nil
				st.mu.Unlock()
			},
		},
	}
	for _, kind := range kinds {
		t.Run(kind.name, func(t *testing.T) {
			layout := newObjectLayout(t.TempDir())
			st := t4eStore(t, layout, newStoreFS(), storeLimits{})
			id := cc01Identity(11)
			key := indexKeyFor(id)
			st.mu.Lock()
			st.generations[key] = 3
			st.mu.Unlock()

			kind.add(t, st, layout, key, id)
			st.reclaimGenerationsForTest(key)
			if got := cc01Fence(st, id); got != 3 {
				t.Fatalf("fence = %d, want 3 while %s reference is active", got, kind.name)
			}

			kind.clear(st, layout, key, id)
			st.reclaimGenerationsForTest(key)
			if got := cc01Fence(st, id); got != 0 {
				t.Fatalf("fence = %d, want 0 after %s reference cleared", got, kind.name)
			}
		})
	}
}

func TestCC01DeletionPathParsingRejectsForeignPaths(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := cc01Identity(12)
	key := indexKeyFor(id)
	bodyPath, err := layout.bodyPath(id, 2)
	if err != nil {
		t.Fatalf("body path: %v", err)
	}
	trashPath, err := layout.trashBodyPath(id, 2)
	if err != nil {
		t.Fatalf("trash path: %v", err)
	}
	if parsed, ok := st.keyFromDeletionPathLocked(bodyPath); !ok || parsed != key {
		t.Fatalf("body path parsed as %+v ok=%v, want %+v", parsed, ok, key)
	}
	if parsed, ok := st.keyFromDeletionPathLocked(trashPath); !ok || parsed != key {
		t.Fatalf("trash path parsed as %+v ok=%v, want %+v", parsed, ok, key)
	}
	foreign := []string{
		"",
		filepath.Join(t.TempDir(), "x.body"),
		filepath.Join(layout.tmpDir(), "x.body"),
		bodyPath + ".tmp",
		layout.baseDir() + string(os.PathSeparator) + "trash" + string(os.PathSeparator) + "bad-name.trash",
	}
	for _, path := range foreign {
		if parsed, ok := st.keyFromDeletionPathLocked(path); ok {
			t.Fatalf("foreign path %q parsed as %+v", path, parsed)
		}
	}
}

func TestCC01ConcurrentCommitInvalidateAndReclaimNoABA(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	const workers = 8
	const keys = 16
	const rounds = 20
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				id := cc01Identity((r*workers + w) % keys)
				body := fmt.Sprintf("w%d-r%d", w, r)
				lease, err := st.acquireWrite(context.Background(), id)
				if err != nil {
					if errors.Is(err, errWriteLeaseBusy) {
						continue
					}
					errCh <- fmt.Errorf("acquire: %w", err)
					return
				}
				_, commitErr := st.commitObject(
					context.Background(),
					lease,
					t4dMetadata(t, id, body),
					strings.NewReader(body),
					1024,
					durabilityNone,
				)
				lease.release()
				if commitErr != nil &&
					!errors.Is(commitErr, errGenerationStale) &&
					!errors.Is(commitErr, errWriteLeaseReleased) {
					errCh <- fmt.Errorf("commit: %w", commitErr)
					return
				}
				if err := st.invalidate(context.Background(), id); err != nil {
					errCh <- fmt.Errorf("invalidate: %w", err)
					return
				}
			}
		}(w)
	}
	stop := make(chan struct{})
	var reclaimWG sync.WaitGroup
	reclaimWG.Add(1)
	go func() {
		defer reclaimWG.Done()
		for {
			select {
			case <-stop:
				return
			default:
				st.mu.Lock()
				st.reclaimGenerationsLocked()
				st.mu.Unlock()
				runtime.Gosched()
			}
		}
	}()
	wg.Wait()
	close(stop)
	reclaimWG.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	for i := 0; i < keys; i++ {
		id := cc01Identity(i)
		st.reclaimGenerationsForTest(indexKeyFor(id))
		if got := cc01Fence(st, id); got != 0 {
			t.Fatalf("key %d fence = %d after activity and reclaim, want 0", i, got)
		}
	}
}
