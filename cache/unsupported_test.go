package cache

// F1-B.2: D55/PD-07 coverage for explicitly requested but unimplemented cache
// features. Policy (D1): parse/validation errors take priority; only after a
// successful parse does an explicit unimplemented request disable the cache as
// config_unsupported. Defaults never trigger this.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runUnsupportedSetup(t *testing.T, env map[string]string) (SetupResult, string) {
	t.Helper()
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	log, buf := setupLogger()
	res := Setup(context.Background(), *log, setupGetenv(env))
	return res, buf.String()
}

func writeTempYAML(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cache.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write yaml: %v", err)
	}
	return path
}

func assertUnsupported(t *testing.T, res SetupResult, logOut string, feature UnsupportedFeature) {
	t.Helper()
	if res.Engine != nil {
		t.Fatalf("unsupported config must not inject an engine, got %v", res.Engine)
	}
	if res.Disabled != DisabledConfigUnsupported {
		t.Fatalf("reason=%q, want %q", res.Disabled, DisabledConfigUnsupported)
	}
	if !strings.Contains(logOut, `"reason":"config_unsupported"`) {
		t.Fatalf("missing reason=config_unsupported: %s", logOut)
	}
	if !strings.Contains(logOut, `"feature":"`+string(feature)+`"`) {
		t.Fatalf("missing feature=%q: %s", feature, logOut)
	}
}

func assertNotDisabled(t *testing.T, res SetupResult) {
	t.Helper()
	if res.Disabled != "" {
		t.Fatalf("must not disable cache, reason=%q", res.Disabled)
	}
	if res.Engine == nil {
		t.Fatal("valid config must keep a non-nil engine")
	}
}

func TestF1B2UnsupportedProbeGlobal(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES":         setupValidRules(),
		"TUNNEL_CACHE_ENABLED":       "true",
		"TUNNEL_CACHE_PROBE_ENABLED": "true",
	})
	assertUnsupported(t, res, out, FeatureProbe)
}

// TestF1B2UnsupportedProbeRule also serves as the F1-B.2 prerequisite: a rule
// probe can be enabled independently while the global probe stays off, and
// FromEnv still succeeds (Config.Validate does not validate Rule.Probe).
func TestF1B2UnsupportedProbeRule(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES": `[{"name":"r","path_prefix":"/r/","probe":{"enabled":true}}]`,
	})
	assertUnsupported(t, res, out, FeatureProbe)

	if res.Config.Probe.Enabled || res.Config.Probe.EnabledSet {
		t.Fatalf("global probe must stay unset, got %+v", res.Config.Probe)
	}
	if len(res.Config.Rules) != 1 {
		t.Fatalf("rules=%d, want 1", len(res.Config.Rules))
	}
	rp := res.Config.Rules[0].Probe
	if rp == nil || !rp.EnabledSet || !rp.Enabled {
		t.Fatalf("rule probe not parsed as explicit enabled: %+v", rp)
	}
}

func TestF1B2ProbeEnabledWithoutCacheEnabledStaysInvalid(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES":         setupValidRules(),
		"TUNNEL_CACHE_PROBE_ENABLED": "true",
	})
	if res.Disabled != DisabledConfigInvalid {
		t.Fatalf("reason=%q, want %q", res.Disabled, DisabledConfigInvalid)
	}
	if strings.Contains(out, `"reason":"config_unsupported"`) {
		t.Fatalf("parse error must win over unsupported: %s", out)
	}
}

func TestF1B2UnsupportedAdminDefault(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES":         setupValidRules(),
		"TUNNEL_CACHE_ADMIN_ENABLED": "true",
	})
	assertUnsupported(t, res, out, FeatureAdmin)
}

