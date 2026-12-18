package cache

// C6-LG: log-redaction policy tests for T-CFG6-7-LG (CFG6-03 / design §6.2).
// The pure function is the only rule source; patched logClientOptions delegates
// to it. These tests cover C6-LG-01/03/04 at the behavior level. C6-LG-02
// (--cache-config) remains covered by the existing secretFlags mechanism, and
// C6-LG-05 (log level/format) by code review; neither can be asserted here
// without modifying upstream tunnel tests, which B-4 forbids.

import (
	"strings"
	"testing"
)

func TestC6LGRedactLogValueSensitive(t *testing.T) {
	keys := []string{
		"TUNNEL_CACHE_RULES",
		"TUNNEL_CACHE_RULES_FILE",
		"TUNNEL_CACHE_DISK_PATH",
		"TUNNEL_CACHE_DIRECTORY",
		"TUNNEL_CACHE_ADMIN_TOKEN_FILE",
		"TUNNEL_CACHE_ENABLED",
		"TUNNEL_CACHE_MAX_SIZE",
		"TUNNEL_CACHE_SAMPLE",
		"TUNNEL_CACHE_SAMPLE_INTERVAL",
		"TUNNEL_CACHE_SAMPLE_OUT",
		"TUNNEL_CACHE_",
		"TUNNEL_CACHE_UNKNOWN_FUTURE",
	}
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			got, ok := RedactLogValue(key)
			if !ok {
				t.Fatalf("RedactLogValue(%q) ok=false, want true", key)
			}
			if got != "*****" {
				t.Fatalf("RedactLogValue(%q) = %q, want *****", key, got)
			}
		})
	}
}

func TestC6LGRedactLogValueNonCache(t *testing.T) {
	keys := []string{
		"",
		"TUNNEL_TOKEN",
		"TUNNEL_ORIGIN_CERT",
		"TUNNEL_CACHE",
		"TUNNEL_CACHEX",
		"NOT_TUNNEL_CACHE_RULES",
		"tunnel_cache_rules",
		"cache-config",
	}
	for _, key := range keys {
		t.Run("key="+key, func(t *testing.T) {
			got, ok := RedactLogValue(key)
			if ok || got != "" {
				t.Fatalf("RedactLogValue(%q) = (%q, %v), want (\"\", false)", key, got, ok)
			}
		})
	}
}

// TestC6LGRedactLogValueNoLeak uses sentinel values to prove the returned
// display value never carries configuration content, paths, rule data or
// tokens.
func TestC6LGRedactLogValueNoLeak(t *testing.T) {
	cases := []struct {
		key   string
		value string
	}{
		{"TUNNEL_CACHE_RULES", `[{"name":"secret-rule","path_prefix":"/secret/"}]`},
		{"TUNNEL_CACHE_RULES_FILE", "/private/rules.json"},
		{"TUNNEL_CACHE_DISK_PATH", "/private/cache-data"},
		{"TUNNEL_CACHE_ADMIN_TOKEN_FILE", "/private/admin-token"},
		{"TUNNEL_CACHE_SAMPLE_OUT", "/private/sample.json"},
		{"TUNNEL_CACHE_UNKNOWN_FUTURE", "sentinel-value"},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			got, ok := RedactLogValue(tc.key)
			if !ok || got != "*****" {
				t.Fatalf("RedactLogValue(%q) = (%q, %v)", tc.key, got, ok)
			}
			for _, leak := range []string{tc.value, "secret-rule", "/secret/", "/private/", "sentinel-value"} {
				if strings.Contains(got, leak) {
					t.Fatalf("redacted value leaks %q: %q", leak, got)
				}
			}
		})
	}
}

// TestC6LGCacheConfigFlagIsSeparate pins that the cache-config flag remains the
// responsibility of tunnel's secretFlags; the env helper must not claim it.
func TestC6LGCacheConfigFlagIsSeparate(t *testing.T) {
	if got, ok := RedactLogValue("cache-config"); ok || got != "" {
		t.Fatalf("cache-config must stay with secretFlags, got (%q, %v)", got, ok)
	}
}
