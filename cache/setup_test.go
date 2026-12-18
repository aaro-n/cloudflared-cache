package cache

// F1-B: wiring-layer tests for the Setup seam (the minimal setupCache that
// cloudflared calls). D55 requires Cache Best-Effort at this boundary: Setup
// must never return an error that can abort tunnel startup, and the three
// runtime states (not requested / valid-but-disabled / init failed) must stay
// distinct. A valid-but-disabled config must still return a non-nil Engine so
// the sampler can run (D55 / docs/review/d55-f1-test-design.md).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func setupGetenv(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func setupLogger() (*zerolog.Logger, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	l := zerolog.New(buf).Level(zerolog.DebugLevel)
	return &l, buf
}

func setupValidRules() string {
	return `[{"name":"f1b","path_prefix":"/f1b/","methods":["GET"]}]`
}

func TestD55SetupNotRequested(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	log, _ := setupLogger()
	res := Setup(context.Background(), *log, setupGetenv(nil))
	if res.Requested {
		t.Fatal("empty environment must not request cache")
	}
	if res.Engine != nil || res.Disabled != "" {
		t.Fatalf("not requested: engine=%v disabled=%q", res.Engine, res.Disabled)
	}
}

// TestD55SetupConfigErrorsDisableCache proves every cache-specific config error
// class disables only the cache: no Engine is injected and exactly one static
// reason is logged.
func TestD55SetupConfigErrorsDisableCache(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	missing := filepath.Join(t.TempDir(), "missing.yaml")
	oversized := strings.Repeat("a", maxInlineRulesBytes+1)

	cases := []struct {
		name   string
		env    map[string]string
		reason DisabledReason
	}{
		{
			name:   "config_unreadable",
			env:    map[string]string{"CLOUDFLARED_CACHE_CONFIG": missing},
			reason: DisabledConfigUnreadable,
		},
		{
			name:   "config_invalid_json",
			env:    map[string]string{"TUNNEL_CACHE_RULES": "{not json"},
			reason: DisabledConfigInvalid,
		},
		{
			name:   "config_invalid_bool",
			env:    map[string]string{"TUNNEL_CACHE_RULES": setupValidRules(), "TUNNEL_CACHE_ENABLED": "maybe"},
			reason: DisabledConfigInvalid,
		},
		{
			name: "config_conflict",
			env: map[string]string{
				"TUNNEL_CACHE_RULES":      "[]",
				"TUNNEL_CACHE_RULES_FILE": filepath.Join(t.TempDir(), "rules.json"),
			},
			reason: DisabledConfigConflict,
		},
		{
			name:   "config_too_large",
			env:    map[string]string{"TUNNEL_CACHE_RULES": oversized},
			reason: DisabledConfigTooLarge,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			log, buf := setupLogger()
			res := Setup(context.Background(), *log, setupGetenv(tc.env))

			if !res.Requested {
				t.Fatal("cache must be considered requested")
			}
			if res.Engine != nil {
				t.Fatalf("init failure must not inject an engine, got %v", res.Engine)
			}
			if res.Disabled != tc.reason {
				t.Fatalf("reason=%q, want %q", res.Disabled, tc.reason)
			}
			out := buf.String()
			if !strings.Contains(out, `"event":"cache_disabled"`) ||
				!strings.Contains(out, `"reason":"`+string(tc.reason)+`"`) {
				t.Fatalf("missing disable WARN: %s", out)
			}
			if !strings.Contains(out, `"component":"cache"`) {
				t.Fatalf("missing component=cache: %s", out)
			}
		})
	}
}

// TestD55SetupConfigUnsupportedExplicitMetrics proves an explicit request for an
// unimplemented feature (metrics=true) is classified as config_unsupported.
func TestD55SetupConfigUnsupportedExplicitMetrics(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	log, buf := setupLogger()
	res := Setup(context.Background(), *log, setupGetenv(map[string]string{
		"TUNNEL_CACHE_RULES":   setupValidRules(),
		"TUNNEL_CACHE_METRICS": "true",
	}))
	if res.Engine != nil {
		t.Fatal("unsupported config must not inject an engine")
	}
	if res.Disabled != DisabledConfigUnsupported {
		t.Fatalf("reason=%q, want %q", res.Disabled, DisabledConfigUnsupported)
	}
	if !strings.Contains(buf.String(), `"reason":"config_unsupported"`) {
		t.Fatalf("missing config_unsupported WARN: %s", buf.String())
	}
}

