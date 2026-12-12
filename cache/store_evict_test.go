package cache

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func t4eEntry(id objectIdentity, generation uint64, bodyLength, metadataLength int64, lastAccess time.Time, keepUntil time.Time) indexEntry {
	return indexEntry{
		Identity:       id,
		Generation:     generation,
		BodyLength:     bodyLength,
		MetadataLength: metadataLength,
		Freshness:      storedFreshness{KeepUntil: keepUntil},
		LastAccess:     lastAccess,
	}
}

func TestT4EEvictMovesToTrashAndDeletes(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(1)
	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := st.evict(context.Background(), id); err != nil {
		t.Fatalf("evict: %v", err)
	}
	t4cRequireCount(t, st, 0)
	t4dRequireMissing(t, published.BodyPath)
	trashPath, err := layout.trashBodyPath(id, published.Generation)
	if err != nil {
		t.Fatalf("trash path: %v", err)
	}
	t4dRequireMissing(t, trashPath)
	if usage, _ := st.usageState(); usage != 0 {
		t.Fatalf("usage = %d, want 0", usage)
	}
}

func TestT4EEvictWaitsForReader(t *testing.T) {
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
	if err := st.evict(context.Background(), id); err != nil {
		t.Fatalf("evict: %v", err)
	}
	if _, err := os.Stat(published.BodyPath); err != nil {
		t.Fatalf("body must survive active reader: %v", err)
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
	if usage, _ := st.usageState(); usage != 0 {
		t.Fatalf("usage = %d, want 0", usage)
	}
}

func TestT4ETrashDeleteFailureRetries(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	failTrash := true
	origRemove := fs.remove
	fs.remove = func(path string) error {
		if failTrash && strings.Contains(path, string(os.PathSeparator)+"trash"+string(os.PathSeparator)) {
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

	if err := st.evict(context.Background(), id); err != nil {
		t.Fatalf("evict: %v", err)
	}
	t4cRequireCount(t, st, 0)
	t4dRequireMissing(t, published.BodyPath)
	trashPath, err := layout.trashBodyPath(id, published.Generation)
	if err != nil {
		t.Fatalf("trash path: %v", err)
	}
	if _, err := os.Stat(trashPath); err != nil {
		t.Fatalf("trash file missing: %v", err)
	}
	if usage, _ := st.usageState(); usage != published.BodyLength {
		t.Fatalf("usage = %d, want body bytes %d", usage, published.BodyLength)
	}

	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain with failure: %v", err)
	}
	if _, err := os.Stat(trashPath); err != nil {
		t.Fatalf("trash file must remain after failed retry: %v", err)
	}

	failTrash = false
	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain after fix: %v", err)
	}
	t4dRequireMissing(t, trashPath)
	if usage, _ := st.usageState(); usage != 0 {
		t.Fatalf("usage after retry = %d", usage)
	}
}

func TestT4ERestartAfterTrashFailure(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	fs.remove = func(path string) error {
		if strings.Contains(path, string(os.PathSeparator)+"trash"+string(os.PathSeparator)) {
			return errT4DInjected
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(1)
	if _, err := t4eTryCommit(t, st, id, "hello"); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := st.evict(context.Background(), id); err != nil {
		t.Fatalf("evict: %v", err)
	}

	fs.remove = origRemove
	restarted := t4eStore(t, layout, fs, storeLimits{})
	t4cRequireCount(t, restarted, 0)
	if usage, _ := restarted.usageState(); usage != 0 {
		t.Fatalf("usage after restart = %d", usage)
	}
}

func TestT4EBodyDeleteFailureQueuesAndRetries(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fail := false
	origRemove := fs.remove
	fs.remove = func(path string) error {
		if fail {
			return errT4DInjected
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(1)
	first, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("first commit: %v", err)
	}

	fail = true
	second, err := t4eTryCommit(t, st, id, "new")
	if err != nil {
		t.Fatalf("second commit: %v", err)
	}
	want := first.BodyLength + second.BodyLength + second.MetadataLength
	if usage, _ := st.usageState(); usage != want {
		t.Fatalf("usage = %d, want %d (old body still on disk)", usage, want)
	}
	if _, err := os.Stat(first.BodyPath); err != nil {
		t.Fatalf("old body must remain until retry: %v", err)
	}

	fail = false
	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain: %v", err)
	}
	t4dRequireMissing(t, first.BodyPath)
	if usage, _ := st.usageState(); usage != second.BodyLength+second.MetadataLength {
		t.Fatalf("usage after retry = %d", usage)
	}
}

func TestT4EInvalidateMetadataFailureKeepsObject(t *testing.T) {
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

	fail = true
	if err := st.invalidate(context.Background(), id); err == nil {
		t.Fatal("invalidate must fail when metadata removal fails")
	}
	if _, ok := st.entry(id); !ok {
		t.Fatal("failed metadata removal must keep the object indexed")
	}
	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open after failed invalidate: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	fail = false
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate after fix: %v", err)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("object must be removed after successful invalidate")
	}
}

func TestT4EEvictionExpiredBeforeLRU(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{MaxSize: 30})
	expired := t4eEntry(t4cIdentityN(1), 1, 10, 10, t4cNow, t4cNow.Add(-time.Hour))
	fresh := t4eEntry(t4cIdentityN(2), 1, 10, 10, t4cNow.Add(-10*time.Hour), time.Time{})
	st.index.upsert(expired)
	st.index.upsert(fresh)
	st.mu.Lock()
	st.usage = 40
	st.mu.Unlock()

	if err := st.enforceCapacity(context.Background()); err != nil {
		t.Fatalf("enforce: %v", err)
	}
	if _, ok := st.entry(expired.Identity); ok {
		t.Fatal("keep-expired object must be evicted first")
	}
	if _, ok := st.entry(fresh.Identity); !ok {
		t.Fatal("fresh object must remain")
	}
	if usage, _ := st.usageState(); usage != 20 {
		t.Fatalf("usage = %d, want 20", usage)
	}
}

func TestT4EEvictionLRU(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{MaxSize: 30})
	oldest := t4eEntry(t4cIdentityN(1), 1, 10, 10, t4cNow.Add(-2*time.Hour), time.Time{})
	newer := t4eEntry(t4cIdentityN(2), 1, 10, 10, t4cNow.Add(-time.Hour), time.Time{})
	st.index.upsert(oldest)
	st.index.upsert(newer)
	st.mu.Lock()
	st.usage = 40
	st.mu.Unlock()

	if err := st.enforceCapacity(context.Background()); err != nil {
		t.Fatalf("enforce: %v", err)
	}
	if _, ok := st.entry(oldest.Identity); ok {
		t.Fatal("oldest object must be evicted first")
	}
	if _, ok := st.entry(newer.Identity); !ok {
		t.Fatal("newer object must remain")
	}
}

func TestT4ETouchMovesObjectOutOfLRU(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	now := t4cNow
	st := newStoreWithLimits(layout, newStoreFS(), func() time.Time { return now }, storeLimits{})
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	first := t4cIdentityN(1)
	second := t4cIdentityN(2)
	if _, err := t4eTryCommit(t, st, first, "first"); err != nil {
		t.Fatalf("commit first: %v", err)
	}
	if _, err := t4eTryCommit(t, st, second, "second"); err != nil {
		t.Fatalf("commit second: %v", err)
	}

	now = t4cNow.Add(time.Hour)
	reader, err := st.openObject(context.Background(), first)
	if err != nil {
		t.Fatalf("open first: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close first: %v", err)
	}

	usage, _ := st.usageState()
	st.mu.Lock()
	st.limits.MaxSize = usage - 1
	st.mu.Unlock()
	if err := st.enforceCapacity(context.Background()); err != nil {
		t.Fatalf("enforce: %v", err)
	}
	if _, ok := st.entry(first); !ok {
		t.Fatal("recently opened object must not be evicted")
	}
	if _, ok := st.entry(second); ok {
		t.Fatal("unopened object must be chosen by LRU")
	}
}
