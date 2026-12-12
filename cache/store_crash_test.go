package cache

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// t4fControl commits one valid control object and returns its identity. The
// store is then discarded to model a process crash.
func t4fControl(t *testing.T, layout objectLayout) objectIdentity {
	t.Helper()
	id := t4cIdentityN(90)
	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("control recover: %v", err)
	}
	t4dCommit(t, st, id, "control")
	return id
}

func t4fWriteFinalBody(t *testing.T, layout objectLayout, id objectIdentity, generation uint64, body string) {
	t.Helper()
	paths, err := layout.paths(id, generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cWriteFile(t, paths.Body, []byte(body))
}

func t4fWriteTemp(t *testing.T, layout objectLayout, kind, name, body string) {
	t.Helper()
	var (
		path string
		err  error
	)
	switch kind {
	case "body":
		path, err = layout.tempBodyPath(name)
	case "meta":
		path, err = layout.tempMetadataPath(name)
	default:
		t.Fatalf("unknown temp kind %q", kind)
	}
	if err != nil {
		t.Fatalf("temp path: %v", err)
	}
	t4cWriteFile(t, path, []byte(body))
}

func t4fWriteTrash(t *testing.T, layout objectLayout, name, body string) {
	t.Helper()
	path, err := layout.trashPath(name)
	if err != nil {
		t.Fatalf("trash path: %v", err)
	}
	t4cWriteFile(t, path, []byte(body))
}

func t4fRequireDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("dir %s not empty: %v", dir, entries)
	}
}

// TestT4FCrashInjectionRecovery maps the frozen crash points
// (docs/review/t4-test-matrix.md section 3) to the on-disk state a crash would
// leave and proves recovery never registers a half-product.
func TestT4FCrashInjectionRecovery(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(t *testing.T, layout objectLayout, victim objectIdentity)
		wantHit bool
	}{
		{
			name: "body_temp_created",
			setup: func(t *testing.T, l objectLayout, _ objectIdentity) {
				t4fWriteTemp(t, l, "body", "body-crash1", "")
			},
		},
		{
			name: "body_write_partial",
			setup: func(t *testing.T, l objectLayout, _ objectIdentity) {
				t4fWriteTemp(t, l, "body", "body-crash2", "hel")
			},
		},
		{
			name: "body_written_not_synced",
			setup: func(t *testing.T, l objectLayout, _ objectIdentity) {
				t4fWriteTemp(t, l, "body", "body-crash3", "hello")
			},
		},
		{
			name: "body_synced",
			setup: func(t *testing.T, l objectLayout, _ objectIdentity) {
				t4fWriteTemp(t, l, "body", "body-crash4", "hello")
			},
		},
		{
			name: "body_renamed_orphan",
			setup: func(t *testing.T, l objectLayout, v objectIdentity) {
				t4fWriteFinalBody(t, l, v, 1, "hello")
			},
		},
		{
			name: "metadata_temp_created",
			setup: func(t *testing.T, l objectLayout, v objectIdentity) {
				t4fWriteFinalBody(t, l, v, 1, "hello")
				t4fWriteTemp(t, l, "meta", "meta-crash6", "")
			},
		},
		{
			name: "metadata_write_partial",
			setup: func(t *testing.T, l objectLayout, v objectIdentity) {
				t4fWriteFinalBody(t, l, v, 1, "hello")
				t4fWriteTemp(t, l, "meta", "meta-crash7", `{"schema":"v1"`)
			},
		},
		{
			name: "metadata_synced",
			setup: func(t *testing.T, l objectLayout, v objectIdentity) {
				t4fWriteFinalBody(t, l, v, 1, "hello")
				t4fWriteTemp(t, l, "meta", "meta-crash8", "complete")
			},
		},
		{
			name: "metadata_renamed",
			setup: func(t *testing.T, l objectLayout, v objectIdentity) {
				t4cObject(t, l, v, 1, "hello", nil)
			},
			wantHit: true,
		},
		{
			name: "before_index_update",
			setup: func(t *testing.T, l objectLayout, v objectIdentity) {
				t4cObject(t, l, v, 1, "hello", nil)
			},
			wantHit: true,
		},
		{
			name: "after_index_update",
			setup: func(t *testing.T, l objectLayout, v objectIdentity) {
				t4cObject(t, l, v, 1, "hello", nil)
			},
			wantHit: true,
		},
		{
			name: "trash_renamed",
			setup: func(t *testing.T, l objectLayout, _ objectIdentity) {
				t4fWriteTrash(t, l, "evicted-crash12.trash", "hello")
			},
		},
		{
			name: "trash_deleting",
			setup: func(t *testing.T, l objectLayout, _ objectIdentity) {
				t4fWriteTrash(t, l, "evicted-crash13.trash", "hel")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layout := newObjectLayout(t.TempDir())
			control := t4fControl(t, layout)
			victim := t4cIdentityN(200)
			tc.setup(t, layout, victim)

			st := t4cNewStore(layout, newStoreFS())
			if err := st.recover(context.Background()); err != nil {
				t.Fatalf("recover: %v", err)
			}
			want := 1
			if tc.wantHit {
				want = 2
			}
			t4cRequireCount(t, st, want)
			if _, ok := st.entry(control); !ok {
				t.Fatal("control object lost after crash recovery")
			}
			if _, ok := st.entry(victim); ok != tc.wantHit {
				t.Fatalf("victim registered = %v, want %v", ok, tc.wantHit)
			}
			if !tc.wantHit {
				if _, err := st.openObject(context.Background(), victim); !errors.Is(err, errObjectNotFound) {
					t.Fatalf("victim open error = %v, want not found", err)
				}
			}
			t4fRequireDirEmpty(t, layout.tmpDir())
			t4fRequireDirEmpty(t, layout.trashDir())

			// Recovery must be idempotent: a second start sees the same index.
			st2 := t4cNewStore(layout, newStoreFS())
			if err := st2.recover(context.Background()); err != nil {
				t.Fatalf("second recover: %v", err)
			}
			t4cRequireCount(t, st2, want)
		})
	}
}

