package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var (
	t4cNow         = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	errT4CInjected = errors.New("t4c injected failure")
)

func t4cIdentityN(n byte) objectIdentity {
	var base, variant [32]byte
	for i := range base {
		base[i] = n
		variant[i] = n ^ 0xa5
	}
	// Keep every seed distinct while avoiding an all-zero base hash.
	base[0] = 0
	base[1] = n
	variant[1] = 0
	return newObjectIdentity(base, variant)
}

func t4cNewStore(layout objectLayout, fs storeFS) *store {
	return newStore(layout, fs, func() time.Time { return t4cNow })
}

func t4cObject(t *testing.T, layout objectLayout, id objectIdentity, generation uint64, body string, mutate func(*storedMetadata)) objectPaths {
	t.Helper()
	paths, err := layout.paths(id, generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cWriteFile(t, paths.Body, []byte(body))

	meta := t4aValidMetadata(t)
	meta.Identity = id
	meta.Generation = generation
	meta.BodyLength = int64(len(body))
	sum := sha256.Sum256([]byte(body))
	meta.BodySHA256 = hex.EncodeToString(sum[:])
	meta.LastAccess = t4cNow
	if mutate != nil {
		mutate(&meta)
	}
	t4cWriteMetadata(t, paths.Metadata, meta)
	return paths
}

func t4cWriteMetadata(t *testing.T, path string, meta storedMetadata) {
	t.Helper()
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}
	t4cWriteFile(t, path, raw)
}

func t4cWriteFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func t4cRequireMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("%s must not exist (err=%v)", path, err)
	}
}

func t4cRequireCount(t *testing.T, st *store, want int) {
	t.Helper()
	if got := st.objectCount(); got != want {
		t.Fatalf("index count = %d, want %d", got, want)
	}
}

func TestT4CRecoverRegistersValidObject(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	t4cObject(t, layout, id, 1, "hello", nil)

	st := t4cNewStore(layout, newStoreFS())
	if st.ready() {
		t.Fatal("store must not be ready before recover")
	}
	if st.objectCount() != 0 {
		t.Fatal("store must start with an empty index")
	}
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if !st.ready() {
		t.Fatal("store must be ready after a successful recover")
	}
	if st.recoveryError() != nil {
		t.Fatalf("recovery error = %v", st.recoveryError())
	}
	t4cRequireCount(t, st, 1)

	entry, ok := st.entry(id)
	if !ok {
		t.Fatal("recovered entry missing")
	}
	if entry.Generation != 1 || entry.BodyLength != 5 {
		t.Fatalf("entry = %+v", entry)
	}
	if !entry.serviceable(t4cNow) {
		t.Fatal("fresh object must stay serviceable")
	}
	if got := st.recoveryStats().Registered; got != 1 {
		t.Fatalf("registered = %d", got)
	}
}

func TestT4CRecoverIsIdempotent(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	paths := t4cObject(t, layout, id, 1, "hello", nil)

	st := t4cNewStore(layout, newStoreFS())
	for i := 0; i < 2; i++ {
		if err := st.recover(context.Background()); err != nil {
			t.Fatalf("recover %d: %v", i, err)
		}
		t4cRequireCount(t, st, 1)
		if got := st.recoveryStats().Registered; got != 1 {
			t.Fatalf("recover %d registered = %d", i, got)
		}
	}
	if _, err := os.Stat(paths.Body); err != nil {
		t.Fatalf("body removed by repeated scan: %v", err)
	}
	if _, err := os.Stat(paths.Metadata); err != nil {
		t.Fatalf("metadata removed by repeated scan: %v", err)
	}
}

func TestT4CRecoverRestoresLastAccess(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	withSnapshot := t4cIdentityN(1)
	t4cObject(t, layout, withSnapshot, 1, "one", nil)

	fallbackID := t4cIdentityN(2)
	fallbackPaths := t4cObject(t, layout, fallbackID, 1, "two", func(m *storedMetadata) {
		m.LastAccess = time.Time{}
	})
	fallback := t4cNow.Add(-2 * time.Hour)
	if err := os.Chtimes(fallbackPaths.Metadata, fallback, fallback); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}

	entry, ok := st.entry(withSnapshot)
	if !ok || !entry.LastAccess.Equal(t4cNow) {
		t.Fatalf("snapshot last access = %+v ok=%v", entry.LastAccess, ok)
	}
	entry, ok = st.entry(fallbackID)
	if !ok {
		t.Fatal("fallback entry missing")
	}
	if entry.LastAccess.Unix() != fallback.Unix() {
		t.Fatalf("fallback last access = %v, want %v", entry.LastAccess, fallback)
	}
}

