package cache

// CC-02: bounded shutdown and cancellable store coordination. Recover and
// maintenance gates are context-aware, reader release no longer runs full
// maintenance, and no in-flight helper mutates state after the store closes.

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"
)

func cc02HoldGate(t *testing.T, gate chan struct{}, name string) func() {
	t.Helper()
	select {
	case gate <- struct{}{}:
	default:
		t.Fatalf("%s gate unexpectedly busy", name)
	}
	var once sync.Once
	return func() {
		once.Do(func() { <-gate })
	}
}

func TestCC02ShutdownBoundedWhenMaintainGateBusy(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	release := cc02HoldGate(t, st.maintainGate, "maintain")
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := st.shutdown(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("shutdown took %v, want bounded", elapsed)
	}
	if st.ready() {
		t.Fatal("store must not be ready after bounded shutdown")
	}
	if _, err := st.acquireWrite(context.Background(), cc01Identity(20)); !errors.Is(err, errStoreClosed) {
		t.Fatalf("acquire after bounded shutdown = %v, want errStoreClosed", err)
	}
}

func TestCC02EngineCloseBoundedWhenMaintainGateBusy(t *testing.T) {
	cfg := t5LifecycleConfig(t.TempDir())
	eng := t5LifecycleEngine(t, cfg)
	if err := eng.Open(context.Background()); err != nil {
		t.Fatalf("open: %v", err)
	}
	st := eng.currentStore()
	release := cc02HoldGate(t, st.maintainGate, "maintain")
	defer release()

	start := time.Now()
	err := CloseBounded(context.Background(), eng, 30*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CloseBounded = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("CloseBounded took %v, want bounded", elapsed)
	}
	if eng.StoreReady() {
		t.Fatal("engine must not report a ready store after close")
	}
	if eng.currentStore() != nil {
		t.Fatal("engine must detach the store immediately when closing")
	}
}

func TestCC02ShutdownBoundedWhenRecoverGateBusy(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	release := cc02HoldGate(t, st.recoverGate, "recover")
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := st.shutdown(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("shutdown took %v, want bounded", elapsed)
	}
	// Shutdown never started while a recover scan owns the store. Once the gate
	// is released, a normal shutdown succeeds and disables the store.
	release()
	if err := st.shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown after recover released: %v", err)
	}
	if st.ready() {
		t.Fatal("store must not be ready after shutdown")
	}
}

func TestCC02EngineCloseBoundedWhenLifecycleGateBusy(t *testing.T) {
	eng := t5LifecycleEngine(t, t5LifecycleConfig(t.TempDir()))
	if err := eng.acquireLifecycle(context.Background()); err != nil {
		t.Fatalf("acquire lifecycle: %v", err)
	}
	var once sync.Once
	release := func() { once.Do(eng.releaseLifecycle) }
	defer release()

	start := time.Now()
	err := CloseBounded(context.Background(), eng, 30*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CloseBounded = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("CloseBounded took %v, want bounded", elapsed)
	}
	release()
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("close after gate released: %v", err)
	}
}

func TestCC02ReaderReleaseDoesNotBlockOnMaintainGate(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := cc01Identity(21)
	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate: %v", err)
	}

	release := cc02HoldGate(t, st.maintainGate, "maintain")
	defer release()

	done := make(chan error, 1)
	go func() { done <- reader.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("reader close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reader release blocked while maintain gate was held")
	}
	if _, err := os.Stat(published.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("pending body must be removed by reader release: %v", err)
	}
}

func TestCC02ShutdownLeavesPendingReaderBodyForRecovery(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := cc01Identity(22)
	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate: %v", err)
	}

	// Shutdown must not wait for an open reader and must not delete the pinned
	// body itself; restart recovery clears the orphan body.
	if err := st.shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if _, err := os.Stat(published.BodyPath); err != nil {
		t.Fatalf("pinned body must remain for restart recovery: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("reader close after shutdown: %v", err)
	}
	if _, err := os.Stat(published.BodyPath); err != nil {
		t.Fatalf("release after shutdown must not delete pending body: %v", err)
	}

	restarted := t4eStore(t, layout, newStoreFS(), storeLimits{})
	if _, ok := restarted.entry(id); ok {
		t.Fatal("pending body without metadata must not be indexed after recovery")
	}
	if _, err := os.Stat(published.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("recovery must clear pending body: %v", err)
	}
}

func TestCC02InFlightMaintenanceStopsAfterBoundedShutdown(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	var targetBody string
	block := false
	started := make(chan struct{}, 1)
	unblock := make(chan struct{})
	failOnce := false
	fs.remove = func(path string) error {
		if failOnce && path == targetBody {
			failOnce = false
			return errT4DInjected
		}
		if block && path == targetBody {
			select {
			case started <- struct{}{}:
			default:
			}
			<-unblock
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := cc01Identity(23)
	first, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	targetBody = first.BodyPath

	// Fail the immediate delete once so invalidate queues a body retry.
	failOnce = true
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	if _, err := os.Stat(targetBody); err != nil {
		t.Fatalf("failed delete must leave body for retry: %v", err)
	}

	block = true
	maintainDone := make(chan error, 1)
	go func() { maintainDone <- st.maintain(context.Background()) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("maintenance did not reach blocked remove")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = st.shutdown(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("shutdown took %v, want bounded", elapsed)
	}
	if st.ready() {
		t.Fatal("store must not be ready after bounded shutdown")
	}

	close(unblock)
	select {
	case mErr := <-maintainDone:
		if mErr != nil && !errors.Is(mErr, errStoreClosed) {
			t.Fatalf("maintain after close = %v, want nil or errStoreClosed", mErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("maintenance did not stop after blocked remove released")
	}
	if st.ready() {
		t.Fatal("maintenance must not resurrect a closed store")
	}
}
