package cache

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
)

// F1-A: Cache Best-Effort tests that exercise the existing exported API without
// introducing the setupCache seam (that seam is F1-B). These tests prove the
// policy building blocks D55 relies on:
//
//   - the parser stays strict (configuration errors are still reported),
//   - New still returns *ConfigError for invalid config,
//   - Open failure never breaks RoundTrip (forward to origin),
//   - the three runtime states are distinct (not requested / disabled engine /
//     init failure),
//   - a failing log writer does not affect the request path,
//   - a HIT open failure falls back to the origin.

func d55Getenv(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

// TestD55ParserRemainsStrict proves the config parsers keep returning errors for
// every failure class. D55 moves the *handling* of these errors to the tunnel
// wiring, not the parsers.
func TestD55ParserRemainsStrict(t *testing.T) {
	t.Run("config_unreadable", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing.yaml")
		if _, err := FromEnv(d55Getenv(map[string]string{"CLOUDFLARED_CACHE_CONFIG": missing})); err == nil {
			t.Fatal("missing config file must return an error")
		}
	})

	t.Run("config_invalid", func(t *testing.T) {
		if _, err := FromEnv(d55Getenv(map[string]string{"TUNNEL_CACHE_RULES": "{not json"})); err == nil {
			t.Fatal("invalid inline JSON must return an error")
		}
	})

	t.Run("config_conflict", func(t *testing.T) {
		_, err := FromEnv(d55Getenv(map[string]string{
			"TUNNEL_CACHE_RULES":      "[]",
			"TUNNEL_CACHE_RULES_FILE": filepath.Join(t.TempDir(), "rules.json"),
		}))
		if err == nil {
			t.Fatal("multiple rule sources must return an error")
		}
	})

	t.Run("config_too_large", func(t *testing.T) {
		oversized := strings.Repeat("a", maxInlineRulesBytes+1)
		if _, err := FromEnv(d55Getenv(map[string]string{"TUNNEL_CACHE_RULES": oversized})); err == nil {
			t.Fatal("oversized inline JSON must return an error")
		}
	})
}

func TestD55NewReturnsConfigError(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true // enabled with no rules is invalid
	_, err := New(cfg, zerolog.Nop())
	var cfgErr *ConfigError
	if !errors.As(err, &cfgErr) {
		t.Fatalf("New error = %v, want *ConfigError", err)
	}
}

func d55EnabledConfig(diskPath string) Config {
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.DiskPath = diskPath
	cfg.MaxSize = 1 << 20
	cfg.MaxObjectSize = 1 << 20
	cfg.Rules = []Rule{{
		Name:          "d55",
		Hosts:         []string{"example.com"},
		PathPrefixes:  []string{"/d55/"},
		Methods:       []string{http.MethodGet},
		Enabled:       true,
		AnonymousOnly: true,
	}}
	return cfg
}

// TestD55EngineOpenFailureIsSafe proves that a store initialization failure
// leaves the engine safe: RoundTrip forwards to the origin.
func TestD55EngineOpenFailureIsSafe(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	notADir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatalf("write sentinel file: %v", err)
	}

	eng, err := New(d55EnabledConfig(notADir), zerolog.Nop())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := eng.Open(context.Background()); err == nil {
		t.Fatal("Open must fail when DiskPath is not a directory")
	}

	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	_, body := t6RoundTrip(t, eng, t5Request(t, http.MethodGet, "/d55/x.css", "gzip"), origin)
	if body != "hello" {
		t.Fatalf("body = %q, want origin body", body)
	}
	if got := origin.count(); got != 1 {
		t.Fatalf("origin calls = %d, want 1", got)
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// TestD55ThreeStates proves the three operational states are distinct:
// not requested, valid-but-disabled, and init failure (covered above). The
// disabled state must keep a non-nil Engine so the sampler can run.
func TestD55ThreeStates(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	t.Run("not_requested", func(t *testing.T) {
		if Requested(d55Getenv(nil)) {
			t.Fatal("empty environment must not request cache")
		}
	})

	t.Run("valid_but_disabled_keeps_engine", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Enabled = false
		cfg.Rules = []Rule{{
			Name:         "d55-disabled",
			Hosts:        []string{"example.com"},
			PathPrefixes: []string{"/d55/"},
			Methods:      []string{http.MethodGet},
			Enabled:      true,
		}}

		eng, err := New(cfg, zerolog.Nop())
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if eng == nil || eng.Enabled() {
			t.Fatalf("disabled config must yield a non-nil disabled engine")
		}

		origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
		_, body := t6RoundTrip(t, eng, t5Request(t, http.MethodGet, "/d55/x.css", "gzip"), origin)
		if body != "hello" {
			t.Fatalf("body = %q, want origin body", body)
		}
		if got := origin.count(); got != 1 {
			t.Fatalf("origin calls = %d, want 1", got)
		}
		if err := eng.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

// d55FailWriter fails every write and counts attempts.
type d55FailWriter struct {
	mu     sync.Mutex
	writes int
}

func (w *d55FailWriter) Write([]byte) (int, error) {
	w.mu.Lock()
	w.writes++
	w.mu.Unlock()
	return 0, errors.New("d55 injected write failure")
}

func (w *d55FailWriter) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writes
}

// TestD55LogWriterFailureDoesNotAffectRoundTrip proves a failing log sink does
// not change the request/response path.
func TestD55LogWriterFailureDoesNotAffectRoundTrip(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	writer := &d55FailWriter{}
	logger := zerolog.New(writer).Level(zerolog.DebugLevel)

	eng, err := New(d55EnabledConfig(t.TempDir()), logger)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := eng.Open(context.Background()); err != nil {
		t.Fatalf("Open: %v", err)
	}

	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	_, body := t6RoundTrip(t, eng, t5Request(t, http.MethodGet, "/d55/x.css", "gzip"), origin)
	if body != "hello" {
		t.Fatalf("body = %q, want origin body", body)
	}
	if writer.count() == 0 {
		t.Fatal("expected at least one attempted log write")
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// TestD55HitOpenFailureFallsBackToOrigin proves a HIT that cannot open the body
// falls back to the origin instead of failing the request.
func TestD55HitOpenFailureFallsBackToOrigin(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)

	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	req := t5Request(t, http.MethodGet, "/assets/d55.css", "gzip")

	_, body := t6RoundTrip(t, eng, req, origin)
	if body != "hello" {
		t.Fatalf("first body = %q", body)
	}
	if got := origin.count(); got != 1 {
		t.Fatalf("origin calls after miss = %d, want 1", got)
	}

	entries := st.index.snapshot()
	if len(entries) != 1 {
		t.Fatalf("index entries = %d, want 1", len(entries))
	}
	paths, err := layout.paths(entries[0].Identity, entries[0].Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if err := os.Remove(paths.Body); err != nil {
		t.Fatalf("remove body: %v", err)
	}

	_, body = t6RoundTrip(t, eng, req, origin)
	if body != "hello" {
		t.Fatalf("second body = %q, want origin body", body)
	}
	if got := origin.count(); got != 2 {
		t.Fatalf("origin calls after HIT open failure = %d, want 2", got)
	}

	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