func TestF1B2AdminNonLoopbackWithoutTokenStaysInvalid(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES":         setupValidRules(),
		"TUNNEL_CACHE_ADMIN_ENABLED": "true",
		"TUNNEL_CACHE_ADMIN_LISTEN":  "0.0.0.0:8080",
	})
	if res.Disabled != DisabledConfigInvalid {
		t.Fatalf("reason=%q, want %q", res.Disabled, DisabledConfigInvalid)
	}
	if strings.Contains(out, `"reason":"config_unsupported"`) {
		t.Fatalf("parse error must win over unsupported: %s", out)
	}
}

func TestF1B2UnsupportedXCacheHeader(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES":          setupValidRules(),
		"TUNNEL_CACHE_X_CACHE_HEADER": "true",
	})
	assertUnsupported(t, res, out, FeatureXCacheHeader)
}

func TestF1B2UnsupportedMemoryIndexBudget(t *testing.T) {
	for _, value := range []string{"1MiB", "32MiB"} {
		t.Run(value, func(t *testing.T) {
			res, out := runUnsupportedSetup(t, map[string]string{
				"TUNNEL_CACHE_RULES":               setupValidRules(),
				"TUNNEL_CACHE_MEMORY_INDEX_BUDGET": value,
			})
			assertUnsupported(t, res, out, FeatureMemoryIndexBudget)
		})
	}
}

func TestF1B2UnsupportedStaleServeOnOriginError(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES":                setupValidRules(),
		"TUNNEL_CACHE_SERVE_STALE_ON_ERROR": "true",
	})
	assertUnsupported(t, res, out, FeatureStaleServeOnOriginErr)
}

func TestF1B2UnsupportedStaleMaxStaleZero(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES":     setupValidRules(),
		"TUNNEL_CACHE_MAX_STALE": "0",
	})
	assertUnsupported(t, res, out, FeatureStaleMaxStale)
}

func TestF1B2UnsupportedStaleAllow500(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES":              setupValidRules(),
		"TUNNEL_CACHE_ALLOW_STALE_ON_500": "true",
	})
	assertUnsupported(t, res, out, FeatureStaleAllow500)
}

func TestF1B2UnsupportedAllowCookiePublic(t *testing.T) {
	cfgPath := writeTempYAML(t, `cache:
  rules:
    - name: r
      match:
        path_prefixes: ["/r/"]
      cache:
        allow_cookie_public: true
`)
	res, out := runUnsupportedSetup(t, map[string]string{"CLOUDFLARED_CACHE_CONFIG": cfgPath})
	assertUnsupported(t, res, out, FeatureAllowCookiePublic)
}

func TestF1B2UnsupportedAssumePublicMedia(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		res, out := runUnsupportedSetup(t, map[string]string{
			"TUNNEL_CACHE_RULES": `[{"name":"r","path_prefix":"/r/","assume_public_media":true}]`,
		})
		assertUnsupported(t, res, out, FeatureAssumePublicMedia)
	})
	t.Run("yaml", func(t *testing.T) {
		cfgPath := writeTempYAML(t, `cache:
  rules:
    - name: r
      match:
        path_prefixes: ["/r/"]
      cache:
        assume_public_media: true
`)
		res, out := runUnsupportedSetup(t, map[string]string{"CLOUDFLARED_CACHE_CONFIG": cfgPath})
		assertUnsupported(t, res, out, FeatureAssumePublicMedia)
	})
}

func TestF1B2UnsupportedCloudflareTTL(t *testing.T) {
	t.Run("env_simple", func(t *testing.T) {
		res, out := runUnsupportedSetup(t, map[string]string{
			"TUNNEL_CACHE_ENABLED":        "true",
			"TUNNEL_CACHE_PATH_PREFIXES":  "/r/",
			"TUNNEL_CACHE_CLOUDFLARE_TTL": "1h",
		})
		assertUnsupported(t, res, out, FeatureCloudflareTTL)
	})
	t.Run("json", func(t *testing.T) {
		res, out := runUnsupportedSetup(t, map[string]string{
			"TUNNEL_CACHE_RULES": `[{"name":"r","path_prefix":"/r/","cloudflare_ttl":"1h"}]`,
		})
		assertUnsupported(t, res, out, FeatureCloudflareTTL)
	})
}

