package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func t4cMetadataFor(t *testing.T, id objectIdentity, generation uint64, body string) storedMetadata {
	t.Helper()
	meta := t4aValidMetadata(t)
	meta.Identity = id
	meta.Generation = generation
	meta.BodyLength = int64(len(body))
	sum := sha256.Sum256([]byte(body))
	meta.BodySHA256 = hex.EncodeToString(sum[:])
	meta.LastAccess = t4cNow
	return meta
}

func TestT4CRecoverRemovesLengthMismatch(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	paths := t4cObject(t, layout, id, 1, "hello", nil)

	meta := t4cMetadataFor(t, id, 1, "hello")
	meta.BodyLength++
	t4cWriteMetadata(t, paths.Metadata, meta)

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 0)
	t4cRequireMissing(t, paths.Metadata)
	t4cRequireMissing(t, paths.Body)
}

func TestT4CRecoverRemovesHashMismatch(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	paths := t4cObject(t, layout, id, 1, "hello", nil)

	meta := t4cMetadataFor(t, id, 1, "hello")
	meta.BodySHA256 = strings.Repeat("b", 64)
	t4cWriteMetadata(t, paths.Metadata, meta)

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 0)
	t4cRequireMissing(t, paths.Metadata)
	t4cRequireMissing(t, paths.Body)
}

func TestT4CRecoverRemovesCorruptMetadata(t *testing.T) {
	invalidJSON := []byte("{")
	badSchema := t4cMetadataFor(t, t4cIdentityN(1), 1, "body")
	badSchema.Schema = "v2"
	badSchemaJSON, err := json.Marshal(badSchema)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	badIdentity := t4cMetadataFor(t, t4cIdentityN(1), 1, "body")
	badIdentity.Identity.VariantHashVersion = "v1"
	badIdentityJSON, err := json.Marshal(badIdentity)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	validJSON, err := json.Marshal(t4cMetadataFor(t, t4cIdentityN(1), 1, "body"))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	trailingJSON := append(append([]byte{}, validJSON...), []byte("{}")...)

	cases := []struct {
		name string
		raw  []byte
	}{
		{"invalid json", invalidJSON},
		{"trailing json", trailingJSON},
		{"unsupported schema", badSchemaJSON},
		{"unsupported identity", badIdentityJSON},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layout := newObjectLayout(t.TempDir())
			id := t4cIdentityN(1)
			paths := t4cObject(t, layout, id, 1, "body", nil)
			t4cWriteFile(t, paths.Metadata, tc.raw)

			st := t4cNewStore(layout, newStoreFS())
			if err := st.recover(context.Background()); err != nil {
				t.Fatalf("recover: %v", err)
			}
			t4cRequireCount(t, st, 0)
			t4cRequireMissing(t, paths.Metadata)
			t4cRequireMissing(t, paths.Body)
		})
	}
}

func TestT4CRecoverRemovesGenerationMismatch(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)

	metaPaths, err := layout.paths(id, 2)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cWriteMetadata(t, metaPaths.Metadata, t4cMetadataFor(t, id, 2, "hello"))
	bodyPaths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cWriteFile(t, bodyPaths.Body, []byte("hello"))

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 0)
	t4cRequireMissing(t, metaPaths.Metadata)
	t4cRequireMissing(t, bodyPaths.Body)
}

func TestT4CRecoverRemovesOrphanBody(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	paths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cWriteFile(t, paths.Body, []byte("orphan"))

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 0)
	t4cRequireMissing(t, paths.Body)
	if got := st.recoveryStats().RemovedBodies; got != 1 {
		t.Fatalf("removed bodies = %d, want 1", got)
	}
}

func TestT4CRecoverRemovesMetadataWithoutBody(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	paths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cWriteMetadata(t, paths.Metadata, t4cMetadataFor(t, id, 1, "hello"))

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 0)
	t4cRequireMissing(t, paths.Metadata)
	if got := st.recoveryStats().RemovedMetadata; got != 1 {
		t.Fatalf("removed metadata = %d, want 1", got)
	}
}

func TestT4CRecoverRemovesTempFiles(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	t4cWriteFile(t, filepath.Join(layout.tmpDir(), "leftover.body"), []byte("x"))
	t4cWriteFile(t, filepath.Join(layout.tmpDir(), "nested", "leftover.meta"), []byte("x"))

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 0)
	entries, err := os.ReadDir(layout.tmpDir())
	if err != nil {
		t.Fatalf("read tmp: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("tmp not empty: %v", entries)
	}
	if got := st.recoveryStats().RemovedTemp; got < 2 {
		t.Fatalf("removed temp = %d, want >= 2", got)
	}
}

func TestT4CRecoverRemovesOldGeneration(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	current := t4cObject(t, layout, id, 2, "new", nil)

	oldPaths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cWriteFile(t, oldPaths.Body, []byte("old"))

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 1)
	entry, ok := st.entry(id)
	if !ok || entry.Generation != 2 {
		t.Fatalf("entry = %+v ok=%v", entry, ok)
	}
	t4cRequireMissing(t, oldPaths.Body)
	if _, err := os.Stat(current.Body); err != nil {
		t.Fatalf("current body removed: %v", err)
	}
	if got := st.recoveryStats().RemovedBodies; got != 1 {
		t.Fatalf("removed bodies = %d, want 1", got)
	}
}