// TestT4FCrashBeforeOldGenerationCleanup keeps both generations on disk, as a
// crash before the old-body cleanup would. Recovery must keep the newest and
// only then remove the old body.
func TestT4FCrashBeforeOldGenerationCleanup(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(70)
	t4cObject(t, layout, id, 1, "old-body", nil)
	t4cObject(t, layout, id, 2, "new-body", nil)

	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4cRequireCount(t, st, 1)
	entry, ok := st.entry(id)
	if !ok || entry.Generation != 2 || entry.BodyLength != int64(len("new-body")) {
		t.Fatalf("entry = %+v ok=%v", entry, ok)
	}
	oldPaths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cRequireMissing(t, oldPaths.Body)

	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open newest: %v", err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read newest: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if string(got) != "new-body" {
		t.Fatalf("body = %q", got)
	}
}

// TestT4FCrashRecoveryFailureKeepsStoreDisabled proves a failed recovery leaves
// the store not ready (LIFE-002) while an intact object survives a later restart.
func TestT4FCrashRecoveryFailureKeepsStoreDisabled(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	control := t4fControl(t, layout)
	t4fWriteTemp(t, layout, "body", "body-stuck", "hello")

	fs := newStoreFS()
	fs.removeAll = func(path string) error {
		if strings.Contains(path, "body-stuck") {
			return errT4CInjected
		}
		return os.RemoveAll(path)
	}
	st := newStore(layout, fs, func() time.Time { return t4cNow })
	if err := st.recover(context.Background()); err == nil {
		t.Fatal("recover must fail when temp cleanup fails")
	}
	if st.ready() {
		t.Fatal("store must not be ready after a failed recover")
	}
	if st.recoveryError() == nil {
		t.Fatal("recovery error must be recorded")
	}
	t4cRequireCount(t, st, 0)

	st2 := t4cNewStore(layout, newStoreFS())
	if err := st2.recover(context.Background()); err != nil {
		t.Fatalf("recover after fix: %v", err)
	}
	if !st2.ready() {
		t.Fatal("store must be ready after a successful restart")
	}
	if _, ok := st2.entry(control); !ok {
		t.Fatal("control object missing after restart")
	}
}

// TestT4FConcurrentWorkThenRecover exercises concurrent commit/open/invalidate,
// then recovers into a fresh store. Run under -race it covers T4-043.
func TestT4FConcurrentWorkThenRecover(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}

	const workers = 6
	metas := make([]storedMetadata, workers)
	for i := 0; i < workers; i++ {
		metas[i] = t4dMetadata(t, t4cIdentityN(byte(i+1)), "body")
	}

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			id := t4cIdentityN(byte(n + 1))
			ctx := context.Background()
			lease, err := st.acquireWrite(ctx, id)
			if err != nil {
				return
			}
			_, _ = st.commitObject(ctx, lease, metas[n], strings.NewReader("body"), 1024, durabilityNone)
			lease.release()
			if reader, err := st.openObject(ctx, id); err == nil {
				_, _ = io.Copy(io.Discard, reader)
				_ = reader.Close()
			}
			_ = st.invalidate(ctx, id)
		}(i)
	}
	wg.Wait()

	// Crash: drop the running store and rebuild from disk.
	st2 := t4cNewStore(layout, newStoreFS())
	if err := st2.recover(context.Background()); err != nil {
		t.Fatalf("recover after crash: %v", err)
	}
	for _, entry := range st2.index.snapshot() {
		reader, err := st2.openObject(context.Background(), entry.Identity)
		if err != nil {
			t.Fatalf("registered object unreadable: %v", err)
		}
		_, _ = io.Copy(io.Discard, reader)
		_ = reader.Close()
	}
	t4fRequireDirEmpty(t, layout.tmpDir())
	t4fRequireDirEmpty(t, layout.trashDir())
}