func TestF1B2UnsupportedAnonymousOnlyFalse(t *testing.T) {
	t.Run("env_simple", func(t *testing.T) {
		res, out := runUnsupportedSetup(t, map[string]string{
			"TUNNEL_CACHE_ENABLED":        "true",
			"TUNNEL_CACHE_PATH_PREFIXES":  "/r/",
			"TUNNEL_CACHE_ANONYMOUS_ONLY": "false",
		})
		assertUnsupported(t, res, out, FeatureAnonymousOnlyDisabled)
	})
	t.Run("json", func(t *testing.T) {
		res, out := runUnsupportedSetup(t, map[string]string{
			"TUNNEL_CACHE_RULES": `[{"name":"r","path_prefix":"/r/","anonymous_only":false}]`,
		})
		assertUnsupported(t, res, out, FeatureAnonymousOnlyDisabled)
	})
	t.Run("yaml", func(t *testing.T) {
		cfgPath := writeTempYAML(t, `cache:
  rules:
    - name: r
      match:
        path_prefixes: ["/r/"]
      cache:
        anonymous_only: false
`)
		res, out := runUnsupportedSetup(t, map[string]string{"CLOUDFLARED_CACHE_CONFIG": cfgPath})
		assertUnsupported(t, res, out, FeatureAnonymousOnlyDisabled)
	})
}

func TestF1B2MetricsStillClassified(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES":   setupValidRules(),
		"TUNNEL_CACHE_METRICS": "true",
	})
	assertUnsupported(t, res, out, FeatureMetrics)
}

func TestF1B2DefaultsDoNotTriggerUnsupported(t *testing.T) {
	res, _ := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES": setupValidRules(),
	})
	assertNotDisabled(t, res)
	if f, ok := ExplicitUnsupported(res.Config); ok {
		t.Fatalf("defaults must not trigger unsupported, got feature=%q", f)
	}
}

func TestF1B2ExplicitNonRequestingValuesDoNotTrigger(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"probe_false", map[string]string{"TUNNEL_CACHE_RULES": setupValidRules(), "TUNNEL_CACHE_PROBE_ENABLED": "false"}},
		{"admin_false", map[string]string{"TUNNEL_CACHE_RULES": setupValidRules(), "TUNNEL_CACHE_ADMIN_ENABLED": "false"}},
		{"x_cache_header_false", map[string]string{"TUNNEL_CACHE_RULES": setupValidRules(), "TUNNEL_CACHE_X_CACHE_HEADER": "false"}},
		{"metrics_false", map[string]string{"TUNNEL_CACHE_RULES": setupValidRules(), "TUNNEL_CACHE_METRICS": "false"}},
		{"stale_serve_false", map[string]string{"TUNNEL_CACHE_RULES": setupValidRules(), "TUNNEL_CACHE_SERVE_STALE_ON_ERROR": "false"}},
		{"stale_allow500_false", map[string]string{"TUNNEL_CACHE_RULES": setupValidRules(), "TUNNEL_CACHE_ALLOW_STALE_ON_500": "false"}},
		{"anonymous_only_true", map[string]string{"TUNNEL_CACHE_RULES": `[{"name":"r","path_prefix":"/r/","anonymous_only":true}]`}},
		{"assume_public_media_false", map[string]string{"TUNNEL_CACHE_RULES": `[{"name":"r","path_prefix":"/r/","assume_public_media":false}]`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, _ := runUnsupportedSetup(t, tc.env)
			assertNotDisabled(t, res)
		})
	}

	t.Run("allow_cookie_public_false_yaml", func(t *testing.T) {
		cfgPath := writeTempYAML(t, `cache:
  rules:
    - name: r
      match:
        path_prefixes: ["/r/"]
      cache:
        allow_cookie_public: false
`)
		res, _ := runUnsupportedSetup(t, map[string]string{"CLOUDFLARED_CACHE_CONFIG": cfgPath})
		assertNotDisabled(t, res)
	})
}

