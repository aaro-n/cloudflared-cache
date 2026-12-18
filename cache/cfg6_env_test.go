package cache

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// C6-ST / env layer tests for T-CFG6-4 (docs/review/cfg006-test-plan.md §2 G;
// design §3.1, §3.1.1, §5.2). Requested combination, Engine three-state and
// end-to-end D55 downgrade belong to T-CFG6-6.

// envWhitelist is the exact 46-key non-ENABLED whitelist from design §3.1.1.
func envWhitelist() []string {
	return []string{
		// storage / sizes
		"TUNNEL_CACHE_DISK_PATH", "TUNNEL_CACHE_DIRECTORY", "TUNNEL_CACHE_MAX_SIZE",
		"TUNNEL_CACHE_MAX_OBJECT_SIZE", "TUNNEL_CACHE_MIN_FREE_BYTES",
		"TUNNEL_CACHE_MEMORY_INDEX_BUDGET", "TUNNEL_CACHE_DURABILITY",
		// defaults
		"TUNNEL_CACHE_DEFAULT_TTL", "TUNNEL_CACHE_DEFAULT_GRACE", "TUNNEL_CACHE_DEFAULT_KEEP",
		// probe
		"TUNNEL_CACHE_PROBE_ENABLED", "TUNNEL_CACHE_PROBE_SCHEDULER",
		"TUNNEL_CACHE_PROBE_SCAN_INTERVAL", "TUNNEL_CACHE_PROBE_MIN_INTERVAL",
		"TUNNEL_CACHE_PROBE_MAX_INTERVAL", "TUNNEL_CACHE_PROBE_TIMEOUT",
		"TUNNEL_CACHE_PROBE_BACKOFF_MIN", "TUNNEL_CACHE_PROBE_BACKOFF_MAX",
		"TUNNEL_CACHE_PROBE_CONCURRENCY", "TUNNEL_CACHE_PROBE_RATE",
		"TUNNEL_CACHE_PROBE_MAX_DOWNLOAD", "TUNNEL_CACHE_NOT_FOUND_RECHECK",
		"TUNNEL_CACHE_NOT_FOUND_CONFIRMATIONS",
		// stale
		"TUNNEL_CACHE_SERVE_STALE_ON_ERROR", "TUNNEL_CACHE_ALLOW_STALE_ON_500",
		"TUNNEL_CACHE_MAX_STALE",
		// admin / observability
		"TUNNEL_CACHE_ADMIN_ENABLED", "TUNNEL_CACHE_ADMIN_LISTEN",
		"TUNNEL_CACHE_ADMIN_TOKEN_FILE", "TUNNEL_CACHE_METRICS",
		"TUNNEL_CACHE_X_CACHE_HEADER", "TUNNEL_CACHE_STATUS_HEADER",
		"TUNNEL_CACHE_REDACT_HOST",
		// rules
		"TUNNEL_CACHE_RULES", "TUNNEL_CACHE_RULES_FILE", "TUNNEL_CACHE_HOSTS",
		"TUNNEL_CACHE_PATH_PREFIXES", "TUNNEL_CACHE_PATHS", "TUNNEL_CACHE_EXTENSIONS",
		"TUNNEL_CACHE_METHODS", "TUNNEL_CACHE_TTL", "TUNNEL_CACHE_GRACE",
		"TUNNEL_CACHE_KEEP", "TUNNEL_CACHE_IGNORE_NO_CACHE", "TUNNEL_CACHE_ANONYMOUS_ONLY",
		"TUNNEL_CACHE_CLOUDFLARE_TTL",
	}
}

