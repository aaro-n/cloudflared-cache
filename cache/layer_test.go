package cache

// Formal tests for the D43 config-layer mechanism: ConfigLayer parsing
// (strict, scoped to the cache config subtree) and layered merge into the
// value-field runtime Config. Ruling: docs/decisions.md D43 (Accepted).

import (
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func opt[T any](v T) Optional[T] { return Optional[T]{Set: true, Value: v} }

// ---------- reflection sync between ConfigLayer and Config ----------

var layerTestLeafStructs = map[reflect.Type]bool{
	reflect.TypeOf(Rate{}): true,
}

func isOptionalLayerType(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t.NumField() == 2 &&
		t.Field(0).Name == "Set" && t.Field(0).Type.Kind() == reflect.Bool &&
		t.Field(1).Name == "Value"
}

func leafPaths(ty reflect.Type, prefix string, out map[string]bool, skip map[string]bool) {
	for i := 0; i < ty.NumField(); i++ {
		f := ty.Field(i)
		if skip[f.Name] || (f.Type.Kind() == reflect.Bool && strings.HasSuffix(f.Name, "Set")) {
			continue
		}
		p := f.Name
		if prefix != "" {
			p = prefix + "." + f.Name
		}
		// ConfigLayer groups observability fields to match the YAML schema;
		// Config holds them flat. Treat the group as transparent.
		if f.Name == "Observability" {
			leafPaths(f.Type, prefix, out, skip)
			continue
		}
		if isOptionalLayerType(f.Type) {
			out[p] = true
			continue
		}
		if f.Type.Kind() == reflect.Struct && !layerTestLeafStructs[f.Type] {
			leafPaths(f.Type, p, out, skip)
			continue
		}
		out[p] = true
	}
}

func TestLayerConfigFieldSync(t *testing.T) {
	cfgPaths := map[string]bool{}
	leafPaths(reflect.TypeOf(Config{}), "", cfgPaths, map[string]bool{"EnabledSet": true, "MetricsSet": true, "Source": true, "Warnings": true})
	layerPaths := map[string]bool{}
	leafPaths(reflect.TypeOf(ConfigLayer{}), "", layerPaths, nil)

	var cfgList, layerList []string
	for p := range cfgPaths {
		cfgList = append(cfgList, p)
	}
	for p := range layerPaths {
		layerList = append(layerList, p)
	}
	sort.Strings(cfgList)
	sort.Strings(layerList)

	var missingInLayer, missingInCfg []string
	for _, p := range cfgList {
		if !layerPaths[p] {
			missingInLayer = append(missingInLayer, p)
		}
	}
	for _, p := range layerList {
		if !cfgPaths[p] {
			missingInCfg = append(missingInCfg, p)
		}
	}
	if len(missingInLayer) > 0 || len(missingInCfg) > 0 {
		t.Fatalf("ConfigLayer/Config field drift: missing in layer=%v missing in config=%v", missingInLayer, missingInCfg)
	}
}

// ---------- layered merge (Apply) ----------

func TestApplyLayerSingleFieldOverride(t *testing.T) {
	cfg := DefaultConfig()
	layer := ConfigLayer{MaxSize: opt(FlexByteSize(5 << 30))}
	if err := applyLayer(&cfg, layer); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if cfg.MaxSize != 5<<30 {
		t.Fatalf("max_size=%d", cfg.MaxSize)
	}
	if cfg.MaxObjectSize != DefaultMaxObjectSize {
		t.Fatalf("unset field changed: max_object_size=%d", cfg.MaxObjectSize)
	}
	if cfg.Enabled {
		t.Fatal("unset enabled changed")
	}
}

func TestApplyLayerExplicitFalse(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	layer := ConfigLayer{Enabled: opt(false)}
	if err := applyLayer(&cfg, layer); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if cfg.Enabled {
		t.Fatal("explicit false must override")
	}
}

func TestApplyLayerRulesSemantics(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Rules = []Rule{baseRule()}

	// Unset inherits.
	if err := applyLayer(&cfg, ConfigLayer{}); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(cfg.Rules) != 1 {
		t.Fatalf("unset rules must inherit, got %d", len(cfg.Rules))
	}

	// Explicit empty list clears.
	if err := applyLayer(&cfg, ConfigLayer{Rules: opt([]Rule{})}); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(cfg.Rules) != 0 {
		t.Fatalf("explicit empty rules must clear, got %d", len(cfg.Rules))
	}

	// Non-empty replaces entirely (never appends).
	r2 := baseRule()
	r2.Name = "r2"
	if err := applyLayer(&cfg, ConfigLayer{Rules: opt([]Rule{r2})}); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(cfg.Rules) != 1 || cfg.Rules[0].Name != "r2" {
		t.Fatalf("rules must be replaced wholesale, got %+v", cfg.Rules)
	}
}

func TestApplyLayerChain(t *testing.T) {
	cfg := DefaultConfig()
	low := ConfigLayer{MaxSize: opt(FlexByteSize(3 << 30)), Enabled: opt(true)}
	high := ConfigLayer{MaxSize: opt(FlexByteSize(1 << 30))}
	if err := applyLayer(&cfg, low); err != nil {
		t.Fatalf("apply low: %v", err)
	}
	if err := applyLayer(&cfg, high); err != nil {
		t.Fatalf("apply high: %v", err)
	}
	if cfg.MaxSize != 1<<30 {
		t.Fatalf("higher layer must win, max_size=%d", cfg.MaxSize)
	}
	if !cfg.Enabled {
		t.Fatal("lower layer value must survive when higher leaves it unset")
	}
}

// ---------- strict YAML layer parsing ----------

func TestParseYAMLLayerCases(t *testing.T) {
	cases := []struct {
		name    string
		doc     string
		wantErr string
		check   func(*testing.T, ConfigLayer)
	}{
		{"empty-file", "", "", func(t *testing.T, l ConfigLayer) {
			if l.Enabled.Set || l.Rules.Set {
				t.Fatal("empty file must yield an unset layer")
			}
		}},
		{"empty-object", "cache: {}\n", "", func(t *testing.T, l ConfigLayer) {
			if l.Enabled.Set {
				t.Fatal("empty object must yield an unset layer")
			}
		}},
		{"explicit-false", "cache:\n  enabled: false\n", "", func(t *testing.T, l ConfigLayer) {
			if !l.Enabled.Set || l.Enabled.Value {
				t.Fatal("enabled: false must be Set=false-value")
			}
		}},
		{"explicit-zero-size", "cache:\n  max_size: 0\n", "", func(t *testing.T, l ConfigLayer) {
			if !l.MaxSize.Set || l.MaxSize.Value != 0 {
				t.Fatal("max_size: 0 must be Set with value 0")
			}
		}},
		{"duration-d-suffix", "cache:\n  defaults:\n    ttl: 1d\n", "", func(t *testing.T, l ConfigLayer) {
			if !l.Defaults.TTL.Set || time.Duration(l.Defaults.TTL.Value) != 24*time.Hour {
				t.Fatalf("ttl 1d: %+v", l.Defaults.TTL)
			}
		}},
		{"rate-parsing", "cache:\n  probe:\n    rate: 2/min\n", "", func(t *testing.T, l ConfigLayer) {
			want := Rate{Count: 2, Per: time.Minute}
			if !l.Probe.Rate.Set || l.Probe.Rate.Value != want {
				t.Fatalf("rate: %+v", l.Probe.Rate)
			}
		}},
		{"rules-empty-list", "cache:\n  rules: []\n", "", func(t *testing.T, l ConfigLayer) {
			if !l.Rules.Set || len(l.Rules.Value) != 0 {
				t.Fatal("rules: [] must be an explicit empty list")
			}
		}},
		{"nested-sets", "cache:\n  stale:\n    max_stale: 5m\n  observability:\n    metrics: false\n", "", func(t *testing.T, l ConfigLayer) {
			if !l.Stale.MaxStale.Set || time.Duration(l.Stale.MaxStale.Value) != 5*time.Minute {
				t.Fatalf("stale.max_stale: %+v", l.Stale.MaxStale)
			}
			if !l.Observability.Metrics.Set || l.Observability.Metrics.Value {
				t.Fatal("observability.metrics must be Set=false")
			}
		}},
		{"rules-null", "cache:\n  rules: null\n", "null is not allowed", nil},
		{"rules-null-element", "cache:\n  rules:\n    - null\n", "null is not allowed", nil},
		{"bare-probe-null", "cache:\n  probe:\n", "null is not allowed", nil},
		{"upper-case-key", "cache:\n  Enabled: true\n", "canonical lowercase", nil},
		{"upper-case-nested", "cache:\n  stale:\n    Max_Stale: 5m\n", "canonical lowercase", nil},
		{"unknown-field", "cache:\n  bogus: 1\n", "not found", nil},
		{"duplicate-key", "cache:\n  enabled: true\n  enabled: false\n", "duplicate", nil},
		{"type-error", "cache:\n  enabled: \"true\"\n", "cannot unmarshal", nil},
		{"alias-rejected", "cache:\n  enabled: &a true\n  observability:\n    redact_host: *a\n", "alias", nil},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			layer, err := ParseYAMLLayer([]byte(tc.doc))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.check != nil {
				tc.check(t, layer)
			}
		})
	}
}

