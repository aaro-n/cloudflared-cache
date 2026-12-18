package cache

// F1-C: close-path boundedness. CloseBounded is a cooperative, no-goroutine
// helper: it gives the closer a context with a deadline and returns the
// closer's error unchanged. A nil closer is a no-op. The production Engine
// honors the context via Store.shutdown's ctx.Done() check.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

type fakeCloser struct {
	calls int
	fn    func(context.Context) error
}

func (f *fakeCloser) Close(ctx context.Context) error {
	f.calls++
	if f.fn != nil {
		return f.fn(ctx)
	}
	return nil
}

func TestCloseBoundedNilCloser(t *testing.T) {
	if err := CloseBounded(context.Background(), nil, time.Second); err != nil {
		t.Fatalf("nil closer must be a no-op, got %v", err)
	}
}

func TestCloseBoundedNilContextNormalized(t *testing.T) {
	var got context.Context
	c := &fakeCloser{fn: func(ctx context.Context) error {
		got = ctx
		return nil
	}}
	if err := CloseBounded(nil, c, time.Second); err != nil {
		t.Fatalf("CloseBounded: %v", err)
	}
	if got == nil {
		t.Fatal("nil context must be normalized to context.Background()")
	}
	if c.calls != 1 {
		t.Fatalf("calls=%d, want 1", c.calls)
	}
}

func TestCloseBoundedSuccess(t *testing.T) {
	c := &fakeCloser{}
	if err := CloseBounded(context.Background(), c, time.Second); err != nil {
		t.Fatalf("CloseBounded: %v", err)
	}
	if c.calls != 1 {
		t.Fatalf("calls=%d, want 1", c.calls)
	}
}

// TestCloseBoundedErrorPassthrough proves the helper returns Close's error
// unchanged (identity, not wrapped).
func TestCloseBoundedErrorPassthrough(t *testing.T) {
	sentinel := errors.New("sentinel close error")
	c := &fakeCloser{fn: func(context.Context) error { return sentinel }}

	err := CloseBounded(context.Background(), c, time.Second)
	if err != sentinel {
		t.Fatalf("err=%v, want the exact sentinel error", err)
	}
	if !errors.Is(err, sentinel) {
		t.Fatal("sentinel must remain matchable")
	}
	if c.calls != 1 {
		t.Fatalf("calls=%d, want 1", c.calls)
	}
}

// TestCloseBoundedCooperativeTimeout uses a closer that blocks until ctx is
// done and returns ctx.Err(). The helper must return that error and must not
// start a goroutine to force termination.
func TestCloseBoundedCooperativeTimeout(t *testing.T) {
	const timeout = 25 * time.Millisecond
	c := &fakeCloser{fn: func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}}

	start := time.Now()
	err := CloseBounded(context.Background(), c, timeout)
	elapsed := time.Since(start)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v, want context.DeadlineExceeded", err)
	}
	if c.calls != 1 {
		t.Fatalf("calls=%d, want 1", c.calls)
	}
	if elapsed < timeout {
		t.Fatalf("elapsed=%v, want >= %v (timeout applied)", elapsed, timeout)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("elapsed=%v, close path is not bounded", elapsed)
	}
}

// TestCloseBoundedEngineSatisfiesCloser proves *Engine satisfies ContextCloser
// without an adapter, and that a disabled engine with no store closes cleanly.
func TestCloseBoundedEngineSatisfiesCloser(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Rules = []Rule{{
		Name:          "f1c",
		Hosts:         []string{"*"},
		PathPrefixes:  []string{"/f1c/"},
		Methods:       []string{"GET"},
		Enabled:       true,
		AnonymousOnly: true,
	}}
	eng, err := New(cfg, zerolog.Nop())
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	var closer ContextCloser = eng
	if err := CloseBounded(context.Background(), closer, time.Second); err != nil {
		t.Fatalf("CloseBounded: %v", err)
	}
}