func TestF1B2ParseErrorBeatsUnsupported(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{
			name: "invalid_json",
			env: map[string]string{
				"TUNNEL_CACHE_RULES":          "{not json",
				"TUNNEL_CACHE_X_CACHE_HEADER": "true",
			},
		},
		{
			name: "invalid_value",
			env: map[string]string{
				"TUNNEL_CACHE_RULES":          setupValidRules(),
				"TUNNEL_CACHE_MAX_SIZE":       "abc",
				"TUNNEL_CACHE_X_CACHE_HEADER": "true",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, out := runUnsupportedSetup(t, tc.env)
			if res.Disabled != DisabledConfigInvalid {
				t.Fatalf("reason=%q, want %q", res.Disabled, DisabledConfigInvalid)
			}
			if strings.Contains(out, `"reason":"config_unsupported"`) {
				t.Fatalf("parse error must win: %s", out)
			}
		})
	}
}

func TestF1B2ExplicitUnsupportedOrder(t *testing.T) {
	t.Run("config_level_before_rules", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.XCacheHeaderSet, cfg.XCacheHeader = true, true
		cfg.Rules = []Rule{{Probe: &ProbeConfig{EnabledSet: true, Enabled: true}}}
		if f, ok := ExplicitUnsupported(cfg); !ok || f != FeatureXCacheHeader {
			t.Fatalf("got (%q,%v), want x_cache_header", f, ok)
		}
	})

	t.Run("config_level_fixed_order", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Stale.MaxStaleSet = true
		cfg.MemoryIndexBudgetSet = true
		cfg.XCacheHeaderSet, cfg.XCacheHeader = true, true
		if f, ok := ExplicitUnsupported(cfg); !ok || f != FeatureXCacheHeader {
			t.Fatalf("got (%q,%v), want x_cache_header", f, ok)
		}
	})

	t.Run("probe_first", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Probe.EnabledSet, cfg.Probe.Enabled = true, true
		cfg.Admin.EnabledSet, cfg.Admin.Enabled = true, true
		if f, ok := ExplicitUnsupported(cfg); !ok || f != FeatureProbe {
			t.Fatalf("got (%q,%v), want probe", f, ok)
		}
	})

	t.Run("rules_in_order", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Rules = []Rule{
			{AssumePublicMediaSet: true, AssumePublicMedia: true},
			{CloudflareTTL: "1h"},
		}
		if f, ok := ExplicitUnsupported(cfg); !ok || f != FeatureAssumePublicMedia {
			t.Fatalf("got (%q,%v), want assume_public_media (first rule)", f, ok)
		}
	})

	t.Run("anonymous_only_disabled", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Rules = []Rule{
			{},
			{AnonymousOnlySet: true, AnonymousOnly: false},
		}
		if f, ok := ExplicitUnsupported(cfg); !ok || f != FeatureAnonymousOnlyDisabled {
			t.Fatalf("got (%q,%v), want anonymous_only_false", f, ok)
		}
	})

	t.Run("none", func(t *testing.T) {
		if f, ok := ExplicitUnsupported(DefaultConfig()); ok {
			t.Fatalf("defaults must not trigger, got %q", f)
		}
	})
}

func TestF1B2SetupMultipleUnsupportedLogsFixedFeature(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES":               `[{"name":"r","path_prefix":"/r/","assume_public_media":true}]`,
		"TUNNEL_CACHE_X_CACHE_HEADER":      "true",
		"TUNNEL_CACHE_MAX_STALE":           "0",
		"TUNNEL_CACHE_MEMORY_INDEX_BUDGET": "1MiB",
	})
	assertUnsupported(t, res, out, FeatureXCacheHeader)
}
