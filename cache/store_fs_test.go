package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

var errT4BInjected = errors.New("t4b injected failure")

func t4bMetadata(t *testing.T, id objectIdentity, generation uint64) storedMetadata {
	t.Helper()
	m := t4aValidMetadata(t)
	m.Identity = id
	m.Generation = generation
	m.Revision = 1
	return m
}

func t4bPaths(t *testing.T, layout objectLayout, id objectIdentity, generation uint64) objectPaths {
	t.Helper()
	paths, err := layout.paths(id, generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	return paths
}

func t4bRequireNoFinal(t *testing.T, layout objectLayout, id objectIdentity, generation uint64) {
	t.Helper()
	paths := t4bPaths(t, layout, id, generation)
	for name, path := range map[string]string{"body": paths.Body, "metadata": paths.Metadata} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s must not exist: %s (err=%v)", name, path, err)
		}
	}
}

func t4bRequireEmptyTmp(t *testing.T, layout objectLayout) {
	t.Helper()
	entries, err := os.ReadDir(layout.tmpDir())
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		t.Fatalf("read tmp dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("tmp dir not empty: %v", entries)
	}
}

func TestT4BPublishNone(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	fs := newStoreFS()
	bodySyncs, dirSyncs := 0, 0
	origCreate := fs.createTemp
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		f, err := origCreate(dir, pattern)
		if err != nil {
			return nil, err
		}
		return &t4bCountingFile{storeFile: f, syncs: &bodySyncs}, nil
	}
	fs.syncDir = func(string) error { dirSyncs++; return nil }

	pub, err := publishObject(context.Background(), fs, layout, t4bMetadata(t, id, 1),
		strings.NewReader("hello"), 1024, durabilityNone)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if bodySyncs != 0 || dirSyncs != 0 {
		t.Fatalf("none mode must not fsync: file=%d dir=%d", bodySyncs, dirSyncs)
	}

	gotBody, err := os.ReadFile(pub.BodyPath)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(gotBody) != "hello" || pub.BodyLength != 5 {
		t.Fatalf("body=%q length=%d", gotBody, pub.BodyLength)
	}
	wantSum := sha256.Sum256([]byte("hello"))
	if pub.BodySHA256 != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("hash=%s", pub.BodySHA256)
	}

	rawMeta, err := os.ReadFile(pub.MetadataPath)
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	var meta storedMetadata
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	if err := meta.validate(1024); err != nil {
		t.Fatalf("metadata invalid: %v", err)
	}
	if meta.BodyLength != 5 || meta.BodySHA256 != pub.BodySHA256 {
		t.Fatalf("metadata body mismatch: %+v", meta)
	}
	t4bRequireEmptyTmp(t, layout)
}

func TestT4BPublishSync(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	fs := newStoreFS()
	fileSyncs, dirSyncs := 0, 0
	origCreate := fs.createTemp
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		f, err := origCreate(dir, pattern)
		if err != nil {
			return nil, err
		}
		return &t4bCountingFile{storeFile: f, syncs: &fileSyncs}, nil
	}
	origSyncDir := fs.syncDir
	fs.syncDir = func(path string) error {
		dirSyncs++
		return origSyncDir(path)
	}

	if _, err := publishObject(context.Background(), fs, layout, t4bMetadata(t, id, 1),
		strings.NewReader("hello"), 1024, durabilitySync); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if fileSyncs != 2 {
		t.Fatalf("file syncs=%d, want 2 (body+metadata)", fileSyncs)
	}
	if dirSyncs != 2 {
		t.Fatalf("dir syncs=%d, want 2 (body+metadata)", dirSyncs)
	}
	t4bRequireEmptyTmp(t, layout)
}

func TestT4BPublishEmptyBody(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	pub, err := publishObject(context.Background(), newStoreFS(), layout, t4bMetadata(t, id, 1),
		strings.NewReader(""), 1024, durabilityNone)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	wantSum := sha256.Sum256(nil)
	if pub.BodyLength != 0 || pub.BodySHA256 != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("empty body: length=%d hash=%s", pub.BodyLength, pub.BodySHA256)
	}
}