// TestD55DefaultMetricsDoesNotDisable proves the default Metrics=true value is
// not mistaken for an explicit request, so it must not disable the cache.
func TestD55DefaultMetricsDoesNotDisable(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	log, _ := setupLogger()
	res := Setup(context.Background(), *log, setupGetenv(map[string]string{
		"TUNNEL_CACHE_RULES": setupValidRules(),
	}))
	if res.Disabled != "" {
		t.Fatalf("default metrics must not disable cache, reason=%q", res.Disabled)
	}
	if res.Engine == nil {
		t.Fatal("valid disabled config must keep a non-nil engine for the sampler")
	}
	if !res.Config.Metrics || res.Config.MetricsSet {
		t.Fatalf("metrics=%v set=%v, want default true and unset", res.Config.Metrics, res.Config.MetricsSet)
	}
}

func TestD55SetupValidEnabled(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	log, _ := setupLogger()
	res := Setup(context.Background(), *log, setupGetenv(map[string]string{
		"TUNNEL_CACHE_RULES":     setupValidRules(),
		"TUNNEL_CACHE_ENABLED":   "true",
		"TUNNEL_CACHE_DISK_PATH": t.TempDir(),
	}))
	if res.Disabled != "" || res.Engine == nil {
		t.Fatalf("valid config must produce an engine, disabled=%q", res.Disabled)
	}
	if !res.Engine.Enabled() {
		t.Fatal("engine must be enabled")
	}
	if !res.Engine.StoreReady() {
		t.Fatal("store must be ready")
	}
	if err := res.Engine.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestD55SetupValidDisabledKeepsEngine(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	log, _ := setupLogger()
	// Rules configured, master switch left at its default (false): the cache is
	// valid but disabled, and the Engine must stay non-nil for the sampler.
	res := Setup(context.Background(), *log, setupGetenv(map[string]string{
		"TUNNEL_CACHE_RULES": setupValidRules(),
	}))
	if res.Disabled != "" || res.Engine == nil {
		t.Fatalf("valid disabled config must keep engine, disabled=%q", res.Disabled)
	}
	if res.Engine.Enabled() {
		t.Fatal("engine must be disabled")
	}
}

// TestD55SetupStoreInitFailed proves a store initialization failure disables the
// cache without injecting a half-initialized engine (fixes F7).
func TestD55SetupStoreInitFailed(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	notADir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatalf("write sentinel file: %v", err)
	}

	log, buf := setupLogger()
	res := Setup(context.Background(), *log, setupGetenv(map[string]string{
		"TUNNEL_CACHE_RULES":     setupValidRules(),
		"TUNNEL_CACHE_ENABLED":   "true",
		"TUNNEL_CACHE_DISK_PATH": notADir,
	}))
	if res.Disabled != DisabledStoreInitFailed {
		t.Fatalf("reason=%q, want %q", res.Disabled, DisabledStoreInitFailed)
	}
	if res.Engine != nil {
		t.Fatal("store failure must not inject a half-initialized engine")
	}
	if !strings.Contains(buf.String(), `"reason":"store_init_failed"`) {
		t.Fatalf("missing store_init_failed WARN: %s", buf.String())
	}
}

// TestD55SetupIgnoresCloudflaredConfig proves Setup only observes cache keys, so
// it cannot swallow or alter a cloudflared configuration error. (The full
// prepareTunnelConfig harness is out of F1-B scope; this is the honest boundary.)
func TestD55SetupIgnoresCloudflaredConfig(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	log, _ := setupLogger()
	res := Setup(context.Background(), *log, setupGetenv(map[string]string{
		"TUNNEL_ORIGIN_CERT": "/nonexistent/cert.pem",
		"TUNNEL_TOKEN":       "not-a-real-token",
	}))
	if res.Requested || res.Engine != nil || res.Disabled != "" {
		t.Fatalf("non-cache config must be ignored: %+v", res)
	}
}

