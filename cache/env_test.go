package cache

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestFromEnvDefaultDisabled(t *testing.T) {
	cfg, err := FromEnv(envMap(nil))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Enabled {
		t.Fatal("cache must default to disabled")
	}
	if cfg.DiskPath != DefaultDiskPath {
		t.Fatalf("disk path=%q", cfg.DiskPath)
	}
	if len(cfg.Rules) != 0 {
		t.Fatalf("rules=%d", len(cfg.Rules))
	}
	if cfg.Source != "env" {
		t.Fatalf("source=%q", cfg.Source)
	}
}

func TestRequestedStandaloneYAMLWithoutEnableEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.yaml")
	if err := os.WriteFile(path, []byte("cache:\n  enabled: true\n  rules:\n    - name: assets\n      match:\n        path_prefixes: [\"/assets/\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	getenv := envMap(map[string]string{"CLOUDFLARED_CACHE_CONFIG": path})
	if !Requested(getenv) {
		t.Fatal("standalone cache config must trigger loading without TUNNEL_CACHE_ENABLED")
	}
	cfg, err := FromEnv(getenv)
	if err != nil {
		t.Fatalf("load standalone cache config: %v", err)
	}
	if !cfg.Enabled {
		t.Fatal("cache.enabled from standalone YAML should be respected")
	}
}

func TestRequestedExplicitFalseOverridesConfigSource(t *testing.T) {
	getenv := envMap(map[string]string{
		"TUNNEL_CACHE_ENABLED":     "false",
		"CLOUDFLARED_CACHE_CONFIG": "/unused/cache.yaml",
	})
	// The selected standalone file is a payload source. Explicit false only
	// makes the merged config disabled; it no longer suppresses loading.
	if !Requested(getenv) {
		t.Fatal("payload source must request loading even when enabled=false")
	}
}

func TestRequestedInvalidEnableStillRequestsLoad(t *testing.T) {
	getenv := envMap(map[string]string{"TUNNEL_CACHE_ENABLED": "invalid"})
	if !Requested(getenv) {
		t.Fatal("invalid enable value must reach configuration validation")
	}
}

func TestRequestedInvalidEnableThenFromEnvFails(t *testing.T) {
	getenv := envMap(map[string]string{"TUNNEL_CACHE_ENABLED": "invalid"})
	if !Requested(getenv) {
		t.Fatal("invalid enable value must request configuration loading")
	}

	_, err := FromEnv(getenv)
	if err == nil || !strings.Contains(err.Error(), "TUNNEL_CACHE_ENABLED") {
		t.Fatalf("want field-specific enable error, got %v", err)
	}
}

func TestRequestedJSONSourcesWithoutEnableEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rules.json")
	if err := os.WriteFile(path, []byte(`[{"name":"assets","path_prefix":"/assets/"}]`), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		key    string
		value  string
		source string
	}{
		{name: "inline", key: "TUNNEL_CACHE_RULES", value: `[{"name":"assets","path_prefix":"/assets/"}]`, source: "json"},
		{name: "file", key: "TUNNEL_CACHE_RULES_FILE", value: path, source: "file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getenv := envMap(map[string]string{tt.key: tt.value})
			if !Requested(getenv) {
				t.Fatal("JSON rules source must request configuration loading")
			}

			cfg, err := FromEnv(getenv)
			if err != nil {
				t.Fatalf("load JSON rules source: %v", err)
			}
			if cfg.Enabled {
				t.Fatal("JSON rules source must not implicitly enable the cache")
			}
			if cfg.Source != tt.source || len(cfg.Rules) != 1 {
				t.Fatalf("source=%q rules=%d, want source=%q and one rule", cfg.Source, len(cfg.Rules), tt.source)
			}
		})
	}
}

func TestFromEnvEnvDisabledOverridesYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.yaml")
	yaml := "cache:\n  enabled: true\n  rules:\n    - name: assets\n      match:\n        path_prefixes: [\"/assets/\"]\n"
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := FromEnv(envMap(map[string]string{
		"CLOUDFLARED_CACHE_CONFIG": path,
		"TUNNEL_CACHE_ENABLED":     "false",
	}))
	if err != nil {
		t.Fatalf("load YAML with explicit disabled override: %v", err)
	}
	if cfg.Enabled {
		t.Fatal("explicit TUNNEL_CACHE_ENABLED=false must override YAML enabled: true")
	}
	if cfg.Source != "yaml" || len(cfg.Rules) != 1 {
		t.Fatalf("source=%q rules=%d; YAML rules should still be loaded", cfg.Source, len(cfg.Rules))
	}
}

