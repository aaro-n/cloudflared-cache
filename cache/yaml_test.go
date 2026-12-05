package cache

import (
	"strings"
	"testing"
	"time"
)

const fullYAML = `
cache:
  enabled: true
  directory: /tmp/cf-cache
  max_size: 1GiB
  max_object_size: 32MiB
  memory_index_budget: 8MiB
  durability: full
  defaults:
    ttl: 10m
    grace: 2m
    keep: 1h
  rules:
    - name: assets
      match:
        hosts: ["Example.COM"]
        path_prefixes: ["/assets/"]
        methods: ["get"]
      cache:
        enabled: true
        ttl: 5m
        anonymous_only: false
  probe:
    enabled: true
    scheduler: edf
    scan_interval: 1m
    min_interval: 2m
    max_interval: 3m
    concurrency: 2
    rate: 1/min
    timeout: 10s
    max_download_bytes: 1MiB
    failure_backoff_min: 1m
    failure_backoff_max: 1h
    not_found_confirmations: 3
    not_found_recheck: 30s
  stale:
    serve_on_origin_error: false
    max_stale: 5m
    allow_500: true
  admin:
    enabled: true
    listen: 127.0.0.1:9090
  observability:
    metrics: false
    x_cache_header: true
    redact_host: true
`

func TestParseYAMLConfigFull(t *testing.T) {
	cfg, err := ParseYAMLConfig([]byte(fullYAML))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("parsed config should validate: %v", err)
	}
	if !cfg.Enabled || cfg.DiskPath != "/tmp/cf-cache" {
		t.Fatalf("basic fields wrong: %+v", cfg)
	}
	if cfg.MaxSize != 1<<30 || cfg.MaxObjectSize != 32<<20 || cfg.MemoryIndexBudget != 8<<20 {
		t.Fatalf("sizes wrong: %d %d %d", cfg.MaxSize, cfg.MaxObjectSize, cfg.MemoryIndexBudget)
	}
	if cfg.Durability != DurabilityFull {
		t.Fatalf("durability=%q", cfg.Durability)
	}
	if cfg.Defaults.TTL != 10*time.Minute || cfg.Defaults.Grace != 2*time.Minute {
		t.Fatalf("defaults wrong: %+v", cfg.Defaults)
	}
	if len(cfg.Rules) != 1 {
		t.Fatalf("rules=%d", len(cfg.Rules))
	}
	r := cfg.Rules[0]
	if r.Hosts[0] != "example.com" || r.PathPrefixes[0] != "/assets/" || r.Methods[0] != "GET" {
		t.Fatalf("rule normalization wrong: %+v", r)
	}
	if r.TTL == nil || *r.TTL != 5*time.Minute || r.AnonymousOnly {
		t.Fatalf("rule policy wrong: %+v", r)
	}
	if !cfg.Probe.Enabled || cfg.Probe.Concurrency != 2 || cfg.Probe.Rate.Count != 1 {
		t.Fatalf("probe wrong: %+v", cfg.Probe)
	}
	if cfg.Probe.MaxDownload != 1<<20 || cfg.Probe.NotFoundConfirmations != 3 {
		t.Fatalf("probe sizes wrong: %+v", cfg.Probe)
	}
	if cfg.Stale.ServeOnOriginError || !cfg.Stale.Allow500 || cfg.Stale.MaxStale != 5*time.Minute {
		t.Fatalf("stale wrong: %+v", cfg.Stale)
	}
	if !cfg.Admin.Enabled || cfg.Admin.Listen != "127.0.0.1:9090" {
		t.Fatalf("admin wrong: %+v", cfg.Admin)
	}
	if cfg.Metrics || !cfg.XCacheHeader || !cfg.RedactHost {
		t.Fatalf("observability wrong: %+v", cfg)
	}
}

func TestParseYAMLConfigUnknownField(t *testing.T) {
	_, err := ParseYAMLConfig([]byte("cache:\n  enabled: true\n  bogus: 1\n"))
	if err == nil || !strings.Contains(err.Error(), "field bogus") {
		t.Fatalf("want unknown field error, got %v", err)
	}
}

func TestParseYAMLConfigInvalidSize(t *testing.T) {
	_, err := ParseYAMLConfig([]byte("cache:\n  max_size: nope\n"))
	if err == nil || !strings.Contains(err.Error(), "max_size") {
		t.Fatalf("want max_size error, got %v", err)
	}
}

func TestParseYAMLConfigTooLarge(t *testing.T) {
	_, err := ParseYAMLConfig(make([]byte, maxRulesBytes+1))
	if err == nil || !strings.Contains(err.Error(), "CFG-008") {
		t.Fatalf("want CFG-008, got %v", err)
	}
}
