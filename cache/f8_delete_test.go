package cache

// F8: generation-safe conditional invalidation. A HIT reader may only remove the
// exact generation it observed; a concurrent commit that published a newer
// generation must never be deleted by a delayed corruption invalidation.

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
)

func f8Fence(t *testing.T, st *store, id objectIdentity) uint64 {
	t.Helper()
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.generations[indexKeyFor(id)]
}

func TestF8DeleteMatchingGeneration(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(1)
	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}

	if err := st.removeObjectIfGeneration(context.Background(), id, published.Generation); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("matching generation must be removed from the index")
	}
	t4dRequireMissing(t, published.BodyPath)
	t4dRequireMissing(t, published.MetadataPath)
	if usage, _ := st.usageState(); usage != 0 {
		t.Fatalf("usage = %d, want 0", usage)
	}
}

func TestF8DeleteStaleGenerationIsNoop(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(1)
	first, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("first commit: %v", err)
	}
	second, err := t4eTryCommit(t, st, id, "new")
	if err != nil {
		t.Fatalf("second commit: %v", err)
	}

	fenceBefore := f8Fence(t, st, id)
	usageBefore, _ := st.usageState()
	if err := st.removeObjectIfGeneration(context.Background(), id, first.Generation); err != nil {
		t.Fatalf("stale remove: %v", err)
	}
	entry, ok := st.entry(id)
	if !ok {
		t.Fatal("newer generation must survive a stale conditional remove")
	}
	if entry.Generation != second.Generation {
		t.Fatalf("generation = %d, want %d", entry.Generation, second.Generation)
	}
	if got := f8Fence(t, st, id); got != fenceBefore {
		t.Fatalf("fence = %d, want unchanged %d", got, fenceBefore)
	}
	if usage, _ := st.usageState(); usage != usageBefore {
		t.Fatalf("usage = %d, want unchanged %d", usage, usageBefore)
	}
	if _, err := os.Stat(second.BodyPath); err != nil {
		t.Fatalf("new body missing: %v", err)
	}
	if _, err := os.Stat(second.MetadataPath); err != nil {
		t.Fatalf("new metadata missing: %v", err)
	}
}

func TestF8DeleteMissingEntryIsNoop(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(1)
	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	fenceBefore := f8Fence(t, st, id)

	if err := st.removeObjectIfGeneration(context.Background(), id, published.Generation); err != nil {
		t.Fatalf("missing entry remove: %v", err)
	}
	if got := f8Fence(t, st, id); got != fenceBefore {
		t.Fatalf("fence = %d, want unchanged %d", got, fenceBefore)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("missing entry must stay missing")
	}
}

func TestF8DeleteMetadataFailureKeepsObject(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fail := false
	var metaPath string
	origRemove := fs.remove
	fs.remove = func(path string) error {
		if fail && path == metaPath {
			return errT4DInjected
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(1)
	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	metaPath = published.MetadataPath
	fenceBefore := f8Fence(t, st, id)
	usageBefore, _ := st.usageState()

	fail = true
	if err := st.removeObjectIfGeneration(context.Background(), id, published.Generation); err == nil {
		t.Fatal("remove must fail when metadata removal fails")
	}
	if _, ok := st.entry(id); !ok {
		t.Fatal("failed metadata removal must keep the object indexed")
	}
	if got := f8Fence(t, st, id); got != fenceBefore {
		t.Fatalf("fence = %d, want unchanged %d", got, fenceBefore)
	}
	if usage, _ := st.usageState(); usage != usageBefore {
		t.Fatalf("usage = %d, want unchanged %d", usage, usageBefore)
	}
	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open after failed remove: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	fail = false
	if err := st.removeObjectIfGeneration(context.Background(), id, published.Generation); err != nil {
		t.Fatalf("remove after fix: %v", err)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("object must be removed after successful conditional remove")
	}
}

func TestF8DeleteBodyFailureQueuesRetry(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fail := false
	var bodyPath string
	origRemove := fs.remove
	fs.remove = func(path string) error {
		if fail && path == bodyPath {
			return errT4DInjected
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(1)
	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	bodyPath = published.BodyPath

	fail = true
	if err := st.removeObjectIfGeneration(context.Background(), id, published.Generation); err != nil {
		t.Fatalf("remove must not fail on a queued body deletion: %v", err)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("index entry must be removed even when body deletion is queued")
	}
	if _, err := os.Stat(published.BodyPath); err != nil {
		t.Fatalf("body must remain until retry: %v", err)
	}
	if usage, _ := st.usageState(); usage != published.BodyLength {
		t.Fatalf("usage = %d, want body bytes %d", usage, published.BodyLength)
	}

	fail = false
	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain: %v", err)
	}
	t4dRequireMissing(t, published.BodyPath)
	if usage, _ := st.usageState(); usage != 0 {
		t.Fatalf("usage after retry = %d", usage)
	}
}

func TestF8DeleteMatchingGenerationWaitsForReader(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(1)
	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	if err := st.removeObjectIfGeneration(context.Background(), id, published.Generation); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("index entry must be removed")
	}
	if _, err := os.Stat(published.BodyPath); err != nil {
		t.Fatalf("body must survive an active reader: %v", err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("body = %q", got)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	t4dRequireMissing(t, published.BodyPath)
}

func TestF8DeleteClosedStoreReturnsError(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(1)
	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := st.shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	if err := st.removeObjectIfGeneration(context.Background(), id, published.Generation); !errors.Is(err, errStoreClosed) {
		t.Fatalf("remove on closed store = %v, want errStoreClosed", err)
	}
}
