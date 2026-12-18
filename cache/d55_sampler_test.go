package cache

// D55/F1: sampler lifecycle and log redaction.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestD55SamplerInvalidConfigLogsNoRawValues(t *testing.T) {
	t.Run("invalid mode", func(t *testing.T) {
		t.Setenv("TUNNEL_CACHE_SAMPLE", "sentinel-secret-mode")
		t.Setenv("TUNNEL_CACHE_SAMPLE_INTERVAL", "")
		var buf bytes.Buffer
		s := newSamplerFromEnv(zerolog.New(&buf))
		if s != nil {
			t.Fatal("invalid mode must disable the sampler")
		}
		out := buf.String()
		if !strings.Contains(out, "invalid TUNNEL_CACHE_SAMPLE, disabled") {
			t.Fatalf("missing static warn: %s", out)
		}
		if strings.Contains(out, "sentinel-secret-mode") {
			t.Fatalf("sampler log leaked raw mode value: %s", out)
		}
	})

	t.Run("invalid interval", func(t *testing.T) {
		t.Setenv("TUNNEL_CACHE_SAMPLE", "e003")
		t.Setenv("TUNNEL_CACHE_SAMPLE_INTERVAL", "sentinel-secret-interval")
		var buf bytes.Buffer
		s := newSamplerFromEnv(zerolog.New(&buf))
		if s != nil {
			t.Fatal("invalid interval must disable the sampler")
		}
		out := buf.String()
		if !strings.Contains(out, "invalid TUNNEL_CACHE_SAMPLE_INTERVAL, disabled") {
			t.Fatalf("missing static warn: %s", out)
		}
		if strings.Contains(out, "sentinel-secret-interval") {
			t.Fatalf("sampler log leaked raw interval value: %s", out)
		}
	})
}

func TestD55EngineCloseStopsSampler(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "e003")
	t.Setenv("TUNNEL_CACHE_SAMPLE_INTERVAL", "1h")
	t.Setenv("TUNNEL_CACHE_SAMPLE_OUT", "")

	eng, err := New(DefaultConfig(), zerolog.Nop())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if eng.sampler == nil {
		t.Fatal("disabled engine with TUNNEL_CACHE_SAMPLE must keep a sampler")
	}
	if eng.sampler.stopped() {
		t.Fatal("sampler must be running before Close")
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !eng.sampler.stopped() {
		t.Fatal("Engine.Close must return only after the sampler has exited")
	}
	// Close is idempotent and must not panic on a second stop.
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestD55SamplerTickAfterStopDoesNotWrite(t *testing.T) {
	out := filepath.Join(t.TempDir(), "sample.json")
	s := newSampler(sampleModeE003, out, time.Millisecond, zerolog.Nop())
	writeCalled := false
	s.beforeSnapshotWrite = func() { writeCalled = true }
	s.stop()
	s.tick(time.Now())
	if writeCalled {
		t.Fatal("tick must not start a snapshot write after stop")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("stopped tick must not write snapshot: %v", err)
	}
}

func TestD55EngineCloseWaitsForBlockedTickAndSkipsWrite(t *testing.T) {
	out := filepath.Join(t.TempDir(), "sample.json")
	s := newSampler(sampleModeE003, out, time.Millisecond, zerolog.Nop())
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	s.beforeSnapshotWrite = func() {
		once.Do(func() { close(entered) })
		<-release
	}
	eng := &Engine{cfg: Config{Enabled: false}, log: zerolog.Nop()}
	eng.attachSampler(s)

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("sampler tick did not start")
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- eng.Close(context.Background()) }()
	select {
	case err := <-closeDone:
		t.Fatalf("Engine.Close returned while a tick was blocked: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Engine.Close did not return after tick released")
	}
	if !s.stopped() {
		t.Fatal("Engine.Close must wait for sampler exit")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("tick released after stop must not write snapshot: %v", err)
	}
}

func TestD55EngineCloseSamplerWaitHonorsContextTimeout(t *testing.T) {
	out := filepath.Join(t.TempDir(), "sample.json")
	s := newSampler(sampleModeE003, out, time.Millisecond, zerolog.Nop())
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	s.beforeSnapshotWrite = func() {
		once.Do(func() { close(entered) })
		<-release
	}
	eng := &Engine{cfg: Config{Enabled: false}, log: zerolog.Nop()}
	eng.attachSampler(s)

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("sampler tick did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := eng.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close error = %v, want deadline exceeded", err)
	}
	close(release)
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer waitCancel()
	if err := s.wait(waitCtx); err != nil {
		t.Fatalf("sampler wait after release: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("stopped tick must not write snapshot after release: %v", err)
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("second Close after sampler exit: %v", err)
	}
}