func TestC6STHasNonEnabledCacheEnvSetting(t *testing.T) {
	t.Run("C6-ST-01-empty-env", func(t *testing.T) {
		if hasNonEnabledCacheEnvSetting(envMap(nil)) {
			t.Fatal("empty env must not be a payload source")
		}
	})

	t.Run("C6-ST-02-enabled-excluded", func(t *testing.T) {
		for _, v := range []string{"true", "false", "invalid"} {
			if hasNonEnabledCacheEnvSetting(envMap(map[string]string{"TUNNEL_CACHE_ENABLED": v})) {
				t.Fatalf("TUNNEL_CACHE_ENABLED=%q must not be a payload source", v)
			}
		}
	})

	t.Run("C6-ST-04-unknown-and-selector-excluded", func(t *testing.T) {
		if hasNonEnabledCacheEnvSetting(envMap(map[string]string{
			"CLOUDFLARED_CACHE_CONFIG": "/tmp/cache.yml",
			"TUNNEL_CACHE_SAMPLE":      "on",
			"TUNNEL_CACHE_UNKNOWN":     "1",
		})) {
			t.Fatal("unknown TUNNEL_CACHE_* and the file selector must not be payload sources")
		}
	})

	t.Run("whitelist-every-key", func(t *testing.T) {
		keys := envWhitelist()
		if len(keys) != 46 {
			t.Fatalf("whitelist fixture has %d keys, want 46", len(keys))
		}
		for _, key := range keys {
			if !hasNonEnabledCacheEnvSetting(envMap(map[string]string{key: "x"})) {
				t.Fatalf("whitelist key %s must count as payload source", key)
			}
		}
	})

	t.Run("C6-ST-05-whitespace-ignored", func(t *testing.T) {
		m := map[string]string{}
		for _, key := range envWhitelist() {
			m[key] = " \t\n"
		}
		if hasNonEnabledCacheEnvSetting(envMap(m)) {
			t.Fatal("whitespace-only values must not count")
		}
	})

	t.Run("C6-ST-06-invalid-value-still-source", func(t *testing.T) {
		if !hasNonEnabledCacheEnvSetting(envMap(map[string]string{"TUNNEL_CACHE_MAX_SIZE": "abc"})) {
			t.Fatal("non-empty invalid value must still count as payload source")
		}
	})
}

func TestC6STEnvRuleSources(t *testing.T) {
	t.Run("none", func(t *testing.T) {
		got := envRuleSources(envMap(nil))
		if got != (envRuleSourcesResult{}) {
			t.Fatalf("got %+v, want zero", got)
		}
	})
	t.Run("inline", func(t *testing.T) {
		got := envRuleSources(envMap(map[string]string{"TUNNEL_CACHE_RULES": "[]"}))
		want := envRuleSourcesResult{Inline: true}
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})
	t.Run("rules-file", func(t *testing.T) {
		got := envRuleSources(envMap(map[string]string{"TUNNEL_CACHE_RULES_FILE": "/tmp/rules.json"}))
		want := envRuleSourcesResult{RulesFile: true}
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})
	t.Run("simple-each-variable", func(t *testing.T) {
		for _, key := range []string{
			"TUNNEL_CACHE_HOSTS", "TUNNEL_CACHE_PATH_PREFIXES", "TUNNEL_CACHE_PATHS",
			"TUNNEL_CACHE_EXTENSIONS", "TUNNEL_CACHE_METHODS", "TUNNEL_CACHE_TTL",
			"TUNNEL_CACHE_GRACE", "TUNNEL_CACHE_KEEP", "TUNNEL_CACHE_IGNORE_NO_CACHE",
			"TUNNEL_CACHE_ANONYMOUS_ONLY", "TUNNEL_CACHE_CLOUDFLARE_TTL",
		} {
			got := envRuleSources(envMap(map[string]string{key: "v"}))
			want := envRuleSourcesResult{Simple: true}
			if got != want {
				t.Fatalf("%s: got %+v, want %+v", key, got, want)
			}
		}
	})
	t.Run("whitespace-and-selector-ignored", func(t *testing.T) {
		got := envRuleSources(envMap(map[string]string{
			"TUNNEL_CACHE_RULES":          "   ",
			"TUNNEL_CACHE_RULES_FILE":     "\t",
			"TUNNEL_CACHE_PATH_PREFIXES":  " ",
			"CLOUDFLARED_CACHE_CONFIG":    "/tmp/cache.yml",
			"TUNNEL_CACHE_UNKNOWN_SOURCE": "x",
		}))
		if got != (envRuleSourcesResult{}) {
			t.Fatalf("got %+v, want zero", got)
		}
	})
	t.Run("all-three", func(t *testing.T) {
		got := envRuleSources(envMap(map[string]string{
			"TUNNEL_CACHE_RULES":         "[]",
			"TUNNEL_CACHE_RULES_FILE":    "/tmp/r.json",
			"TUNNEL_CACHE_PATH_PREFIXES": "/a/",
		}))
		want := envRuleSourcesResult{Simple: true, Inline: true, RulesFile: true}
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})
}