func TestD55ClassifyConfigError(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		reason DisabledReason
		ok     bool
	}{
		{"nil", nil, "", false},
		{
			"unreadable",
			fmt.Errorf("CFG-007: read rules file %q: %w", "x", fs.ErrNotExist),
			DisabledConfigUnreadable,
			true,
		},
		{"too_large", errors.New("CFG-008: rules file is 5 bytes"), DisabledConfigTooLarge, true},
		{"conflict", errors.New("CFG-004: only one of a, b may be set"), DisabledConfigConflict, true},
		{"invalid_json", errors.New("CFG-003: invalid rules JSON"), DisabledConfigInvalid, true},
		{"invalid_yaml", errors.New("CFG-007: invalid YAML config"), DisabledConfigInvalid, true},
		{"invalid_validate", errors.New("CFG-005: max_size must be > 0"), DisabledConfigInvalid, true},
		{"unknown", errors.New("boom"), "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason, ok := ClassifyConfigError(tc.err)
			if ok != tc.ok || reason != tc.reason {
				t.Fatalf("got (%q, %v), want (%q, %v)", reason, ok, tc.reason, tc.ok)
			}
		})
	}
}

// TestD55MetricsExplicitMarker proves every config source records whether
// Metrics was explicitly set without changing its default value.
func TestD55MetricsExplicitMarker(t *testing.T) {
	t.Run("env_unset", func(t *testing.T) {
		cfg, err := FromEnv(setupGetenv(map[string]string{"TUNNEL_CACHE_RULES": setupValidRules()}))
		if err != nil {
			t.Fatalf("FromEnv: %v", err)
		}
		if cfg.MetricsSet || !cfg.Metrics {
			t.Fatalf("metrics=%v set=%v, want default true and unset", cfg.Metrics, cfg.MetricsSet)
		}
	})

	t.Run("env_true", func(t *testing.T) {
		cfg, err := FromEnv(setupGetenv(map[string]string{
			"TUNNEL_CACHE_RULES":   setupValidRules(),
			"TUNNEL_CACHE_METRICS": "true",
		}))
		if err != nil {
			t.Fatalf("FromEnv: %v", err)
		}
		if !cfg.MetricsSet || !cfg.Metrics {
			t.Fatalf("metrics=%v set=%v, want true and set", cfg.Metrics, cfg.MetricsSet)
		}
	})

	t.Run("env_false", func(t *testing.T) {
		cfg, err := FromEnv(setupGetenv(map[string]string{
			"TUNNEL_CACHE_RULES":   setupValidRules(),
			"TUNNEL_CACHE_METRICS": "false",
		}))
		if err != nil {
			t.Fatalf("FromEnv: %v", err)
		}
		if !cfg.MetricsSet || cfg.Metrics {
			t.Fatalf("metrics=%v set=%v, want false and set", cfg.Metrics, cfg.MetricsSet)
		}
	})

	t.Run("yaml_true", func(t *testing.T) {
		cfg, err := ParseYAMLConfig([]byte("cache:\n  observability:\n    metrics: true\n"))
		if err != nil {
			t.Fatalf("ParseYAMLConfig: %v", err)
		}
		if !cfg.MetricsSet || !cfg.Metrics {
			t.Fatalf("metrics=%v set=%v, want true and set", cfg.Metrics, cfg.MetricsSet)
		}
	})

	t.Run("yaml_unset", func(t *testing.T) {
		cfg, err := ParseYAMLConfig([]byte("cache:\n  enabled: false\n"))
		if err != nil {
			t.Fatalf("ParseYAMLConfig: %v", err)
		}
		if cfg.MetricsSet || !cfg.Metrics {
			t.Fatalf("metrics=%v set=%v, want default true and unset", cfg.Metrics, cfg.MetricsSet)
		}
	})

	t.Run("layer_set", func(t *testing.T) {
		cfg := DefaultConfig()
		var layer ConfigLayer
		layer.Observability.Metrics = opt(true)
		if err := applyLayer(&cfg, layer); err != nil {
			t.Fatalf("applyLayer: %v", err)
		}
		if !cfg.MetricsSet || !cfg.Metrics {
			t.Fatalf("metrics=%v set=%v, want true and set", cfg.Metrics, cfg.MetricsSet)
		}
	})

	t.Run("layer_unset", func(t *testing.T) {
		cfg := DefaultConfig()
		if err := applyLayer(&cfg, ConfigLayer{}); err != nil {
			t.Fatalf("applyLayer: %v", err)
		}
		if cfg.MetricsSet {
			t.Fatal("unset layer must not mark metrics explicit")
		}
	})
}