func TestT4BPublishTooLarge(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	_, err := publishObject(context.Background(), newStoreFS(), layout, t4bMetadata(t, id, 1),
		strings.NewReader("hello"), 4, durabilityNone)
	if !errors.Is(err, errPublishObjectTooLarge) {
		t.Fatalf("error = %v, want too large", err)
	}
	t4bRequireNoFinal(t, layout, id, 1)
	t4bRequireEmptyTmp(t, layout)
}

func TestT4BPublishBodyReadError(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	_, err := publishObject(context.Background(), newStoreFS(), layout, t4bMetadata(t, id, 1),
		&t4bErrorReader{data: []byte("abc"), err: errT4BInjected}, 1024, durabilityNone)
	if !errors.Is(err, errT4BInjected) {
		t.Fatalf("error = %v", err)
	}
	t4bRequireNoFinal(t, layout, id, 1)
	t4bRequireEmptyTmp(t, layout)
}

func TestT4BPublishBodyWriteError(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	fs := newStoreFS()
	origCreate := fs.createTemp
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		f, err := origCreate(dir, pattern)
		if err != nil {
			return nil, err
		}
		return &t4bFaultFile{storeFile: f, failAfter: 0}, nil
	}
	_, err := publishObject(context.Background(), fs, layout, t4bMetadata(t, id, 1),
		strings.NewReader("hello"), 1024, durabilityNone)
	if !errors.Is(err, errT4BInjected) {
		t.Fatalf("error = %v", err)
	}
	t4bRequireNoFinal(t, layout, id, 1)
	t4bRequireEmptyTmp(t, layout)
}

func TestT4BPublishBodyRenameError(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	fs := newStoreFS()
	fs.rename = func(string, string) error { return errT4BInjected }
	_, err := publishObject(context.Background(), fs, layout, t4bMetadata(t, id, 1),
		strings.NewReader("hello"), 1024, durabilityNone)
	if !errors.Is(err, errT4BInjected) {
		t.Fatalf("error = %v", err)
	}
	t4bRequireNoFinal(t, layout, id, 1)
	t4bRequireEmptyTmp(t, layout)
}

func TestT4BPublishMetadataCreateError(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	fs := newStoreFS()
	calls := 0
	origCreate := fs.createTemp
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		calls++
		if calls == 2 {
			return nil, errT4BInjected
		}
		return origCreate(dir, pattern)
	}
	_, err := publishObject(context.Background(), fs, layout, t4bMetadata(t, id, 1),
		strings.NewReader("hello"), 1024, durabilityNone)
	if !errors.Is(err, errT4BInjected) {
		t.Fatalf("error = %v", err)
	}
	t4bRequireNoFinal(t, layout, id, 1)
	t4bRequireEmptyTmp(t, layout)
}

func TestT4BPublishMetadataWriteError(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	fs := newStoreFS()
	calls := 0
	origCreate := fs.createTemp
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		calls++
		f, err := origCreate(dir, pattern)
		if err != nil {
			return nil, err
		}
		if calls == 2 {
			return &t4bFaultFile{storeFile: f, failAfter: 0}, nil
		}
		return f, nil
	}
	_, err := publishObject(context.Background(), fs, layout, t4bMetadata(t, id, 1),
		strings.NewReader("hello"), 1024, durabilityNone)
	if !errors.Is(err, errT4BInjected) {
		t.Fatalf("error = %v", err)
	}
	t4bRequireNoFinal(t, layout, id, 1)
	t4bRequireEmptyTmp(t, layout)
}

func TestT4BPublishInvalidMetadata(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	meta := t4bMetadata(t, id, 1)
	meta.Status = 201
	_, err := publishObject(context.Background(), newStoreFS(), layout, meta,
		strings.NewReader("hello"), 1024, durabilityNone)
	if err == nil {
		t.Fatal("invalid metadata must be rejected")
	}
	t4bRequireNoFinal(t, layout, id, 1)
	t4bRequireEmptyTmp(t, layout)
}