func TestFromEnvLayerFields(t *testing.T) {
	t.Run("all-fields", func(t *testing.T) {
		env := map[string]string{
			"TUNNEL_CACHE_ENABLED":                 "false",
			"TUNNEL_CACHE_DISK_PATH":               "/tmp/a",
			"TUNNEL_CACHE_DIRECTORY":               "/tmp/b",
			"TUNNEL_CACHE_MAX_SIZE":                "1GiB",
			"TUNNEL_CACHE_MAX_OBJECT_SIZE":         "64MiB",
			"TUNNEL_CACHE_MIN_FREE_BYTES":          "0",
			"TUNNEL_CACHE_MEMORY_INDEX_BUDGET":     "32MiB",
			"TUNNEL_CACHE_DURABILITY":              "FULL",
			"TUNNEL_CACHE_DEFAULT_TTL":             "1h",
			"TUNNEL_CACHE_DEFAULT_GRACE":           "30m",
			"TUNNEL_CACHE_DEFAULT_KEEP":            "24h",
			"TUNNEL_CACHE_PROBE_ENABLED":           "false",
			"TUNNEL_CACHE_PROBE_SCHEDULER":         "EDF",
			"TUNNEL_CACHE_PROBE_SCAN_INTERVAL":     "1m",
			"TUNNEL_CACHE_PROBE_MIN_INTERVAL":      "1s",
			"TUNNEL_CACHE_PROBE_MAX_INTERVAL":      "2s",
			"TUNNEL_CACHE_PROBE_TIMEOUT":           "5s",
			"TUNNEL_CACHE_PROBE_BACKOFF_MIN":       "1s",
			"TUNNEL_CACHE_PROBE_BACKOFF_MAX":       "2s",
			"TUNNEL_CACHE_NOT_FOUND_RECHECK":       "10s",
			"TUNNEL_CACHE_PROBE_CONCURRENCY":       "2",
			"TUNNEL_CACHE_NOT_FOUND_CONFIRMATIONS": "3",
			"TUNNEL_CACHE_PROBE_RATE":              "2/min",
			"TUNNEL_CACHE_PROBE_MAX_DOWNLOAD":      "1MiB",
			"TUNNEL_CACHE_SERVE_STALE_ON_ERROR":    "false",
			"TUNNEL_CACHE_ALLOW_STALE_ON_500":      "false",
			"TUNNEL_CACHE_MAX_STALE":               "0s",
			"TUNNEL_CACHE_ADMIN_ENABLED":           "false",
			"TUNNEL_CACHE_ADMIN_LISTEN":            "127.0.0.1:0",
			"TUNNEL_CACHE_ADMIN_TOKEN_FILE":        "/tmp/token",
			"TUNNEL_CACHE_METRICS":                 "false",
			"TUNNEL_CACHE_X_CACHE_HEADER":          "false",
			"TUNNEL_CACHE_STATUS_HEADER":           "false",
			"TUNNEL_CACHE_REDACT_HOST":             "false",
			"TUNNEL_CACHE_RULES":                   `[{"name":"a","path_prefix":"/a"}]`,
		}
		layer, warnings, err := FromEnvLayer(envMap(env))
		if err != nil {
			t.Fatalf("FromEnvLayer: %v", err)
		}
		if len(warnings) != 0 {
			t.Fatalf("unexpected warnings: %v", warnings)
		}
		want := ConfigLayer{
			Enabled:           opt(false),
			DiskPath:          opt("/tmp/a"),
			MaxSize:           opt(FlexByteSize(1 << 30)),
			MaxObjectSize:     opt(FlexByteSize(64 << 20)),
			MinFreeBytes:      opt(FlexByteSize(0)),
			MemoryIndexBudget: opt(FlexByteSize(32 << 20)),
			Durability:        opt(DurabilityFull),
		}
		want.Defaults.TTL = opt(FlexDuration(time.Hour))
		want.Defaults.Grace = opt(FlexDuration(30 * time.Minute))
		want.Defaults.Keep = opt(FlexDuration(24 * time.Hour))
		want.Probe.Enabled = opt(false)
		want.Probe.Scheduler = opt("edf")
		want.Probe.ScanInterval = opt(FlexDuration(time.Minute))
		want.Probe.MinInterval = opt(FlexDuration(time.Second))
		want.Probe.MaxInterval = opt(FlexDuration(2 * time.Second))
		want.Probe.Timeout = opt(FlexDuration(5 * time.Second))
		want.Probe.BackoffMin = opt(FlexDuration(time.Second))
		want.Probe.BackoffMax = opt(FlexDuration(2 * time.Second))
		want.Probe.NotFoundRecheck = opt(FlexDuration(10 * time.Second))
		want.Probe.Concurrency = opt(2)
		want.Probe.NotFoundConfirmations = opt(3)
		want.Probe.Rate = opt(Rate{Count: 2, Per: time.Minute})
		want.Probe.MaxDownload = opt(FlexByteSize(1 << 20))
		want.Stale.ServeOnOriginError = opt(false)
		want.Stale.Allow500 = opt(false)
		want.Stale.MaxStale = opt(FlexDuration(0))
		want.Admin.Enabled = opt(false)
		want.Admin.Listen = opt("127.0.0.1:0")
		want.Admin.TokenFile = opt("/tmp/token")
		want.Observability.Metrics = opt(false)
		want.Observability.XCacheHeader = opt(false)
		want.Observability.StatusHeader = opt(false)
		want.Observability.RedactHost = opt(false)

		got := layer
		if !got.Rules.Set || len(got.Rules.Value) != 1 || got.Rules.Value[0].Name != "a" {
			t.Fatalf("rules = %+v", got.Rules)
		}
		got.Rules = Optional[[]Rule]{}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("layer mismatch:\n got=%+v\nwant=%+v", got, want)
		}
	})

	t.Run("directory-fallback-and-whitespace", func(t *testing.T) {
		layer, _, err := FromEnvLayer(envMap(map[string]string{
			"TUNNEL_CACHE_DISK_PATH": "   ",
			"TUNNEL_CACHE_DIRECTORY": "  /tmp/dir  ",
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !layer.DiskPath.Set || layer.DiskPath.Value != "/tmp/dir" {
			t.Fatalf("disk path = %+v", layer.DiskPath)
		}
	})

	t.Run("empty-and-whitespace-are-unset", func(t *testing.T) {
		env := map[string]string{}
		for _, key := range envWhitelist() {
			env[key] = " \t\n"
		}
		layer, warnings, err := FromEnvLayer(envMap(env))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(warnings) != 0 {
			t.Fatalf("unexpected warnings: %v", warnings)
		}
		if !reflect.DeepEqual(layer, ConfigLayer{}) {
			t.Fatalf("want zero layer, got %+v", layer)
		}
	})

	t.Run("cloudflared-selector-ignored", func(t *testing.T) {
		layer, _, err := FromEnvLayer(envMap(map[string]string{
			"CLOUDFLARED_CACHE_CONFIG": "/definitely/missing/cache.yml",
			"TUNNEL_CACHE_MAX_SIZE":    "1GiB",
		}))
		if err != nil {
			t.Fatalf("FromEnvLayer must not read CLOUDFLARED_CACHE_CONFIG: %v", err)
		}
		if !layer.MaxSize.Set || int64(layer.MaxSize.Value) != 1<<30 {
			t.Fatalf("max_size = %+v", layer.MaxSize)
		}
		if layer.Rules.Set || layer.Enabled.Set {
			t.Fatalf("unexpected fields: %+v", layer)
		}
	})
}

func TestFromEnvLayerDoesNotValidate(t *testing.T) {
	layer, _, err := FromEnvLayer(envMap(map[string]string{
		"TUNNEL_CACHE_DURABILITY":         "sometimes",
		"TUNNEL_CACHE_MAX_SIZE":           "0",
		"TUNNEL_CACHE_MAX_OBJECT_SIZE":    "100GiB",
		"TUNNEL_CACHE_PROBE_ENABLED":      "true",
		"TUNNEL_CACHE_PROBE_MIN_INTERVAL": "10s",
		"TUNNEL_CACHE_PROBE_MAX_INTERVAL": "1s",
	}))
	if err != nil {
		t.Fatalf("layer parser must not call Config.Validate: %v", err)
	}
	if !layer.Durability.Set || layer.Durability.Value != Durability("sometimes") {
		t.Fatalf("durability = %+v", layer.Durability)
	}
	if !layer.MaxSize.Set || layer.MaxSize.Value != 0 {
		t.Fatalf("max_size = %+v", layer.MaxSize)
	}
}

func TestFromEnvLayerFieldErrors(t *testing.T) {
	t.Run("single-invalid-fields", func(t *testing.T) {
		cases := []struct {
			key string
			val string
		}{
			{"TUNNEL_CACHE_ENABLED", "maybe"},
			{"TUNNEL_CACHE_MAX_SIZE", "abc"},
			{"TUNNEL_CACHE_MAX_OBJECT_SIZE", "abc"},
			{"TUNNEL_CACHE_MIN_FREE_BYTES", "abc"},
			{"TUNNEL_CACHE_MEMORY_INDEX_BUDGET", "abc"},
			{"TUNNEL_CACHE_DEFAULT_TTL", "bad"},
			{"TUNNEL_CACHE_DEFAULT_GRACE", "bad"},
			{"TUNNEL_CACHE_DEFAULT_KEEP", "bad"},
			{"TUNNEL_CACHE_PROBE_ENABLED", "bad"},
			{"TUNNEL_CACHE_PROBE_SCAN_INTERVAL", "bad"},
			{"TUNNEL_CACHE_PROBE_MIN_INTERVAL", "bad"},
			{"TUNNEL_CACHE_PROBE_MAX_INTERVAL", "bad"},
			{"TUNNEL_CACHE_PROBE_TIMEOUT", "bad"},
			{"TUNNEL_CACHE_PROBE_BACKOFF_MIN", "bad"},
			{"TUNNEL_CACHE_PROBE_BACKOFF_MAX", "bad"},
			{"TUNNEL_CACHE_NOT_FOUND_RECHECK", "bad"},
			{"TUNNEL_CACHE_PROBE_CONCURRENCY", "x"},
			{"TUNNEL_CACHE_NOT_FOUND_CONFIRMATIONS", "x"},
			{"TUNNEL_CACHE_PROBE_RATE", "bad"},
			{"TUNNEL_CACHE_PROBE_MAX_DOWNLOAD", "bad"},
			{"TUNNEL_CACHE_SERVE_STALE_ON_ERROR", "bad"},
			{"TUNNEL_CACHE_ALLOW_STALE_ON_500", "bad"},
			{"TUNNEL_CACHE_MAX_STALE", "bad"},
			{"TUNNEL_CACHE_ADMIN_ENABLED", "bad"},
			{"TUNNEL_CACHE_METRICS", "bad"},
			{"TUNNEL_CACHE_X_CACHE_HEADER", "bad"},
			{"TUNNEL_CACHE_STATUS_HEADER", "bad"},
			{"TUNNEL_CACHE_REDACT_HOST", "bad"},
		}
		for _, tc := range cases {
			layer, _, err := FromEnvLayer(envMap(map[string]string{tc.key: tc.val}))
			if err == nil {
				t.Fatalf("%s: want error, got nil", tc.key)
			}
			if !strings.HasPrefix(err.Error(), "CFG-005: "+tc.key) {
				t.Fatalf("%s: error = %q", tc.key, err.Error())
			}
			if !reflect.DeepEqual(layer, ConfigLayer{}) {
				t.Fatalf("%s: invalid field must stay unset: %+v", tc.key, layer)
			}
		}
	})

	t.Run("multiple-errors-keep-order", func(t *testing.T) {
		_, _, err := FromEnvLayer(envMap(map[string]string{
			"TUNNEL_CACHE_ENABLED":  "bad",
			"TUNNEL_CACHE_MAX_SIZE": "bad",
		}))
		if err == nil {
			t.Fatal("want error")
		}
		if !strings.HasPrefix(err.Error(), "CFG-005: TUNNEL_CACHE_ENABLED") {
			t.Fatalf("first error must remain the ENABLED field: %q", err.Error())
		}
		if !strings.Contains(err.Error(), "; CFG-005: TUNNEL_CACHE_MAX_SIZE") {
			t.Fatalf("second error missing or out of order: %q", err.Error())
		}
	})
}

func TestFromEnvLayerRules(t *testing.T) {
	t.Run("inline-json", func(t *testing.T) {
		layer, warnings, err := FromEnvLayer(envMap(map[string]string{
			"TUNNEL_CACHE_RULES": `[{"name":"a","path_prefix":"/a"}]`,
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if !layer.Rules.Set || len(layer.Rules.Value) != 1 || layer.Rules.Value[0].Name != "a" {
			t.Fatalf("rules = %+v", layer.Rules)
		}
	})

	t.Run("inline-empty-list-is-explicit", func(t *testing.T) {
		layer, _, err := FromEnvLayer(envMap(map[string]string{"TUNNEL_CACHE_RULES": "[]"}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !layer.Rules.Set || len(layer.Rules.Value) != 0 {
			t.Fatalf("rules = %+v, want Set=true empty", layer.Rules)
		}
	})

	t.Run("inline-warning", func(t *testing.T) {
		name := strings.Repeat("n", 3000)
		rules := "[" +
			`{"name":"` + name + `a","path_prefix":"/a"},` +
			`{"name":"` + name + `b","path_prefix":"/b"},` +
			`{"name":"` + name + `c","path_prefix":"/c"}]`
		_, warnings, err := FromEnvLayer(envMap(map[string]string{"TUNNEL_CACHE_RULES": rules}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(warnings) == 0 || !strings.Contains(strings.Join(warnings, " "), "CFG-008") {
			t.Fatalf("want CFG-008 warning, got %v", warnings)
		}
	})

	t.Run("inline-parse-error", func(t *testing.T) {
		_, warnings, err := FromEnvLayer(envMap(map[string]string{"TUNNEL_CACHE_RULES": `[{"name":"a","bogus":1}]`}))
		if err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Fatalf("want unknown field error, got %v", err)
		}
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
	})

	t.Run("rules-file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "rules.json")
		if err := os.WriteFile(path, []byte(`[{"name":"a","path_prefix":"/a"}]`), 0o600); err != nil {
			t.Fatal(err)
		}
		layer, _, err := FromEnvLayer(envMap(map[string]string{"TUNNEL_CACHE_RULES_FILE": path}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !layer.Rules.Set || len(layer.Rules.Value) != 1 {
			t.Fatalf("rules = %+v", layer.Rules)
		}
	})

	t.Run("rules-file-missing", func(t *testing.T) {
		_, _, err := FromEnvLayer(envMap(map[string]string{
			"TUNNEL_CACHE_RULES_FILE": filepath.Join(t.TempDir(), "missing.json"),
		}))
		if err == nil || !strings.HasPrefix(err.Error(), "CFG-007:") {
			t.Fatalf("want CFG-007 error, got %v", err)
		}
	})

	t.Run("simple-mode", func(t *testing.T) {
		layer, _, err := FromEnvLayer(envMap(map[string]string{
			"TUNNEL_CACHE_HOSTS":           "Social.Example.COM",
			"TUNNEL_CACHE_PATH_PREFIXES":   "/assets/",
			"TUNNEL_CACHE_PATHS":           "/exact",
			"TUNNEL_CACHE_EXTENSIONS":      ".css,.js",
			"TUNNEL_CACHE_METHODS":         "get,HEAD",
			"TUNNEL_CACHE_TTL":             "5m",
			"TUNNEL_CACHE_GRACE":           "1m",
			"TUNNEL_CACHE_KEEP":            "2h",
			"TUNNEL_CACHE_IGNORE_NO_CACHE": "true",
			"TUNNEL_CACHE_ANONYMOUS_ONLY":  "false",
			"TUNNEL_CACHE_CLOUDFLARE_TTL":  "1h",
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !layer.Rules.Set || len(layer.Rules.Value) != 1 {
			t.Fatalf("rules = %+v", layer.Rules)
		}
		r := layer.Rules.Value[0]
		if r.Name != "env-static" || r.Hosts[0] != "social.example.com" {
			t.Fatalf("rule = %+v", r)
		}
		if len(r.Paths) != 1 || r.Paths[0] != "/exact" || len(r.Extensions) != 2 {
			t.Fatalf("paths/extensions = %+v %+v", r.Paths, r.Extensions)
		}
		if len(r.Methods) != 2 || r.Methods[0] != "GET" || r.Methods[1] != "HEAD" {
			t.Fatalf("methods = %+v", r.Methods)
		}
		if r.TTL == nil || *r.TTL != 5*time.Minute || r.Grace == nil || *r.Grace != time.Minute || r.Keep == nil || *r.Keep != 2*time.Hour {
			t.Fatalf("ttl/grace/keep = %v %v %v", r.TTL, r.Grace, r.Keep)
		}
		if !r.IgnoreOriginNoCache || !r.AnonymousOnlySet || r.AnonymousOnly {
			t.Fatalf("flags = %+v", r)
		}
		if r.CloudflareTTL != "1h" {
			t.Fatalf("cloudflare_ttl = %q", r.CloudflareTTL)
		}
	})

	t.Run("simple-mode-missing-path", func(t *testing.T) {
		_, _, err := FromEnvLayer(envMap(map[string]string{"TUNNEL_CACHE_HOSTS": "example.com"}))
		if err == nil || !strings.HasPrefix(err.Error(), "CFG-005:") || !strings.Contains(err.Error(), "TUNNEL_CACHE_PATH_PREFIXES") {
			t.Fatalf("want CFG-005 path error, got %v", err)
		}
	})

	t.Run("env-internal-cfg-004", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "rules.json")
		if err := os.WriteFile(path, []byte(`[{"name":"a","path_prefix":"/a"}]`), 0o600); err != nil {
			t.Fatal(err)
		}
		cases := []struct {
			name string
			env  map[string]string
		}{
			{"simple-vs-inline", map[string]string{
				"TUNNEL_CACHE_RULES":         `[{"name":"a","path_prefix":"/a"}]`,
				"TUNNEL_CACHE_PATH_PREFIXES": "/assets/",
			}},
			{"simple-vs-rules-file", map[string]string{
				"TUNNEL_CACHE_RULES_FILE":    path,
				"TUNNEL_CACHE_PATH_PREFIXES": "/assets/",
			}},
			{"inline-vs-rules-file", map[string]string{
				"TUNNEL_CACHE_RULES":      `[{"name":"a","path_prefix":"/a"}]`,
				"TUNNEL_CACHE_RULES_FILE": path,
			}},
			{"ttl-keeps-simple-identity", map[string]string{
				"TUNNEL_CACHE_RULES": `[{"name":"a","path_prefix":"/a"}]`,
				"TUNNEL_CACHE_TTL":   "5m",
			}},
			{"grace-keeps-simple-identity", map[string]string{
				"TUNNEL_CACHE_RULES": `[{"name":"a","path_prefix":"/a"}]`,
				"TUNNEL_CACHE_GRACE": "5m",
			}},
			{"keep-keeps-simple-identity", map[string]string{
				"TUNNEL_CACHE_RULES_FILE": path,
				"TUNNEL_CACHE_KEEP":       "5m",
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, _, err := FromEnvLayer(envMap(tc.env))
				if err == nil || !strings.HasPrefix(err.Error(), "CFG-004:") {
					t.Fatalf("want CFG-004 first, got %v", err)
				}
			})
		}
	})
}

func TestFromEnvWrapperCompatibility(t *testing.T) {
	t.Run("derived-set-markers", func(t *testing.T) {
		dir := t.TempDir()
		tokenFile := filepath.Join(dir, "token")
		if err := os.WriteFile(tokenFile, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := FromEnv(envMap(map[string]string{
			"TUNNEL_CACHE_RULES":                `[{"name":"a","path_prefix":"/a"}]`,
			"TUNNEL_CACHE_PROBE_ENABLED":        "false",
			"TUNNEL_CACHE_ADMIN_ENABLED":        "false",
			"TUNNEL_CACHE_METRICS":              "false",
			"TUNNEL_CACHE_X_CACHE_HEADER":       "false",
			"TUNNEL_CACHE_SERVE_STALE_ON_ERROR": "false",
			"TUNNEL_CACHE_ALLOW_STALE_ON_500":   "false",
			"TUNNEL_CACHE_MAX_STALE":            "0s",
			"TUNNEL_CACHE_MEMORY_INDEX_BUDGET":  "1MiB",
			"TUNNEL_CACHE_ADMIN_TOKEN_FILE":     tokenFile,
		}))
		if err != nil {
			t.Fatalf("FromEnv: %v", err)
		}
		if !cfg.Probe.EnabledSet || !cfg.Admin.EnabledSet || !cfg.MetricsSet ||
			!cfg.XCacheHeaderSet || !cfg.Stale.ServeOnOriginErrorSet ||
			!cfg.Stale.Allow500Set || !cfg.Stale.MaxStaleSet || !cfg.MemoryIndexBudgetSet {
			t.Fatalf("derived markers lost: %+v %+v %+v", cfg.Probe, cfg.Admin, cfg.Stale)
		}
		if cfg.Source != "json" {
			t.Fatalf("source = %q, want json", cfg.Source)
		}
	})

	t.Run("source-values", func(t *testing.T) {
		dir := t.TempDir()
		rulesPath := filepath.Join(dir, "rules.json")
		if err := os.WriteFile(rulesPath, []byte(`[{"name":"a","path_prefix":"/a"}]`), 0o600); err != nil {
			t.Fatal(err)
		}
		yamlPath := filepath.Join(dir, "cache.yml")
		if err := os.WriteFile(yamlPath, []byte("cache:\n  rules:\n    - name: r\n      match:\n        path_prefixes: [\"/r/\"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cases := []struct {
			name string
			env  map[string]string
			want string
		}{
			{"default", nil, "env"},
			{"simple", map[string]string{"TUNNEL_CACHE_PATH_PREFIXES": "/a/"}, "env"},
			{"inline", map[string]string{"TUNNEL_CACHE_RULES": `[{"name":"a","path_prefix":"/a"}]`}, "json"},
			{"file", map[string]string{"TUNNEL_CACHE_RULES_FILE": rulesPath}, "file"},
			{"yaml", map[string]string{"CLOUDFLARED_CACHE_CONFIG": yamlPath}, "yaml"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				cfg, err := FromEnv(envMap(tc.env))
				if err != nil {
					t.Fatalf("FromEnv: %v", err)
				}
				if cfg.Source != tc.want {
					t.Fatalf("source = %q, want %q", cfg.Source, tc.want)
				}
			})
		}
	})

	t.Run("yaml-empty-file-is-d43-empty", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "empty.yml")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := FromEnv(envMap(map[string]string{"CLOUDFLARED_CACHE_CONFIG": path}))
		if err != nil {
			t.Fatalf("empty standalone file must be accepted: %v", err)
		}
		if cfg.Source != "yaml" || cfg.Enabled {
			t.Fatalf("cfg = %+v", cfg)
		}
	})

	t.Run("yaml-plus-simple-suppresses-simple-rule", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "cache.yml")
		if err := os.WriteFile(path, []byte("cache:\n  enabled: true\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := FromEnv(envMap(map[string]string{
			"CLOUDFLARED_CACHE_CONFIG": path,
			"TUNNEL_CACHE_TTL":         "bad",
		}))
		if err == nil || !strings.HasPrefix(err.Error(), "CFG-004:") {
			t.Fatalf("want CFG-004 first, got %v", err)
		}
		if strings.Contains(err.Error(), "TUNNEL_CACHE_TTL") {
			t.Fatalf("YAML must take the legacy switch branch; simple-rule error must not appear: %v", err)
		}
		if len(cfg.Rules) != 0 {
			t.Fatalf("simple rule must not be applied when YAML is selected: %+v", cfg.Rules)
		}
	})

	t.Run("error-order-and-text", func(t *testing.T) {
		_, err := FromEnv(envMap(map[string]string{
			"TUNNEL_CACHE_ENABLED":  "bad",
			"TUNNEL_CACHE_MAX_SIZE": "bad",
		}))
		if err == nil {
			t.Fatal("want error")
		}
		if !strings.HasPrefix(err.Error(), "CFG-005: TUNNEL_CACHE_ENABLED:") {
			t.Fatalf("unexpected first error: %q", err.Error())
		}
		if !strings.Contains(err.Error(), "; CFG-005: TUNNEL_CACHE_MAX_SIZE:") {
			t.Fatalf("second field error missing: %q", err.Error())
		}
	})

	t.Run("warnings-preserved", func(t *testing.T) {
		name := strings.Repeat("n", 3000)
		rules := "[" +
			`{"name":"` + name + `a","path_prefix":"/a"},` +
			`{"name":"` + name + `b","path_prefix":"/b"},` +
			`{"name":"` + name + `c","path_prefix":"/c"}]`
		cfg, err := FromEnv(envMap(map[string]string{"TUNNEL_CACHE_RULES": rules}))
		if err != nil {
			t.Fatalf("FromEnv: %v", err)
		}
		if len(cfg.Warnings) == 0 || !strings.Contains(strings.Join(cfg.Warnings, " "), "CFG-008") {
			t.Fatalf("warnings = %v", cfg.Warnings)
		}
	})
}