func TestParseYAMLLayerRuleElement(t *testing.T) {
	doc := `cache:
  enabled: true
  rules:
    - name: assets
      match:
        hosts: [Example.COM]
        path_prefixes: [assets]
      cache:
        enabled: true
        ttl: 5m
        ignore_origin_no_cache: true
`
	layer, err := ParseYAMLLayer([]byte(doc))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !layer.Rules.Set || len(layer.Rules.Value) != 1 {
		t.Fatalf("rules: %+v", layer.Rules)
	}
	r := layer.Rules.Value[0]
	if r.Name != "assets" || len(r.Hosts) != 1 || r.Hosts[0] != "example.com" ||
		len(r.PathPrefixes) != 1 || r.PathPrefixes[0] != "/assets" {
		t.Fatalf("rule mismatch: %+v", r)
	}
	if r.TTL == nil || *r.TTL != 5*time.Minute || !r.IgnoreOriginNoCache {
		t.Fatalf("policy mismatch: %+v", r)
	}

	// Unknown key inside a rule object must be rejected too.
	bad := doc + "      bogus: 1\n"
	if _, err := ParseYAMLLayer([]byte(bad)); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unknown rule field must fail, got %v", err)
	}
}

func TestParseYAMLLayerApplyEndToEnd(t *testing.T) {
	doc := `cache:
  enabled: true
  directory: /tmp/cache-e2e
  max_size: 1GiB
  defaults:
    ttl: 1d
  rules:
    - name: assets
      match:
        path_prefixes: ["/assets/"]
      cache:
        enabled: true
        ttl: 5m
`
	layer, err := ParseYAMLLayer([]byte(doc))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cfg := DefaultConfig()
	if err := applyLayer(&cfg, layer); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !cfg.Enabled || cfg.DiskPath != "/tmp/cache-e2e" || cfg.MaxSize != 1<<30 {
		t.Fatalf("global fields: %+v", cfg)
	}
	if cfg.Defaults.TTL != 24*time.Hour {
		t.Fatalf("defaults.ttl=%v", cfg.Defaults.TTL)
	}
	if len(cfg.Rules) != 1 || cfg.Rules[0].Name != "assets" || cfg.Rules[0].TTL == nil || *cfg.Rules[0].TTL != 5*time.Minute {
		t.Fatalf("rules: %+v", cfg.Rules)
	}
}
