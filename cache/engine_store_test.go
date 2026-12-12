package cache

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func t5LifecycleConfig(root string) Config {
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.DiskPath = root
	cfg.MaxSize = 1 << 20
	cfg.MaxObjectSize = 64 << 10
	ttl := time.Hour
	cfg.Rules = []Rule{{
		Name:         "lifecycle",
		Hosts:        []string{"*"},
		PathPrefixes: []string{"/assets/"},
		Methods:      []string{"GET", "HEAD"},
		Enabled:      true,
		TTL:          &ttl,
	}}
	return cfg
}

func t5LifecycleEngine(t *testing.T, cfg Config) *Engine {
	t.Helper()
	eng, err := New(cfg, zerolog.Nop())
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	eng.now = func() time.Time { return t4cNow }
	return eng
}

func TestEngineOpenDisabledIsNoop(t *testing.T) {
	eng, err := New(DefaultConfig(), zerolog.Nop())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if err := eng.Open(context.Background()); err != nil {
		t.Fatalf("open disabled: %v", err)
	}
	if eng.StoreReady() {
		t.Fatal("disabled engine must not have a store")
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("close disabled: %v", err)
	}
}

func TestEngineOpenRecoversAndWrites(t *testing.T) {
	dir := t.TempDir()
	cfg := t5LifecycleConfig(dir)
	eng := t5LifecycleEngine(t, cfg)
	if err := eng.Open(context.Background()); err != nil {
		t.Fatalf("open: %v", err)
	}
	if !eng.StoreReady() {
		t.Fatal("store must be ready after open")
	}

	_, body := t5RoundTrip(t, eng, t5Request(t, "GET", "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello", nil)
	})
	if body != "hello" {
		t.Fatalf("body = %q", body)
	}
	if got := eng.currentStore().objectCount(); got != 1 {
		t.Fatalf("object count = %d", got)
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
	if eng.StoreReady() {
		t.Fatal("store must not be ready after close")
	}

	// A new process must recover the committed object.
	eng2 := t5LifecycleEngine(t, cfg)
	if err := eng2.Open(context.Background()); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if !eng2.StoreReady() {
		t.Fatal("store must be ready after reopen")
	}
	if got := eng2.currentStore().objectCount(); got != 1 {
		t.Fatalf("recovered count = %d", got)
	}
	_ = eng2.Close(context.Background())
}

func TestEngineOpenFailureLeavesPassthrough(t *testing.T) {
	root := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(root, []byte("x"), 0o644); err != nil {
		t.Fatalf("write root file: %v", err)
	}
	cfg := t5LifecycleConfig(root)
	eng := t5LifecycleEngine(t, cfg)

	if err := eng.Open(context.Background()); err == nil {
		t.Fatal("open must fail when the cache root is not a directory")
	}
	if eng.StoreReady() {
		t.Fatal("failed open must not mark the store ready")
	}
	if eng.currentStore() != nil {
		t.Fatal("failed open must not attach a half-ready store")
	}

	_, body := t5RoundTrip(t, eng, t5Request(t, "GET", "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello", nil)
	})
	if body != "hello" {
		t.Fatalf("failed open must remain passthrough, body = %q", body)
	}
}

func TestEngineCloseIdempotentAndStopsWrites(t *testing.T) {
	cfg := t5LifecycleConfig(t.TempDir())
	eng := t5LifecycleEngine(t, cfg)
	if err := eng.Open(context.Background()); err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
	if eng.currentStore() != nil {
		t.Fatal("close must detach the store")
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("second close: %v", err)
	}

	_, body := t5RoundTrip(t, eng, t5Request(t, "GET", "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello", nil)
	})
	if body != "hello" {
		t.Fatalf("closed engine must passthrough, body = %q", body)
	}
}

func TestEngineOpenCanceled(t *testing.T) {
	cfg := t5LifecycleConfig(t.TempDir())
	eng := t5LifecycleEngine(t, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := eng.Open(ctx); err == nil {
		t.Fatal("open with canceled context must fail")
	}
	if eng.StoreReady() {
		t.Fatal("canceled open must not be ready")
	}
}

func TestEngineDoubleOpenIdempotent(t *testing.T) {
	cfg := t5LifecycleConfig(t.TempDir())
	eng := t5LifecycleEngine(t, cfg)
	if err := eng.Open(context.Background()); err != nil {
		t.Fatalf("open: %v", err)
	}
	first := eng.currentStore()
	if err := eng.Open(context.Background()); err != nil {
		t.Fatalf("second open: %v", err)
	}
	if eng.currentStore() != first {
		t.Fatal("second open must not replace the store")
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
	if eng.currentStore() != nil {
		t.Fatal("close must detach the store")
	}
	if err := eng.Open(context.Background()); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if !eng.StoreReady() {
		t.Fatal("reopen must be ready")
	}
	_ = eng.Close(context.Background())
}

func TestEngineCloseBoundsStuckWriter(t *testing.T) {
	cfg := t5LifecycleConfig(t.TempDir())
	eng := t5LifecycleEngine(t, cfg)
	if err := eng.Open(context.Background()); err != nil {
		t.Fatalf("open: %v", err)
	}
	st := eng.currentStore()
	lease, err := st.acquireWrite(context.Background(), t4cIdentityN(1))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := eng.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("close error = %v, want deadline exceeded", err)
	}
	lease.release()
	if eng.currentStore() != nil {
		t.Fatal("close must detach the store even on timeout")
	}
	if eng.StoreReady() {
		t.Fatal("store must not be ready after bounded close")
	}
}

func TestEngineCloseCleansTemp(t *testing.T) {
	cfg := t5LifecycleConfig(t.TempDir())
	eng := t5LifecycleEngine(t, cfg)
	if err := eng.Open(context.Background()); err != nil {
		t.Fatalf("open: %v", err)
	}
	tmp := eng.currentStore().layout.tmpDir()
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatalf("mkdir tmp: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "body-left.body"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write temp: %v", err)
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatalf("read tmp: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("tmp not cleaned: %v", entries)
	}
}
