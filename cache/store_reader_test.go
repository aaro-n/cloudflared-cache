package cache

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"testing"
)

func TestT4DOpenEvictWaitsForClose(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)
	published := t4dCommit(t, st, id, "hello")

	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := st.evict(context.Background(), id); err != nil {
		t.Fatalf("evict: %v", err)
	}
	if got := st.objectCount(); got != 0 {
		t.Fatalf("index count = %d", got)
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

func TestT4DDoubleCloseReleasesOnce(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)
	published := t4dCommit(t, st, id, "hello")

	first, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	second, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	if err := st.evict(context.Background(), id); err != nil {
		t.Fatalf("evict: %v", err)
	}

	if err := first.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if _, err := os.Stat(published.BodyPath); err != nil {
		t.Fatalf("body must remain while one reader is active: %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("last close: %v", err)
	}
	t4dRequireMissing(t, published.BodyPath)
}

func TestT4DReadErrorReleasesLease(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(1)

	var published publishedObject
	fs := newStoreFS()
	origOpen := fs.open
	fake := &t4dFakeReader{err: errT4DInjected}
	fs.open = func(path string) (storeReadFile, error) {
		if published.BodyPath != "" && path == published.BodyPath {
			return &t4dFakeReaderWithStat{reader: fake, path: path}, nil
		}
		return origOpen(path)
	}

	st := t4cNewStore(layout, fs)
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	published = t4dCommit(t, st, id, "hello")

	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := st.evict(context.Background(), id); err != nil {
		t.Fatalf("evict: %v", err)
	}
	if _, err := reader.Read(make([]byte, 1)); !errors.Is(err, errT4DInjected) {
		t.Fatalf("read error = %v", err)
	}
	if !fake.closed {
		t.Fatal("fake reader not closed")
	}
	t4dRequireMissing(t, published.BodyPath)
}

func TestT4DConcurrentOpenEvictRace(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)
	published := t4dCommit(t, st, id, "concurrent")

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 40; j++ {
				reader, err := st.openObject(context.Background(), id)
				if err != nil {
					if !errors.Is(err, errObjectNotFound) {
						t.Errorf("open: %v", err)
					}
					continue
				}
				_, _ = io.Copy(io.Discard, reader)
				_ = reader.Close()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := st.evict(context.Background(), id); err != nil {
			t.Errorf("evict: %v", err)
		}
	}()
	wg.Wait()

	if got := st.objectCount(); got != 0 {
		t.Fatalf("index count = %d", got)
	}
	t4dRequireMissing(t, published.BodyPath)
}

type t4dFakeReader struct {
	err    error
	closed bool
}

func (r *t4dFakeReader) Read([]byte) (int, error) {
	return 0, r.err
}

func (r *t4dFakeReader) Close() error {
	r.closed = true
	return nil
}

// t4dFakeReaderWithStat keeps the injected read error while providing a real
// fstat from the opened path, which the F8 length check requires.
type t4dFakeReaderWithStat struct {
	reader *t4dFakeReader
	path   string
}

func (r *t4dFakeReaderWithStat) Read(p []byte) (int, error) { return r.reader.Read(p) }
func (r *t4dFakeReaderWithStat) Close() error               { return r.reader.Close() }
func (r *t4dFakeReaderWithStat) Stat() (os.FileInfo, error) { return os.Stat(r.path) }
