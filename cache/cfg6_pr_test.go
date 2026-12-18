package cache

// C6-PR / C6-ST / C6-D55 end-to-end tests for T-CFG6-6: the new Setup source
// orchestration, payload-source Requested formula, derived *Set markers, and
// D55 first-error ordering. Tests use the wrapper Setup where the env-only path
// is enough and SetupWithSources where a main-config node or CLI selector is
// required.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func prRulesDoc(enabled bool, prefix string, count int) string {
	var b strings.Builder
	b.WriteString("cache:\n")
	fmt.Fprintf(&b, "  enabled: %t\n", enabled)
	b.WriteString("  rules:\n")
	for i := 1; i <= count; i++ {
		fmt.Fprintf(&b, "    - name: %s%d\n      match:\n        path_prefixes: [\"/%s%d/\"]\n", prefix, i, prefix, i)
	}
	return b.String()
}

func prRulesJSON(prefix string, count int) string {
	rules := make([]string, 0, count)
	for i := 1; i <= count; i++ {
		rules = append(rules, fmt.Sprintf(`{"name":"%s%d","path_prefix":"/%s%d/"}`, prefix, i, prefix, i))
	}
	return "[" + strings.Join(rules, ", ") + "]"
}

func prSetup(t *testing.T, src SetupSources, env map[string]string) (SetupResult, string) {
	t.Helper()
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	log, buf := setupLogger()
	res := SetupWithSources(context.Background(), *log, setupGetenv(env), src)
	return res, buf.String()
}

func prClose(t *testing.T, res SetupResult) {
	t.Helper()
	if res.Engine != nil {
		if err := res.Engine.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}
}

// TestC6PR01ScalarPrecedence covers C6-PR-01: default < main < standalone < env
// for scalar fields, with unset fields inheriting lower layers.
func TestC6PR01ScalarPrecedence(t *testing.T) {
	emptyMain := mainCacheNode(t, "cache: {}\n")
	mainSize := mainCacheNode(t, "cache:\n  max_size: 1GiB\n")
	standalone := cf6StandaloneFile(t, "cache:\n  max_size: 2GiB\n")

	cases := []struct {
		name string
		src  SetupSources
		env  map[string]string
		want int64
	}{
		{"default", SetupSources{MainCacheNode: emptyMain}, nil, DefaultMaxSize},
		{"main", SetupSources{MainCacheNode: mainSize}, nil, 1 << 30},
		{"standalone-over-main", SetupSources{MainCacheNode: mainSize, CLICacheConfig: standalone}, nil, 2 << 30},
		{"env-over-all", SetupSources{MainCacheNode: mainSize, CLICacheConfig: standalone},
			map[string]string{"TUNNEL_CACHE_MAX_SIZE": "3GiB"}, 3 << 30},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, _ := prSetup(t, tc.src, tc.env)
			defer prClose(t, res)
			if res.Disabled != "" {
				t.Fatalf("disabled=%q", res.Disabled)
			}
			if res.Config.MaxSize != tc.want {
				t.Fatalf("max_size=%d, want %d", res.Config.MaxSize, tc.want)
			}
			if res.Config.MaxObjectSize != DefaultMaxObjectSize {
				t.Fatalf("unset max_object_size changed: %d", res.Config.MaxObjectSize)
			}
		})
	}
}