func TestT4CRecoverKeepsStaleButNotFresh(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	staleID := t4cIdentityN(1)
	freshID := t4cIdentityN(2)
	t4cObject(t, layout, staleID, 1, "old", func(m *storedMetadata) {
		m.Freshness.FreshUntil = t4cNow.Add(-time.Minute)
	})
	t4cObject(t, layout, freshID, 1, "new", func(m *storedMetadata) {
		m.Freshness.FreshUntil = t4cNow.Add(time.Minute)
	})

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 2)

	stale, ok := st.entry(staleID)
	if !ok || stale.serviceable(t4cNow) {
		t.Fatalf("expired object must be restored as non-serviceable: %+v ok=%v", stale, ok)
	}
	fresh, ok := st.entry(freshID)
	if !ok || !fresh.serviceable(t4cNow) {
		t.Fatalf("future object must remain serviceable: %+v ok=%v", fresh, ok)
	}
}

func TestT4CRecoverFailsWhenRootNotWritable(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fs.createTemp = func(string, string) (storeFile, error) {
		return nil, errT4CInjected
	}

	st := t4cNewStore(layout, fs)
	err := st.recover(context.Background())
	if !errors.Is(err, errT4CInjected) {
		t.Fatalf("recover error = %v", err)
	}
	if st.ready() {
		t.Fatal("store must not become ready after a failed probe")
	}
	t4cRequireCount(t, st, 0)
	if !errors.Is(st.recoveryError(), errT4CInjected) {
		t.Fatalf("stored recovery error = %v", st.recoveryError())
	}
}

func TestT4CRecoverFailsWhenScanFails(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origReadDir := fs.readDir
	fs.readDir = func(path string) ([]os.DirEntry, error) {
		if path == layout.metadataRoot() {
			return nil, errT4CInjected
		}
		return origReadDir(path)
	}

	st := t4cNewStore(layout, fs)
	if err := st.recover(context.Background()); !errors.Is(err, errT4CInjected) {
		t.Fatalf("recover error = %v", err)
	}
	if st.ready() {
		t.Fatal("store must not be ready when the metadata scan fails")
	}
	t4cRequireCount(t, st, 0)
}

func TestT4CRecoverFailureAfterSuccessClearsIndex(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	t4cObject(t, layout, id, 1, "hello", nil)

	fail := false
	fs := newStoreFS()
	origReadDir := fs.readDir
	fs.readDir = func(path string) ([]os.DirEntry, error) {
		if fail && path == layout.metadataRoot() {
			return nil, errT4CInjected
		}
		return origReadDir(path)
	}

	st := t4cNewStore(layout, fs)
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("initial recover: %v", err)
	}
	t4cRequireCount(t, st, 1)

	fail = true
	if err := st.recover(context.Background()); !errors.Is(err, errT4CInjected) {
		t.Fatalf("second recover error = %v", err)
	}
	if st.ready() {
		t.Fatal("store must not stay ready after a failed re-scan")
	}
	t4cRequireCount(t, st, 0)
}

func TestT4CRecoverCanceled(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("recover error = %v", err)
	}
	if st.ready() {
		t.Fatal("canceled recovery must not become ready")
	}
}

func TestT4CRecoverScalesToManyObjects(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	const total = 48
	for i := 1; i <= total; i++ {
		t4cObject(t, layout, t4cIdentityN(byte(i)), 1, "body", nil)
	}
	junk := filepath.Join(layout.bodyRoot(), "junk")
	t4cWriteFile(t, junk, []byte("not a body"))
	leftover := filepath.Join(layout.tmpDir(), "leftover.body")
	t4cWriteFile(t, leftover, []byte("tmp"))

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, total)
	if got := st.recoveryStats().Registered; got != total {
		t.Fatalf("registered = %d, want %d", got, total)
	}
	t4cRequireMissing(t, junk)
	t4cRequireMissing(t, leftover)
}
