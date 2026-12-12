package cache

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

// t4fBlockingReader signals when the body read starts and then blocks until
// release is closed.
type t4fBlockingReader struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
	data    []byte
}

func (r *t4fBlockingReader) Read(p []byte) (int, error) {
	r.once.Do(func() { close(r.started) })
	<-r.release
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func t4fClosing(st *store) bool {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.closing || st.closed
}

// TestT4FShutdownDrainsWriterThenClose proves shutdown rejects new work, waits
// for an in-flight writer, then disables the store (T4-048 / LIFE-003).
func TestT4FShutdownDrainsWriterThenClose(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	id := t4cIdentityN(1)
	meta := t4dMetadata(t, id, "hello")
	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire write: %v", err)
	}

	reader := &t4fBlockingReader{started: make(chan struct{}), release: make(chan struct{}), data: []byte("hello")}
	commitErr := make(chan error, 1)
	go func() {
		_, err := st.commitObject(context.Background(), lease, meta, reader, 1024, durabilityNone)
		commitErr <- err
	}()
	<-reader.started

	shutdownErr := make(chan error, 1)
	go func() { shutdownErr <- st.shutdown(context.Background()) }()

	deadline := time.After(2 * time.Second)
	for !t4fClosing(st) {
		select {
		case <-deadline:
			t.Fatal("shutdown did not start")
		case <-time.After(time.Millisecond):
		}
	}
	// Shutdown must not complete while the writer is still active.
	select {
	case err := <-shutdownErr:
		t.Fatalf("shutdown returned before writer drained: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	close(reader.release)
	if err := <-commitErr; err != nil {
		t.Fatalf("commit: %v", err)
	}
	lease.release()
	if err := <-shutdownErr; err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	if st.ready() {
		t.Fatal("store must not be ready after shutdown")
	}
	if _, err := st.acquireWrite(context.Background(), t4cIdentityN(2)); !errors.Is(err, errStoreClosed) {
		t.Fatalf("acquire after shutdown = %v", err)
	}
	if _, err := st.openObject(context.Background(), id); !errors.Is(err, errStoreClosed) {
		t.Fatalf("open after shutdown = %v", err)
	}
	t4fRequireDirEmpty(t, layout.tmpDir())
}

// TestT4FShutdownBoundedTimeout proves a stuck writer cannot block shutdown
// forever; the store is still disabled and the writer rolls back.
func TestT4FShutdownBoundedTimeout(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	id := t4cIdentityN(1)
	meta := t4dMetadata(t, id, "hello")
	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire write: %v", err)
	}

	reader := &t4fBlockingReader{started: make(chan struct{}), release: make(chan struct{}), data: []byte("hello")}
	commitErr := make(chan error, 1)
	go func() {
		_, err := st.commitObject(context.Background(), lease, meta, reader, 1024, durabilityNone)
		commitErr <- err
	}()
	<-reader.started

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := st.shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown error = %v, want deadline exceeded", err)
	}
	if st.ready() {
		t.Fatal("store must not be ready after a bounded shutdown")
	}

	close(reader.release)
	if err := <-commitErr; !errors.Is(err, errStoreNotReady) {
		t.Fatalf("commit after shutdown = %v, want not ready", err)
	}
	lease.release()
}

// TestT4FShutdownCleansTemporaryFiles proves shutdown clears tmp files and is
// idempotent, so a restart has no half-product to trip on.
func TestT4FShutdownCleansTemporaryFiles(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	t4fWriteTemp(t, layout, "body", "body-left", "hello")
	t4fWriteTemp(t, layout, "meta", "meta-left", "meta")

	if err := st.shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	t4fRequireDirEmpty(t, layout.tmpDir())
	if st.ready() {
		t.Fatal("store must not be ready after shutdown")
	}
	if err := st.shutdown(context.Background()); err != nil {
		t.Fatalf("idempotent shutdown: %v", err)
	}
}

// TestT4FShutdownThenRecover proves a clean shutdown is restartable: the store
// can be recovered again and serves the same objects.
func TestT4FShutdownThenRecover(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4cNewStore(layout, newStoreFS())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	id := t4cIdentityN(5)
	t4dCommit(t, st, id, "hello")

	if err := st.shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover after shutdown: %v", err)
	}
	if !st.ready() {
		t.Fatal("store must be ready after restart")
	}
	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open after restart: %v", err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read after restart: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("body = %q", got)
	}
}