// TestC6PREnabledPrecedence covers C6-PR-02..04: Enabled is a normal field and
// the Engine stays non-nil in every valid-but-disabled or enabled case.
func TestC6PREnabledPrecedence(t *testing.T) {
	cases := []struct {
		name string
		src  SetupSources
		env  map[string]string
		want bool
	}{
		{
			name: "C6-PR-02-standalone-false-env-true",
			src:  SetupSources{CLICacheConfig: cf6StandaloneFile(t, prRulesDoc(false, "s", 1))},
			env: map[string]string{
				"TUNNEL_CACHE_ENABLED":   "true",
				"TUNNEL_CACHE_DISK_PATH": t.TempDir(),
			},
			want: true,
		},
		{
			name: "C6-PR-03-standalone-true-env-false",
			src:  SetupSources{CLICacheConfig: cf6StandaloneFile(t, prRulesDoc(true, "s", 1))},
			env:  map[string]string{"TUNNEL_CACHE_ENABLED": "false"},
			want: false,
		},
		{
			name: "C6-PR-04-main-true-env-false",
			src:  SetupSources{MainCacheNode: mainCacheNode(t, prRulesDoc(true, "m", 1))},
			env:  map[string]string{"TUNNEL_CACHE_ENABLED": "false"},
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, _ := prSetup(t, tc.src, tc.env)
			defer prClose(t, res)
			if res.Disabled != "" {
				t.Fatalf("disabled=%q", res.Disabled)
			}
			if res.Engine == nil {
				t.Fatal("valid config must keep a non-nil engine")
			}
			if res.Config.Enabled != tc.want || res.Engine.Enabled() != tc.want {
				t.Fatalf("enabled=%v engine=%v, want %v", res.Config.Enabled, res.Engine.Enabled(), tc.want)
			}
		})
	}
}

// TestC6PR05ExplicitEmptyRulesClear covers C6-PR-05.
func TestC6PR05ExplicitEmptyRulesClear(t *testing.T) {
	main := mainCacheNode(t, prRulesDoc(false, "m", 3))

	t.Run("standalone-empty-list", func(t *testing.T) {
		res, _ := prSetup(t, SetupSources{
			MainCacheNode:  main,
			CLICacheConfig: cf6StandaloneFile(t, "cache:\n  rules: []\n"),
		}, nil)
		defer prClose(t, res)
		if len(res.Config.Rules) != 0 {
			t.Fatalf("rules=%d, want empty", len(res.Config.Rules))
		}
	})

	t.Run("env-empty-list", func(t *testing.T) {
		res, _ := prSetup(t, SetupSources{MainCacheNode: main}, map[string]string{
			"TUNNEL_CACHE_RULES": "[]",
		})
		defer prClose(t, res)
		if len(res.Config.Rules) != 0 {
			t.Fatalf("rules=%d, want empty", len(res.Config.Rules))
		}
	})
}

// TestC6PR06RulesReplace covers C6-PR-06: a standalone rules layer replaces the
// main-config rules wholesale instead of appending.
func TestC6PR06RulesReplace(t *testing.T) {
	res, _ := prSetup(t, SetupSources{
		MainCacheNode:  mainCacheNode(t, prRulesDoc(false, "m", 3)),
		CLICacheConfig: cf6StandaloneFile(t, prRulesDoc(false, "s", 2)),
	}, nil)
	defer prClose(t, res)
	if res.Disabled != "" {
		t.Fatalf("disabled=%q", res.Disabled)
	}
	if len(res.Config.Rules) != 2 || res.Config.Rules[0].Name != "s1" || res.Config.Rules[1].Name != "s2" {
		t.Fatalf("rules=%+v, want standalone s1,s2", res.Config.Rules)
	}
}

// TestC6PR07EnvRulesReplace covers C6-PR-07: env rules replace main rules and
// the combination is not a CFG-004 conflict.
func TestC6PR07EnvRulesReplace(t *testing.T) {
	res, _ := prSetup(t, SetupSources{MainCacheNode: mainCacheNode(t, prRulesDoc(false, "m", 3))}, map[string]string{
		"TUNNEL_CACHE_RULES": prRulesJSON("e", 1),
	})
	defer prClose(t, res)
	if res.Disabled != "" {
		t.Fatalf("disabled=%q, want no conflict", res.Disabled)
	}
	if len(res.Config.Rules) != 1 || res.Config.Rules[0].Name != "e1" {
		t.Fatalf("rules=%+v, want env e1", res.Config.Rules)
	}
}