func TestT4BPublishMetadataRenameKeepsOldMetadata(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	paths := t4bPaths(t, layout, id, 1)
	if err := os.MkdirAll(layout.tmpDir(), 0o755); err != nil {
		t.Fatalf("mkdir tmp: %v", err)
	}
	if err := os.MkdirAll(t4bMetadataDir(t, layout, id), 0o755); err != nil {
		t.Fatalf("mkdir meta: %v", err)
	}
	if err := os.WriteFile(paths.Metadata, []byte("old-metadata"), 0o644); err != nil {
		t.Fatalf("write old metadata: %v", err)
	}

	fs := newStoreFS()
	calls := 0
	origRename := fs.rename
	fs.rename = func(old, new string) error {
		calls++
		if calls == 2 {
			return errT4BInjected
		}
		return origRename(old, new)
	}
	_, err := publishObject(context.Background(), fs, layout, t4bMetadata(t, id, 1),
		strings.NewReader("hello"), 1024, durabilityNone)
	if !errors.Is(err, errT4BInjected) {
		t.Fatalf("error = %v", err)
	}
	raw, err := os.ReadFile(paths.Metadata)
	if err != nil {
		t.Fatalf("read old metadata: %v", err)
	}
	if string(raw) != "old-metadata" {
		t.Fatalf("old metadata changed: %q", raw)
	}
	if _, err := os.Stat(paths.Body); !os.IsNotExist(err) {
		t.Fatalf("new body must be removed, err=%v", err)
	}
	t4bRequireEmptyTmp(t, layout)
}

func TestT4BPublishSyncDirError(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	fs := newStoreFS()
	fs.syncDir = func(string) error { return errT4BInjected }
	_, err := publishObject(context.Background(), fs, layout, t4bMetadata(t, id, 1),
		strings.NewReader("hello"), 1024, durabilitySync)
	if !errors.Is(err, errT4BInjected) {
		t.Fatalf("error = %v", err)
	}
	t4bRequireNoFinal(t, layout, id, 1)
	t4bRequireEmptyTmp(t, layout)
}

func TestT4BPublishCanceled(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := publishObject(ctx, newStoreFS(), layout, t4bMetadata(t, id, 1),
		strings.NewReader("hello"), 1024, durabilityNone)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
	t4bRequireNoFinal(t, layout, id, 1)
}

func TestT4BPublishInvalidInputs(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4aIdentity()
	meta := t4bMetadata(t, id, 1)
	if _, err := publishObject(context.Background(), newStoreFS(), layout, meta, nil, 1024, durabilityNone); !errors.Is(err, errPublishInvalid) {
		t.Fatalf("nil body error = %v", err)
	}
	if _, err := publishObject(context.Background(), newStoreFS(), layout, meta, strings.NewReader("x"), 1024, "bad"); !errors.Is(err, errPublishInvalid) {
		t.Fatalf("bad durability error = %v", err)
	}
	if _, err := publishObject(context.Background(), storeFS{}, layout, meta, strings.NewReader("x"), 1024, durabilityNone); !errors.Is(err, errStoreFSInvalid) {
		t.Fatalf("bad fs error = %v", err)
	}
	badMeta := meta
	badMeta.Identity.BaseKeyVersion = "v1"
	if _, err := publishObject(context.Background(), newStoreFS(), layout, badMeta, strings.NewReader("x"), 1024, durabilityNone); err == nil {
		t.Fatal("v1 identity must be rejected")
	}
}

type t4bCountingFile struct {
	storeFile
	syncs *int
}

func (f *t4bCountingFile) Sync() error {
	*f.syncs++
	return f.storeFile.Sync()
}

type t4bFaultFile struct {
	storeFile
	failAfter int
	written   int
}

func (f *t4bFaultFile) Write(p []byte) (int, error) {
	if f.written+len(p) > f.failAfter {
		return 0, errT4BInjected
	}
	n, err := f.storeFile.Write(p)
	f.written += n
	return n, err
}

type t4bErrorReader struct {
	data []byte
	err  error
}

func (r *t4bErrorReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	return 0, r.err
}

func t4bMetadataDir(t *testing.T, layout objectLayout, id objectIdentity) string {
	t.Helper()
	dir, err := layout.metadataDir(id)
	if err != nil {
		t.Fatalf("metadataDir: %v", err)
	}
	return dir
}
