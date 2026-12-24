package cache

// CC-03: a failed publish must not destroy a still-valid old object. The old
// metadata snapshot is restored only while the generation fence still matches;
// stale publishes drop their new files without resurrecting old metadata.

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func cc03ReadBody(t *testing.T, st *store, id objectIdentity) string {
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

func cc03ReadMetaGeneration(t *testing.T, st *store, id objectIdentity) uint64 {
	t.Helper()
	meta, err := st.readMetadata(id)
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	return meta.Generation
}

func cc03Commit(t *testing.T, st *store, id objectIdentity, body string, durability durabilityMode) error {
	t.Helper()
	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		return err
	}
	defer lease.release()
	_, err = st.commitObject(
		context.Background(),
		lease,
		t4dMetadata(t, id, body),
		strings.NewReader(body),
		1024,
		durability,
	)
	return err
}

func TestCC03SuccessfulReplaceCleansBackup(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(29)
	first, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("first commit: %v", err)
	}
	second, err := t4eTryCommit(t, st, id, "new")
	if err != nil {
		t.Fatalf("second commit: %v", err)
	}
	if second.Generation != first.Generation+1 {
		t.Fatalf("generation = %d, want %d", second.Generation, first.Generation+1)
	}
	t4dRequireMissing(t, first.BodyPath)
	if got := cc03ReadBody(t, st, id); got != "new" {
		t.Fatalf("body = %q, want new", got)
	}
	if got := cc03ReadMetaGeneration(t, st, id); got != second.Generation {
		t.Fatalf("metadata generation = %d, want %d", got, second.Generation)
	}
	t4bRequireEmptyTmp(t, layout)
}