// TestC6PR08ExplicitFalseAloneNotRequested covers C6-PR-08.
func TestC6PR08ExplicitFalseAloneNotRequested(t *testing.T) {
	res, out := prSetup(t, SetupSources{}, map[string]string{"TUNNEL_CACHE_ENABLED": "false"})
	if res.Requested || res.Engine != nil || res.Disabled != "" {
		t.Fatalf("not requested: %+v", res)
	}
	if out != "" {
		t.Fatalf("not requested must not log: %s", out)
	}
}

// TestC6PR09PayloadDefaultsDisabled covers C6-PR-09.
func TestC6PR09PayloadDefaultsDisabled(t *testing.T) {
	res, _ := prSetup(t, SetupSources{}, map[string]string{"TUNNEL_CACHE_RULES": prRulesJSON("e", 1)})
	defer prClose(t, res)
	if !res.Requested || res.Engine == nil || res.Disabled != "" {
		t.Fatalf("payload source must request a disabled engine: %+v", res)
	}
	if res.Config.Enabled || res.Engine.Enabled() {
		t.Fatal("enabled must stay false when unset")
	}
}

// TestC6RequestedFormula covers the C6-ST Requested contract.
func TestC6RequestedFormula(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"empty", nil, false},
		{"enabled-false", map[string]string{"TUNNEL_CACHE_ENABLED": "false"}, false},
		{"enabled-true", map[string]string{"TUNNEL_CACHE_ENABLED": "true"}, true},
		{"enabled-invalid", map[string]string{"TUNNEL_CACHE_ENABLED": "maybe"}, true},
		{"scalar", map[string]string{"TUNNEL_CACHE_MAX_SIZE": "1GiB"}, true},
		{"rules", map[string]string{"TUNNEL_CACHE_RULES": "[]"}, true},
		{"env-file-selector", map[string]string{"CLOUDFLARED_CACHE_CONFIG": "/tmp/cache.yml"}, true},
		{"whitespace", map[string]string{
			"TUNNEL_CACHE_ENABLED":     " ",
			"TUNNEL_CACHE_MAX_SIZE":    "\t",
			"CLOUDFLARED_CACHE_CONFIG": "\n",
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Requested(envMap(tc.env)); got != tc.want {
				t.Fatalf("Requested = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestC6ST03EnvScalarEndToEnd covers C6-ST-03.
func TestC6ST03EnvScalarEndToEnd(t *testing.T) {
	res, _ := prSetup(t, SetupSources{}, map[string]string{"TUNNEL_CACHE_MAX_SIZE": "1GiB"})
	defer prClose(t, res)
	if !res.Requested || res.Engine == nil || res.Disabled != "" {
		t.Fatalf("scalar payload must request a disabled engine: %+v", res)
	}
	if res.Config.MaxSize != 1<<30 {
		t.Fatalf("max_size=%d", res.Config.MaxSize)
	}
}

// TestC6ST07EmptyStandaloneEndToEnd covers C6-ST-07.
func TestC6ST07EmptyStandaloneEndToEnd(t *testing.T) {
	path := cf6StandaloneFile(t, "")
	res, _ := prSetup(t, SetupSources{}, map[string]string{"CLOUDFLARED_CACHE_CONFIG": path})
	defer prClose(t, res)
	if !res.Requested || res.Engine == nil || res.Disabled != "" {
		t.Fatalf("empty selected file must keep a disabled engine: %+v", res)
	}
	if len(res.Config.Rules) != 0 || res.Config.Enabled {
		t.Fatalf("config=%+v", res.Config)
	}
	if res.Config.Source != "" {
		t.Fatalf("SetupWithSources must not set Config.Source, got %q", res.Config.Source)
	}
}

// TestC6D55EnvInvalidEndToEnd covers C6-D55-04.
func TestC6D55EnvInvalidEndToEnd(t *testing.T) {
	cases := []struct {
		name  string
		env   map[string]string
		value string
		field string
	}{
		{"max_size", map[string]string{"TUNNEL_CACHE_MAX_SIZE": "abc"}, "abc", "max_size"},
		{"enabled", map[string]string{"TUNNEL_CACHE_ENABLED": "maybe"}, "maybe", "enabled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, out := prSetup(t, SetupSources{}, tc.env)
			if !res.Requested {
				t.Fatal("invalid env must still request loading")
			}
			if res.Engine != nil || res.Disabled != DisabledConfigInvalid {
				t.Fatalf("engine=%v disabled=%q", res.Engine, res.Disabled)
			}
			if !strings.Contains(out, `"reason":"config_invalid"`) {
				t.Fatalf("missing config_invalid: %s", out)
			}
			if !strings.Contains(out, `"field":"`+tc.field+`"`) {
				t.Fatalf("missing field %q: %s", tc.field, out)
			}
			if strings.Contains(out, tc.value) {
				t.Fatalf("log leaked %q: %s", tc.value, out)
			}
		})
	}
}

// TestC6D55Priority covers C6-D55-05/06: main -> standalone -> cross-source
// CFG-004 -> env -> validate, with the first failing source deciding reason.
func TestC6D55Priority(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yml")
	validMain := mainCacheNode(t, prRulesDoc(false, "m", 1))
	validStandalone := cf6StandaloneFile(t, prRulesDoc(false, "s", 1))

	t.Run("main-before-unreadable-standalone", func(t *testing.T) {
		res, _ := prSetup(t, SetupSources{
			MainCacheNode:  mainCacheNode(t, "cache: false\n"),
			CLICacheConfig: missing,
		}, nil)
		if res.Disabled != DisabledConfigInvalid {
			t.Fatalf("reason=%q, want main config_invalid before unreadable", res.Disabled)
		}
	})

	t.Run("standalone-before-env-parse", func(t *testing.T) {
		res, _ := prSetup(t, SetupSources{CLICacheConfig: missing}, map[string]string{
			"TUNNEL_CACHE_MAX_SIZE": "abc",
		})
		if res.Disabled != DisabledConfigUnreadable {
			t.Fatalf("reason=%q, want config_unreadable before env error", res.Disabled)
		}
	})

	t.Run("cross-conflict-before-env-parse", func(t *testing.T) {
		res, _ := prSetup(t, SetupSources{CLICacheConfig: validStandalone}, map[string]string{
			"TUNNEL_CACHE_RULES":    "[]",
			"TUNNEL_CACHE_MAX_SIZE": "abc",
		})
		if res.Disabled != DisabledConfigConflict {
			t.Fatalf("reason=%q, want CFG-004 before env parse", res.Disabled)
		}
	})

	t.Run("env-after-valid-sources", func(t *testing.T) {
		res, _ := prSetup(t, SetupSources{
			MainCacheNode:  validMain,
			CLICacheConfig: validStandalone,
		}, map[string]string{"TUNNEL_CACHE_MAX_SIZE": "abc"})
		if res.Disabled != DisabledConfigInvalid {
			t.Fatalf("reason=%q, want env config_invalid", res.Disabled)
		}
	})
}

// TestC6D55DeterministicRepeat proves the same source errors yield the same
// static reason and field on repeated calls.
func TestC6D55DeterministicRepeat(t *testing.T) {
	src := SetupSources{
		MainCacheNode:  mainCacheNode(t, "cache: false\n"),
		CLICacheConfig: filepath.Join(t.TempDir(), "missing.yml"),
	}
	env := map[string]string{"TUNNEL_CACHE_MAX_SIZE": "abc"}
	first, firstLog := prSetup(t, src, env)
	second, secondLog := prSetup(t, src, env)
	if first.Disabled != second.Disabled || first.Engine != nil || second.Engine != nil {
		t.Fatalf("non-deterministic result: %+v vs %+v", first, second)
	}
	if firstLog != secondLog {
		t.Fatalf("non-deterministic logs:\n%s\n---\n%s", firstLog, secondLog)
	}
}

// TestC6D55StoreInitFailed covers C6-D55-07 for the new chain.
func TestC6D55StoreInitFailed(t *testing.T) {
	notADir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, out := prSetup(t, SetupSources{}, map[string]string{
		"TUNNEL_CACHE_RULES":     setupValidRules(),
		"TUNNEL_CACHE_ENABLED":   "true",
		"TUNNEL_CACHE_DISK_PATH": notADir,
	})
	if res.Disabled != DisabledStoreInitFailed || res.Engine != nil {
		t.Fatalf("engine=%v disabled=%q", res.Engine, res.Disabled)
	}
	if strings.Contains(out, notADir) || !strings.Contains(out, `"reason":"store_init_failed"`) {
		t.Fatalf("bad store WARN: %s", out)
	}
}

// TestC6D55ThreeStates covers C6-D55-08 for the new chain.
func TestC6D55ThreeStates(t *testing.T) {
	t.Run("not_requested", func(t *testing.T) {
		res, _ := prSetup(t, SetupSources{}, nil)
		if res.Requested || res.Engine != nil || res.Disabled != "" {
			t.Fatalf("not requested: %+v", res)
		}
	})
	t.Run("valid_disabled", func(t *testing.T) {
		res, _ := prSetup(t, SetupSources{MainCacheNode: mainCacheNode(t, "cache: {}\n")}, nil)
		defer prClose(t, res)
		if !res.Requested || res.Engine == nil || res.Disabled != "" || res.Engine.Enabled() {
			t.Fatalf("valid disabled: %+v", res)
		}
	})
	t.Run("init_failed", func(t *testing.T) {
		notADir := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		res, _ := prSetup(t, SetupSources{}, map[string]string{
			"TUNNEL_CACHE_RULES":     setupValidRules(),
			"TUNNEL_CACHE_ENABLED":   "true",
			"TUNNEL_CACHE_DISK_PATH": notADir,
		})
		if !res.Requested || res.Engine != nil || res.Disabled != DisabledStoreInitFailed {
			t.Fatalf("init failed: %+v", res)
		}
	})
}

// TestC6MainNodePayload covers main-config payload-source semantics and cache
// subtree error ownership.
func TestC6MainNodePayload(t *testing.T) {
	t.Run("absent-not-requested", func(t *testing.T) {
		res, _ := prSetup(t, SetupSources{}, nil)
		if res.Requested || res.Engine != nil || res.Disabled != "" {
			t.Fatalf("absent cache node must not request: %+v", res)
		}
	})
	t.Run("empty-object-requested-disabled", func(t *testing.T) {
		res, out := prSetup(t, SetupSources{MainCacheNode: mainCacheNode(t, "cache: {}\n")}, nil)
		defer prClose(t, res)
		if !res.Requested || res.Engine == nil || res.Disabled != "" || res.Engine.Enabled() {
			t.Fatalf("cache: {} state: %+v", res)
		}
		if !strings.Contains(out, `"sources":"main"`) {
			t.Fatalf("missing sources=main: %s", out)
		}
	})
	t.Run("null-invalid", func(t *testing.T) {
		res, _ := prSetup(t, SetupSources{MainCacheNode: mainCacheNode(t, "cache: null\n")}, nil)
		if !res.Requested || res.Engine != nil || res.Disabled != DisabledConfigInvalid {
			t.Fatalf("cache: null state: %+v", res)
		}
	})
}

// TestC6SourcesLog proves the static sources list order and that no path or
// value is logged.
func TestC6SourcesLog(t *testing.T) {
	t.Run("all-sources", func(t *testing.T) {
		main := mainCacheNode(t, "cache: {}\n")
		standalone := cf6StandaloneFile(t, "cache: {}\n")
		res, out := prSetup(t, SetupSources{
			MainCacheNode:  main,
			CLICacheConfig: standalone,
		}, map[string]string{"TUNNEL_CACHE_MAX_SIZE": "1GiB"})
		defer prClose(t, res)
		if !strings.Contains(out, `"sources":"main,standalone,env"`) {
			t.Fatalf("missing ordered sources: %s", out)
		}
		if strings.Contains(out, standalone) || strings.Contains(out, "1GiB") {
			t.Fatalf("sources log leaked a path or value: %s", out)
		}
		if strings.Contains(out, `"source":`) {
			t.Fatalf("new chain must not emit legacy source: %s", out)
		}
	})

	t.Run("selector-is-standalone-only", func(t *testing.T) {
		path := cf6StandaloneFile(t, "")
		res, out := prSetup(t, SetupSources{}, map[string]string{"CLOUDFLARED_CACHE_CONFIG": path})
		defer prClose(t, res)
		if !strings.Contains(out, `"sources":"standalone"`) {
			t.Fatalf("selector must not be counted as env: %s", out)
		}
	})

	t.Run("enabled-false-is-env-source", func(t *testing.T) {
		res, out := prSetup(t, SetupSources{MainCacheNode: mainCacheNode(t, "cache: {}\n")}, map[string]string{
			"TUNNEL_CACHE_ENABLED": "false",
		})
		defer prClose(t, res)
		if !strings.Contains(out, `"sources":"main,env"`) {
			t.Fatalf("ENABLED=false must still be an env source: %s", out)
		}
	})
}

// TestC6ApplyLayerDerivedMarkers covers Q6-5: every derived *Set marker follows
// its Optional.Set and is never cleared by later layers.
func TestC6ApplyLayerDerivedMarkers(t *testing.T) {
	var layer ConfigLayer
	layer.MemoryIndexBudget = opt(FlexByteSize(1 << 20))
	layer.Probe.Enabled = opt(false)
	layer.Stale.ServeOnOriginError = opt(false)
	layer.Stale.MaxStale = opt(FlexDuration(0))
	layer.Stale.Allow500 = opt(false)
	layer.Admin.Enabled = opt(false)
	layer.Observability.Metrics = opt(false)
	layer.Observability.XCacheHeader = opt(false)

	cfg := DefaultConfig()
	if err := applyLayer(&cfg, layer); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !cfg.MemoryIndexBudgetSet || !cfg.Probe.EnabledSet || !cfg.Stale.ServeOnOriginErrorSet ||
		!cfg.Stale.MaxStaleSet || !cfg.Stale.Allow500Set || !cfg.Admin.EnabledSet ||
		!cfg.MetricsSet || !cfg.XCacheHeaderSet {
		t.Fatalf("derived markers missing: %+v %+v %+v", cfg.Probe, cfg.Admin, cfg.Stale)
	}

	// A later layer that leaves these fields unset must not clear the markers.
	if err := applyLayer(&cfg, ConfigLayer{MaxSize: opt(FlexByteSize(2 << 30))}); err != nil {
		t.Fatalf("apply second: %v", err)
	}
	if !cfg.MemoryIndexBudgetSet || !cfg.Probe.EnabledSet || !cfg.XCacheHeaderSet {
		t.Fatal("later layer cleared a derived marker")
	}

	fresh := DefaultConfig()
	if err := applyLayer(&fresh, ConfigLayer{}); err != nil {
		t.Fatalf("apply empty: %v", err)
	}
	if fresh.MemoryIndexBudgetSet || fresh.Probe.EnabledSet || fresh.Stale.ServeOnOriginErrorSet ||
		fresh.Stale.MaxStaleSet || fresh.Stale.Allow500Set || fresh.Admin.EnabledSet ||
		fresh.MetricsSet || fresh.XCacheHeaderSet {
		t.Fatal("unset layer must not set derived markers")
	}
}
