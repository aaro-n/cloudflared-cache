package cache

// F8: opening a HIT object must verify the body length through the opened file
// handle. Size mismatch is corrupt (invalidate later); Stat failure is a
// separate class and must not delete the object unless it is fs.ErrNotExist.
// Every failure path must close the file and release the read reference.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"testing"
)

type f8GenerationError interface {
	error
	Generation() uint64
	Invalidate() bool
}

type f8StatReadFile struct {
	storeReadFile
	err error
}

func (f f8StatReadFile) Stat() (os.FileInfo, error) { return nil, f.err }

func f8RequireNoReadRefs(t *testing.T, st *store, id objectIdentity) {
	t.Helper()
	st.mu.RLock()
	refs := st.readRefs[indexKeyFor(id)]
	st.mu.RUnlock()
	if len(refs) != 0 {
		t.Fatalf("read refs left after failed open: %v", refs)
	}
}

func TestF8OpenExactLength(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)
	published := t4dCommit(t, st, id, "hello")

	reader, entry, err := st.openObjectEntry(context.Background(), id)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if entry.Generation != published.Generation || entry.BodyLength != 5 {
		t.Fatalf("entry = %+v", entry)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}

func TestF8OpenShortBodyIsSizeMismatch(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)
	published := t4dCommit(t, st, id, "hello")
	if err := os.Truncate(published.BodyPath, 2); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	_, entry, err := st.openObjectEntry(context.Background(), id)
	if !errors.Is(err, errObjectSizeMismatch) {
		t.Fatalf("err = %v, want errObjectSizeMismatch", err)
	}
	var ge f8GenerationError
	if !errors.As(err, &ge) {
		t.Fatalf("error must carry generation: %v", err)
	}
	if ge.Generation() != published.Generation {
		t.Fatalf("generation = %d, want %d", ge.Generation(), published.Generation)
	}
	if !ge.Invalidate() {
		t.Fatal("size mismatch must request invalidation")
	}
	if entry.Generation != published.Generation {
		t.Fatalf("returned entry generation = %d", entry.Generation)
	}
	f8RequireNoReadRefs(t, st, id)
	if _, ok := st.entry(id); !ok {
		t.Fatal("open must not delete the object")
	}
}

func TestF8OpenLongBodyIsSizeMismatch(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)
	published := t4dCommit(t, st, id, "hello")
	f, err := os.OpenFile(published.BodyPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open body: %v", err)
	}
	if _, err := f.WriteString("x"); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close body: %v", err)
	}

	_, _, err = st.openObjectEntry(context.Background(), id)
	if !errors.Is(err, errObjectSizeMismatch) {
		t.Fatalf("err = %v, want errObjectSizeMismatch", err)
	}
	f8RequireNoReadRefs(t, st, id)
}

func TestF8OpenStatFailureClassification(t *testing.T) {
	cases := []struct {
		name       string
		statErr    error
		invalidate bool
	}{
		{"permission", fs.ErrPermission, false},
		{"io", errors.New("injected stat failure"), false},
		{"not_exist", fs.ErrNotExist, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layout := newObjectLayout(t.TempDir())
			st := t4dRecovered(t, layout)
			id := t4cIdentityN(1)
			published := t4dCommit(t, st, id, "hello")

			origOpen := st.fs.open
			st.fs.open = func(path string) (storeReadFile, error) {
				f, err := origOpen(path)
				if err != nil {
					return nil, err
				}
				return f8StatReadFile{storeReadFile: f, err: tc.statErr}, nil
			}
			defer func() { st.fs.open = origOpen }()

			_, entry, err := st.openObjectEntry(context.Background(), id)
			if !errors.Is(err, errObjectStatFailed) {
				t.Fatalf("err = %v, want errObjectStatFailed", err)
			}
			var ge f8GenerationError
			if !errors.As(err, &ge) {
				t.Fatalf("error must carry generation: %v", err)
			}
			if ge.Generation() != published.Generation {
				t.Fatalf("generation = %d, want %d", ge.Generation(), published.Generation)
			}
			if ge.Invalidate() != tc.invalidate {
				t.Fatalf("invalidate = %v, want %v", ge.Invalidate(), tc.invalidate)
			}
			if entry.Generation != published.Generation {
				t.Fatalf("returned entry generation = %d", entry.Generation)
			}
			f8RequireNoReadRefs(t, st, id)
			if _, ok := st.entry(id); !ok {
				t.Fatal("stat failure must not delete the object")
			}
		})
	}
}