func TestT4CRecoverRemovesNonCanonicalMetadata(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	pathID := t4cIdentityN(1)
	otherID := t4cIdentityN(2)
	paths, err := layout.paths(pathID, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cWriteMetadata(t, paths.Metadata, t4cMetadataFor(t, otherID, 1, "body"))

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 0)
	t4cRequireMissing(t, paths.Metadata)
	if got := st.recoveryStats().RemovedMetadata; got != 1 {
		t.Fatalf("removed metadata = %d, want 1", got)
	}
}

func TestT4CRecoverRemovesJunkFiles(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	metaJunk := filepath.Join(layout.metadataRoot(), "junk.txt")
	bodyJunk := filepath.Join(layout.bodyRoot(), "junk.txt")
	t4cWriteFile(t, metaJunk, []byte("x"))
	t4cWriteFile(t, bodyJunk, []byte("x"))

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 0)
	t4cRequireMissing(t, metaJunk)
	t4cRequireMissing(t, bodyJunk)
}

func TestT4CRecoverRejectsSymlinkBody(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	paths := t4cObject(t, layout, id, 1, "hello", nil)

	target := filepath.Join(t.TempDir(), "target")
	t4cWriteFile(t, target, []byte("hello"))
	if err := os.Remove(paths.Body); err != nil {
		t.Fatalf("remove body: %v", err)
	}
	if err := os.Symlink(target, paths.Body); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 0)
	t4cRequireMissing(t, paths.Metadata)
	t4cRequireMissing(t, paths.Body)
}

func TestT4CRecoverCreatesPrivateDirs(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	dirs := map[string]string{
		"base":   layout.baseDir(),
		"meta":   layout.metadataRoot(),
		"bodies": layout.bodyRoot(),
		"tmp":    layout.tmpDir(),
		"trash":  layout.trashDir(),
	}
	for name, dir := range dirs {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("%s dir: %v", name, err)
		}
		if perm := info.Mode().Perm(); perm != 0o700 {
			t.Fatalf("%s mode = %o, want 700", name, perm)
		}
	}
}

func TestT4CRecoverRejectsSymlinkedRoot(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	if err := os.MkdirAll(layout.baseDir(), 0o700); err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	target := filepath.Join(t.TempDir(), "meta-target")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatalf("mkdir target: %v", err)
	}
	if err := os.Symlink(target, layout.metadataRoot()); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err == nil {
		t.Fatal("symlinked scan root must be rejected")
	}
	if st.ready() {
		t.Fatal("store must not be ready when a scan root is a symlink")
	}
}

func TestT4CRecoverFailsOnCleanupError(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	paths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cWriteFile(t, paths.Metadata, []byte("{"))

	fs := newStoreFS()
	origRemoveAll := fs.removeAll
	fs.removeAll = func(path string) error {
		if filepath.Clean(path) == filepath.Clean(paths.Metadata) {
			return errT4CInjected
		}
		return origRemoveAll(path)
	}

	st := t4cNewStore(layout, fs)
	if err := st.recover(context.Background()); !errors.Is(err, errT4CInjected) {
		t.Fatalf("recover error = %v", err)
	}
	if st.ready() {
		t.Fatal("store must not be ready when cleanup fails")
	}
	t4cRequireCount(t, st, 0)
}

func TestT4CRecoverRejectsUnknownMetadataFields(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	paths := t4cObject(t, layout, id, 1, "hello", nil)

	raw, err := json.Marshal(t4cMetadataFor(t, id, 1, "hello"))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	object["raw_url"] = json.RawMessage(`"https://secret.example/"`)
	raw, err = json.Marshal(object)
	if err != nil {
		t.Fatalf("marshal object: %v", err)
	}
	t4cWriteFile(t, paths.Metadata, raw)

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 0)
	t4cRequireMissing(t, paths.Metadata)
	t4cRequireMissing(t, paths.Body)
}

func TestT4CRecoverRejectsDeepDirectory(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	deep := layout.metadataRoot()
	for i := 0; i <= maxRecoveryDepth; i++ {
		deep = filepath.Join(deep, "d")
	}
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatalf("mkdir deep: %v", err)
	}

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); !errors.Is(err, errRecoveryDepthExceeded) {
		t.Fatalf("recover error = %v", err)
	}
	if st.ready() {
		t.Fatal("store must not be ready after a depth limit error")
	}
}

func TestT4CRecoverClearsTrash(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	old := filepath.Join(layout.trashDir(), "old.tmp")
	t4cWriteFile(t, old, []byte("x"))

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireMissing(t, old)
	if got := st.recoveryStats().RemovedTrash; got != 1 {
		t.Fatalf("removed trash = %d, want 1", got)
	}
}

func TestT4CRecoverRejectsOversizedMetadata(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	paths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cWriteFile(t, paths.Metadata, []byte(strings.Repeat("x", maxRecoveryMetadataBytes+1)))

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 0)
	t4cRequireMissing(t, paths.Metadata)
}

func TestT4CRecoverFailsOnBodyReadError(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)
	paths := t4cObject(t, layout, id, 1, "hello", nil)

	fs := newStoreFS()
	origOpen := fs.open
	fs.open = func(path string) (io.ReadCloser, error) {
		if path == paths.Body {
			return nil, errT4CInjected
		}
		return origOpen(path)
	}

	st := t4cNewStore(layout, fs)
	if err := st.recover(context.Background()); !errors.Is(err, errT4CInjected) {
		t.Fatalf("recover error = %v", err)
	}
	if st.ready() {
		t.Fatal("store must not be ready after a body read error")
	}
	t4cRequireCount(t, st, 0)
}
