package cache

// F1-B.2 source-coverage tests: prove that explicit-setting markers set on the
// real YAML/JSON config entry paths actually reach Setup, and pin the accepted
// source difference that allow_cookie_public is YAML-rules-only. Test-only; no
// production behavior is changed here.

import (
	"strings"
	"testing"
)

// yamlBase is a minimal valid cache config (rules only, cache disabled).
const yamlBase = `cache:
  rules:
    - name: r
      match:
        path_prefixes: ["/r/"]
`

func TestF1B2UnsupportedConfigLevelYAML(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		feature UnsupportedFeature
	}{
		{
			name: "x_cache_header",
			yaml: yamlBase + `  observability:
    x_cache_header: true
`,
			feature: FeatureXCacheHeader,
		},
		{
			name: "metrics",
			yaml: yamlBase + `  observability:
    metrics: true
`,
			feature: FeatureMetrics,
		},
		{
			name: "stale_serve_on_origin_error",
			yaml: yamlBase + `  stale:
    serve_on_origin_error: true
`,
			feature: FeatureStaleServeOnOriginErr,
		},
		{
			name: "stale_max_stale_zero",
			yaml: yamlBase + `  stale:
    max_stale: "0"
`,
			feature: FeatureStaleMaxStale,
		},
		{
			name: "stale_allow_500",
			yaml: yamlBase + `  stale:
    allow_500: true
`,
			feature: FeatureStaleAllow500,
		},
		{
			name: "memory_index_budget",
			yaml: yamlBase + `  memory_index_budget: 1MiB
`,
			feature: FeatureMemoryIndexBudget,
		},
		{
			name: "probe_enabled",
			// probe.enabled requires cache.enabled, so this case enables the
			// cache; Setup still returns before New/Open on unsupported.
			yaml: `cache:
  enabled: true
  rules:
    - name: r
      match:
        path_prefixes: ["/r/"]
  probe:
    enabled: true
`,
			feature: FeatureProbe,
		},
		{
			name: "admin_enabled",
			yaml: yamlBase + `  admin:
    enabled: true
`,
			feature: FeatureAdmin,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath := writeTempYAML(t, tc.yaml)
			res, out := runUnsupportedSetup(t, map[string]string{"CLOUDFLARED_CACHE_CONFIG": cfgPath})
			assertUnsupported(t, res, out, tc.feature)
		})
	}
}

func TestF1B2UnsupportedProbeRuleYAML(t *testing.T) {
	cfgPath := writeTempYAML(t, `cache:
  rules:
    - name: r
      match:
        path_prefixes: ["/r/"]
      cache:
        probe:
          enabled: true
`)
	res, out := runUnsupportedSetup(t, map[string]string{"CLOUDFLARED_CACHE_CONFIG": cfgPath})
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

// TestF1B2JSONAllowCookiePublicRejected pins the accepted source difference:
// allow_cookie_public is expressible only in YAML rules, not in rules JSON.
// The JSON parser rejects unknown fields, so this must be config_invalid, not a
// silent ignore and not config_unsupported.
func TestF1B2JSONAllowCookiePublicRejected(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES": `[{"name":"r","path_prefix":"/r/","allow_cookie_public":true}]`,
	})
	if res.Disabled != DisabledConfigInvalid {
		t.Fatalf("reason=%q, want %q", res.Disabled, DisabledConfigInvalid)
	}
	if strings.Contains(out, `"reason":"config_unsupported"`) {
		t.Fatalf("unknown JSON field must be a parse error, not unsupported: %s", out)
	}
}

// TestF1B2ValidationErrorBeatsUnsupportedCombos covers D1 boundary combinations:
// an explicit unimplemented request that also fails Validate stays config_invalid.
func TestF1B2ValidationErrorBeatsUnsupportedCombos(t *testing.T) {
	t.Run("assume_public_media_without_anonymous_only", func(t *testing.T) {
		res, out := runUnsupportedSetup(t, map[string]string{
			"TUNNEL_CACHE_RULES": `[{"name":"r","path_prefix":"/r/","assume_public_media":true,"anonymous_only":false}]`,
		})
		assertInvalidNotUnsupported(t, res, out)
	})

	t.Run("memory_index_budget_zero", func(t *testing.T) {
		res, out := runUnsupportedSetup(t, map[string]string{
			"TUNNEL_CACHE_RULES":               setupValidRules(),
			"TUNNEL_CACHE_MEMORY_INDEX_BUDGET": "0",
		})
		assertInvalidNotUnsupported(t, res, out)
	})

	t.Run("negative_max_stale", func(t *testing.T) {
		res, out := runUnsupportedSetup(t, map[string]string{
			"TUNNEL_CACHE_RULES":     setupValidRules(),
			"TUNNEL_CACHE_MAX_STALE": "-1s",
		})
		assertInvalidNotUnsupported(t, res, out)
	})

	t.Run("probe_enabled_without_cache_enabled", func(t *testing.T) {
		res, out := runUnsupportedSetup(t, map[string]string{
			"TUNNEL_CACHE_RULES":         setupValidRules(),
			"TUNNEL_CACHE_PROBE_ENABLED": "true",
		})
		assertInvalidNotUnsupported(t, res, out)
	})
}

func assertInvalidNotUnsupported(t *testing.T, res SetupResult, logOut string) {
	t.Helper()
	if res.Disabled != DisabledConfigInvalid {
		t.Fatalf("reason=%q, want %q", res.Disabled, DisabledConfigInvalid)
	}
	if strings.Contains(logOut, `"reason":"config_unsupported"`) {
		t.Fatalf("validation error must win over unsupported: %s", logOut)
	}
}

// TestF1B2UnsupportedOnlyEnvNotRequested pins the C6-ST/CFG6-04 payload-source
// semantics: a whitelist env setting requests loading even when it only proves
// an unimplemented feature.
func TestF1B2UnsupportedOnlyEnvNotRequested(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_X_CACHE_HEADER": "true",
	})
	if !res.Requested {
		t.Fatal("whitelist env setting is a payload source and must request loading")
	}
	assertUnsupported(t, res, out, FeatureXCacheHeader)
}