func TestFromEnvSimpleMode(t *testing.T) {
	cfg, err := FromEnv(envMap(map[string]string{
		"TUNNEL_CACHE_ENABLED":       "true",
		"TUNNEL_CACHE_HOSTS":         "Social.Example.COM",
		"TUNNEL_CACHE_PATH_PREFIXES": "/assets/",
		"TUNNEL_CACHE_EXTENSIONS":    ".css,.js",
		"TUNNEL_CACHE_TTL":           "5m",
		"TUNNEL_CACHE_DIRECTORY":     "/tmp/cache",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.Enabled || cfg.DiskPath != "/tmp/cache" {
		t.Fatalf("global fields wrong: %+v", cfg)
	}
	if len(cfg.Rules) != 1 {
		t.Fatalf("rules=%d", len(cfg.Rules))
	}
	r := cfg.Rules[0]
	if r.Name != "env-static" {
		t.Fatalf("name=%q", r.Name)
	}
	if r.Hosts[0] != "social.example.com" {
		t.Fatalf("hosts=%v", r.Hosts)
	}
	if r.PathPrefixes[0] != "/assets/" {
		t.Fatalf("prefixes=%v", r.PathPrefixes)
	}
	if r.Extensions[0] != ".css" || r.Extensions[1] != ".js" {
		t.Fatalf("extensions=%v", r.Extensions)
	}
	if r.TTL == nil || *r.TTL != 5*time.Minute {
		t.Fatalf("ttl=%v", r.TTL)
	}
	if r.Methods[0] != "GET" || r.Methods[1] != "HEAD" {
		t.Fatalf("methods=%v", r.Methods)
	}
	if !r.AnonymousOnly {
		t.Fatal("anonymous_only should default true")
	}
}

func TestFromEnvSimpleRequiresPath(t *testing.T) {
	_, err := FromEnv(envMap(map[string]string{
		"TUNNEL_CACHE_ENABLED": "true",
		"TUNNEL_CACHE_HOSTS":   "example.com",
	}))
	if err == nil || !strings.Contains(err.Error(), "TUNNEL_CACHE_PATH_PREFIXES") {
		t.Fatalf("want path error, got %v", err)
	}
}

func TestFromEnvConflictRulesAndSimple(t *testing.T) {
	_, err := FromEnv(envMap(map[string]string{
		"TUNNEL_CACHE_ENABLED":       "true",
		"TUNNEL_CACHE_RULES":         `[{"name":"a","path_prefix":"/a"}]`,
		"TUNNEL_CACHE_PATH_PREFIXES": "/assets/",
	}))
	if err == nil || !strings.Contains(err.Error(), "CFG-004") {
		t.Fatalf("want CFG-004, got %v", err)
	}
}

func TestFromEnvInvalidBool(t *testing.T) {
	_, err := FromEnv(envMap(map[string]string{"TUNNEL_CACHE_ENABLED": "maybe"}))
	if err == nil || !strings.Contains(err.Error(), "TUNNEL_CACHE_ENABLED") {
		t.Fatalf("want enabled error, got %v", err)
	}
}

func TestFromEnvInvalidSize(t *testing.T) {
	_, err := FromEnv(envMap(map[string]string{"TUNNEL_CACHE_MAX_SIZE": "nope"}))
	if err == nil || !strings.Contains(err.Error(), "TUNNEL_CACHE_MAX_SIZE") {
		t.Fatalf("want size error, got %v", err)
	}
}

func TestFromEnvJSONRules(t *testing.T) {
	cfg, err := FromEnv(envMap(map[string]string{
		"TUNNEL_CACHE_ENABLED": "true",
		"TUNNEL_CACHE_RULES":   `[{"name":"a","path_prefix":"/a","local_ttl":"1m"}]`,
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Source != "json" || len(cfg.Rules) != 1 {
		t.Fatalf("source=%q rules=%d", cfg.Source, len(cfg.Rules))
	}
}

func TestFromEnvJSONUnknownField(t *testing.T) {
	_, err := FromEnv(envMap(map[string]string{
		"TUNNEL_CACHE_ENABLED": "true",
		"TUNNEL_CACHE_RULES":   `[{"name":"a","path_prefix":"/a","bogus":1}]`,
	}))
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("want unknown field error, got %v", err)
	}
}

func TestFromEnvFileRules(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rules.json")
	if err := os.WriteFile(path, []byte(`[{"name":"a","path_prefix":"/a"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := FromEnv(envMap(map[string]string{
		"TUNNEL_CACHE_ENABLED":    "true",
		"TUNNEL_CACHE_RULES_FILE": path,
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Source != "file" || len(cfg.Rules) != 1 {
		t.Fatalf("source=%q rules=%d", cfg.Source, len(cfg.Rules))
	}
}

func TestFromEnvYAMLRules(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.yaml")
	if err := os.WriteFile(path, []byte("cache:\n  enabled: true\n  rules:\n    - name: a\n      match:\n        path_prefixes: [\"/a\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := FromEnv(envMap(map[string]string{"CLOUDFLARED_CACHE_CONFIG": path}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Source != "yaml" || len(cfg.Rules) != 1 {
		t.Fatalf("source=%q rules=%d", cfg.Source, len(cfg.Rules))
	}
}

func TestFromEnvYAMLConflictSimple(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.yaml")
	if err := os.WriteFile(path, []byte("cache:\n  enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := FromEnv(envMap(map[string]string{
		"CLOUDFLARED_CACHE_CONFIG":   path,
		"TUNNEL_CACHE_PATH_PREFIXES": "/assets/",
	}))
	if err == nil || !strings.Contains(err.Error(), "CFG-004") {
		t.Fatalf("want CFG-004, got %v", err)
	}
}

func TestFromEnvInvalidDurability(t *testing.T) {
	_, err := FromEnv(envMap(map[string]string{"TUNNEL_CACHE_DURABILITY": "sometimes"}))
	if err == nil || !strings.Contains(err.Error(), "durability") {
		t.Fatalf("want durability error, got %v", err)
	}
}

func TestFromEnvAdminNonLoopback(t *testing.T) {
	_, err := FromEnv(envMap(map[string]string{
		"TUNNEL_CACHE_ADMIN_ENABLED": "true",
		"TUNNEL_CACHE_ADMIN_LISTEN":  "0.0.0.0:8080",
	}))
	if err == nil || !strings.Contains(err.Error(), "ADMIN-001") {
		t.Fatalf("want ADMIN-001, got %v", err)
	}
}

func TestFromEnvInlineWarning(t *testing.T) {
	name := strings.Repeat("n", 3000)
	rules := "[" +
		`{"name":"` + name + `a","path_prefix":"/a"},` +
		`{"name":"` + name + `b","path_prefix":"/b"},` +
		`{"name":"` + name + `c","path_prefix":"/c"}]`
	cfg, err := FromEnv(envMap(map[string]string{
		"TUNNEL_CACHE_ENABLED": "true",
		"TUNNEL_CACHE_RULES":   rules,
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Warnings) == 0 || !strings.Contains(strings.Join(cfg.Warnings, " "), "CFG-008") {
		t.Fatalf("want CFG-008 warning, got %v", cfg.Warnings)
	}
}

func TestFromEnvMultipleSources(t *testing.T) {
	_, err := FromEnv(envMap(map[string]string{
		"TUNNEL_CACHE_RULES":      `[]`,
		"TUNNEL_CACHE_RULES_FILE": "/tmp/rules.json",
	}))
	if err == nil || !strings.Contains(err.Error(), "CFG-004") {
		t.Fatalf("want CFG-004, got %v", err)
	}
}

func TestFromEnvEnvOverridesYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.yaml")
	yaml := "cache:\n  enabled: true\n  max_size: 1GiB\n  rules:\n    - name: a\n      match:\n        path_prefixes: [\"/a\"]\n"
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := FromEnv(envMap(map[string]string{
		"CLOUDFLARED_CACHE_CONFIG": path,
		"TUNNEL_CACHE_MAX_SIZE":    "2GiB",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.MaxSize != 2<<30 {
		t.Fatalf("env should override YAML: max_size=%d", cfg.MaxSize)
	}
}

func TestFromEnvYAMLTooLarge(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.yaml")
	if err := os.WriteFile(path, make([]byte, maxRulesBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := FromEnv(envMap(map[string]string{"CLOUDFLARED_CACHE_CONFIG": path}))
	if err == nil || !strings.Contains(err.Error(), "CFG-008") {
		t.Fatalf("want CFG-008, got %v", err)
	}
}