func TestCC03MetadataSyncFailureKeepsOldObject(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(30)
	metaPath, err := layout.metadataPath(id)
	if err != nil {
		t.Fatalf("metadata path: %v", err)
	}
	metaDir := filepath.Dir(metaPath)
	fs := newStoreFS()
	origSyncDir := fs.syncDir
	failMetaSync := false
	fs.syncDir = func(path string) error {
		if failMetaSync && path == metaDir {
			return errT4BInjected
		}
		return origSyncDir(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	old, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("old commit: %v", err)
	}

	failMetaSync = true
	err = cc03Commit(t, st, id, "new", durabilitySync)
	if !errors.Is(err, errT4BInjected) {
		t.Fatalf("commit = %v, want injected metadata sync failure", err)
	}
	failMetaSync = false

	cur, ok := st.entry(id)
	if !ok || cur.Generation != old.Generation {
		t.Fatalf("entry = %+v ok=%v, want generation %d", cur, ok, old.Generation)
	}
	if got := cc03ReadMetaGeneration(t, st, id); got != old.Generation {
		t.Fatalf("metadata generation = %d, want %d", got, old.Generation)
	}
	if got := cc03ReadBody(t, st, id); got != "old" {
		t.Fatalf("body = %q, want old", got)
	}
	newBody, err := layout.bodyPath(id, old.Generation+1)
	if err != nil {
		t.Fatalf("new body path: %v", err)
	}
	t4dRequireMissing(t, newBody)
	t4bRequireEmptyTmp(t, layout)

	restarted := t4eStore(t, layout, newStoreFS(), storeLimits{})
	if got := cc03ReadBody(t, restarted, id); got != "old" {
		t.Fatalf("restarted body = %q, want old", got)
	}
	if got := cc03ReadMetaGeneration(t, restarted, id); got != old.Generation {
		t.Fatalf("restarted metadata generation = %d, want %d", got, old.Generation)
	}
}

func TestCC03StreamMetadataSyncFailureKeepsOldObject(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(31)
	metaPath, err := layout.metadataPath(id)
	if err != nil {
		t.Fatalf("metadata path: %v", err)
	}
	metaDir := filepath.Dir(metaPath)
	fs := newStoreFS()
	origSyncDir := fs.syncDir
	failMetaSync := false
	fs.syncDir = func(path string) error {
		if failMetaSync && path == metaDir {
			return errT4BInjected
		}
		return origSyncDir(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	old, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("old commit: %v", err)
	}

	failMetaSync = true
	sw, err := st.beginStream(context.Background(), id, t4dMetadata(t, id, "new"), 1024, durabilitySync)
	if err != nil {
		t.Fatalf("begin stream: %v", err)
	}
	if _, err := sw.Write([]byte("new")); err != nil {
		t.Fatalf("stream write: %v", err)
	}
	err = sw.finish(context.Background(), 3, true)
	if !errors.Is(err, errT4BInjected) {
		t.Fatalf("finish = %v, want injected metadata sync failure", err)
	}
	failMetaSync = false

	if got := cc03ReadBody(t, st, id); got != "old" {
		t.Fatalf("body = %q, want old", got)
	}
	if got := cc03ReadMetaGeneration(t, st, id); got != old.Generation {
		t.Fatalf("metadata generation = %d, want %d", got, old.Generation)
	}
	if _, ok := st.entry(id); !ok {
		t.Fatal("old object must stay indexed")
	}
	newBody, err := layout.bodyPath(id, old.Generation+1)
	if err != nil {
		t.Fatalf("new body path: %v", err)
	}
	t4dRequireMissing(t, newBody)
	t4bRequireEmptyTmp(t, layout)
}

func TestCC03FenceChangeDuringPublishDoesNotResurrectOldMetadata(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(32)
	metaPath, err := layout.metadataPath(id)
	if err != nil {
		t.Fatalf("metadata path: %v", err)
	}
	fs := newStoreFS()
	origRename := fs.rename
	block := false
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	fs.rename = func(old, new string) error {
		if block && new == metaPath {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		}
		return origRename(old, new)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	old, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("old commit: %v", err)
	}

	block = true
	commitErr := make(chan error, 1)
	go func() { commitErr <- cc03Commit(t, st, id, "new", durabilityNone) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("publisher did not reach metadata rename")
	}
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	close(release)
	select {
	case err := <-commitErr:
		if !errors.Is(err, errGenerationStale) {
			t.Fatalf("commit = %v, want errGenerationStale", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("publish did not return after release")
	}
	block = false

	if _, ok := st.entry(id); ok {
		t.Fatal("stale publish must not register an entry")
	}
	t4dRequireMissing(t, metaPath)
	newBody, err := layout.bodyPath(id, old.Generation+1)
	if err != nil {
		t.Fatalf("new body path: %v", err)
	}
	t4dRequireMissing(t, newBody)
	t4dRequireMissing(t, old.BodyPath)
	t4bRequireEmptyTmp(t, layout)

	restarted := t4eStore(t, layout, newStoreFS(), storeLimits{})
	if got := restarted.objectCount(); got != 0 {
		t.Fatalf("recovered objects = %d, want 0 (old metadata must not be resurrected)", got)
	}
}

func TestCC03ShutdownDuringPublishNeverLeavesCorruptObject(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(33)
	metaPath, err := layout.metadataPath(id)
	if err != nil {
		t.Fatalf("metadata path: %v", err)
	}
	fs := newStoreFS()
	origRename := fs.rename
	block := false
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	fs.rename = func(old, new string) error {
		if block && new == metaPath {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		}
		return origRename(old, new)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	old, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("old commit: %v", err)
	}

	block = true
	commitErr := make(chan error, 1)
	go func() { commitErr <- cc03Commit(t, st, id, "new", durabilityNone) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("publisher did not reach metadata rename")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := st.shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown = %v, want deadline exceeded", err)
	}
	if st.ready() {
		t.Fatal("store must not be ready after bounded shutdown")
	}
	close(release)
	select {
	case err := <-commitErr:
		if !errors.Is(err, errStoreNotReady) {
			t.Fatalf("commit after bounded shutdown = %v, want errStoreNotReady", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("publish did not return after shutdown")
	}
	block = false

	// The rollback happened after close, so old metadata is not resurrected.
	// Restart recovery must yield a clean miss, never a mismatched object.
	restarted := t4eStore(t, layout, newStoreFS(), storeLimits{})
	if got := restarted.objectCount(); got != 0 {
		t.Fatalf("recovered objects = %d, want clean miss", got)
	}
	newBody, err := layout.bodyPath(id, old.Generation+1)
	if err != nil {
		t.Fatalf("new body path: %v", err)
	}
	t4dRequireMissing(t, newBody)
	t4dRequireMissing(t, old.BodyPath)
	t4bRequireEmptyTmp(t, layout)
}

func TestCC03RollbackRestoreFailureKeepsPairedObject(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(34)
	metaPath, err := layout.metadataPath(id)
	if err != nil {
		t.Fatalf("metadata path: %v", err)
	}
	metaDir := filepath.Dir(metaPath)
	fs := newStoreFS()
	origRename := fs.rename
	origSyncDir := fs.syncDir
	failMetaSync := false
	failRestore := false
	fs.syncDir = func(path string) error {
		if failMetaSync && path == metaDir {
			return errT4BInjected
		}
		return origSyncDir(path)
	}
	fs.rename = func(old, new string) error {
		if failRestore && new == metaPath && strings.Contains(filepath.Base(old), "backup-") {
			return errT4DInjected
		}
		return origRename(old, new)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	old, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("old commit: %v", err)
	}

	failMetaSync = true
	failRestore = true
	err = cc03Commit(t, st, id, "new", durabilitySync)
	if !errors.Is(err, errT4BInjected) {
		t.Fatalf("commit = %v, want metadata sync failure", err)
	}
	failMetaSync = false
	failRestore = false

	// Restore failed, so the new metadata and body stay paired on disk instead
	// of leaving metadata that points at a missing body.
	meta, err := readStoredMetadata(fs, metaPath)
	if err != nil {
		t.Fatalf("read metadata after failed restore: %v", err)
	}
	if meta.Generation != old.Generation+1 {
		t.Fatalf("metadata generation = %d, want %d", meta.Generation, old.Generation+1)
	}
	newBody, err := layout.bodyPath(id, meta.Generation)
	if err != nil {
		t.Fatalf("new body path: %v", err)
	}
	if data, err := os.ReadFile(newBody); err != nil || string(data) != "new" {
		t.Fatalf("new body must stay paired with new metadata: data=%q err=%v", data, err)
	}

	restarted := t4eStore(t, layout, newStoreFS(), storeLimits{})
	entry, ok := restarted.entry(id)
	if !ok || entry.Generation != meta.Generation {
		t.Fatalf("recovered entry = %+v ok=%v, want generation %d", entry, ok, meta.Generation)
	}
	if got := cc03ReadBody(t, restarted, id); got != "new" {
		t.Fatalf("recovered body = %q, want new", got)
	}
	t4dRequireMissing(t, old.BodyPath)
	t4bRequireEmptyTmp(t, layout)
}
