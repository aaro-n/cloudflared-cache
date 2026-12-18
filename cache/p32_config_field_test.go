package cache

// P3-2.1: field identification must be anchored, not a substring search over
// the whole message, so user-supplied names/values can never hijack the field.
// Multi-error messages resolve to their first segment.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestP32ConfigErrorField(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},

		// Validate messages.
		{"max_size", errors.New("CFG-005: max_size must be > 0"), "max_size"},
		{"max_object_size", errors.New("CFG-005: max_object_size must be > 0"), "max_object_size"},
		{"max_object_size_le_max_size", errors.New("CFG-005: max_object_size (100) must be <= max_size (10)"), "max_object_size"},
		{"min_free_bytes", errors.New("CFG-005: min_free_bytes must be >= 0"), "min_free_bytes"},
		{"memory_index_budget", errors.New("CFG-005: memory_index_budget must be > 0"), "memory_index_budget"},
		{"durability", errors.New(`CFG-005: invalid durability "weird" (want none|meta|full)`), "durability"},
		{"durability_value_is_field_name", errors.New(`CFG-005: invalid durability "max_size" (want none|meta|full)`), "durability"},
		{"default_ttl", errors.New("CFG-005: default ttl must be >= 0"), "defaults.ttl"},
		{"default_grace", errors.New("CFG-005: default grace must be >= 0"), "defaults.grace"},
		{"default_keep", errors.New("CFG-005: default keep must be >= 0"), "defaults.keep"},
		{"max_stale", errors.New("CFG-005: max_stale must be >= 0"), "stale.max_stale"},
		{"probe_enabled", errors.New("CFG-005: probe.enabled requires cache.enabled"), "probe.enabled"},
		{"probe_scheduler", errors.New(`CFG-005: probe scheduler "rr" not allowed (only "edf")`), "probe.scheduler"},
		{"probe_min_gt_max", errors.New("CFG-005: probe min_interval must be <= max_interval"), "probe.min_interval"},
		{"probe_intervals_zero", errors.New("CFG-005: probe min_interval/max_interval must be > 0"), "probe"},
		{"probe_concurrency", errors.New("CFG-005: probe concurrency must be > 0"), "probe.concurrency"},
		{"probe_scan_interval", errors.New("CFG-005: probe scan_interval must be > 0"), "probe.scan_interval"},
		{"probe_max_download", errors.New("CFG-005: probe max_download must be > 0"), "probe.max_download"},
		{"probe_rate", errors.New("CFG-005: probe rate must be > 0"), "probe.rate"},
		{"probe_timeout", errors.New("CFG-005: probe timeout must be > 0"), "probe.timeout"},
		{"probe_backoff", errors.New("CFG-005: probe backoff must be > 0"), "probe.backoff"},
		{"probe_backoff_range", errors.New("CFG-005: probe backoff_min must be <= backoff_max"), "probe.backoff"},
		{"not_found_confirmations", errors.New("CFG-005: not_found_confirmations must be >= 1"), "probe.not_found_confirmations"},
		{"not_found_recheck", errors.New("CFG-005: not_found_recheck must be > 0"), "probe.not_found_recheck"},
		{"no_rules", errors.New("CFG-005: cache enabled but no rules configured"), "rules"},

		// Rule-level errors must stay "rules" even when a name collides.
		{"rule_ttl", errors.New(`CFG-005: rule "a" ttl must be >= 0`), "rules"},
		{"rule_name_max_size", errors.New(`CFG-005: rule "max_size" ttl must be >= 0`), "rules"},
		{"rule_name_admin", errors.New(`CFG-005: rule "admin" has invalid host "x"`), "rules"},
		{"rule_name_max_stale", errors.New(`CFG-005: rule "max_stale" ttl must be >= 0`), "rules"},
		{"rule_conflict", errors.New(`CFG-005: rule "a" cannot set assume_public_media and allow_cookie_public together`), "rules"},
		{"duplicate_rule_name", errors.New(`CFG-005: duplicate rule name "max_size"`), "rules"},

		// YAML field paths.
		{"yaml_max_size", errors.New("CFG-005: max_size: bad size"), "max_size"},
		{"yaml_defaults_ttl", errors.New("CFG-005: defaults.ttl: bad duration"), "defaults.ttl"},
		{"yaml_defaults_grace", errors.New("CFG-005: defaults.grace: bad duration"), "defaults.grace"},
		{"yaml_defaults_keep", errors.New("CFG-005: defaults.keep: bad duration"), "defaults.keep"},
		{"yaml_stale_max_stale", errors.New("CFG-005: stale.max_stale: bad duration"), "stale.max_stale"},
		{"yaml_probe_scan_interval", errors.New("CFG-005: probe: scan_interval: bad duration"), "probe.scan_interval"},
		{"yaml_probe_unknown", errors.New("CFG-005: probe: mystery: bad"), "probe"},
		{"yaml_rule_index", errors.New("CFG-007: rule #2: bad"), "rules"},

		// Environment variables (full key).
		{"env_enabled", errors.New(`CFG-005: TUNNEL_CACHE_ENABLED: strconv.ParseBool: parsing "maybe": invalid syntax`), "enabled"},
		{"env_max_size", errors.New("CFG-005: TUNNEL_CACHE_MAX_SIZE: bad size"), "max_size"},
		{"env_default_ttl", errors.New("CFG-005: TUNNEL_CACHE_DEFAULT_TTL: bad duration"), "defaults.ttl"},
		{"env_default_grace", errors.New("CFG-005: TUNNEL_CACHE_DEFAULT_GRACE: bad duration"), "defaults.grace"},
		{"env_default_keep", errors.New("CFG-005: TUNNEL_CACHE_DEFAULT_KEEP: bad duration"), "defaults.keep"},
		{"env_probe_enabled", errors.New("CFG-005: TUNNEL_CACHE_PROBE_ENABLED: bad bool"), "probe.enabled"},
		{"env_probe_rate", errors.New("CFG-005: TUNNEL_CACHE_PROBE_RATE: bad rate"), "probe.rate"},
		{"env_serve_stale", errors.New("CFG-005: TUNNEL_CACHE_SERVE_STALE_ON_ERROR: bad bool"), "stale.serve_on_origin_error"},
		{"env_allow_500", errors.New("CFG-005: TUNNEL_CACHE_ALLOW_STALE_ON_500: bad bool"), "stale.allow_500"},
		{"env_max_stale", errors.New("CFG-005: TUNNEL_CACHE_MAX_STALE: bad duration"), "stale.max_stale"},
		{"env_admin", errors.New("CFG-005: TUNNEL_CACHE_ADMIN_ENABLED: bad bool"), "admin.enabled"},
		{"env_metrics", errors.New("CFG-005: TUNNEL_CACHE_METRICS: bad bool"), "metrics"},
		{"env_x_cache_header", errors.New("CFG-005: TUNNEL_CACHE_X_CACHE_HEADER: bad bool"), "x_cache_header"},
		{"env_redact_host", errors.New("CFG-005: TUNNEL_CACHE_REDACT_HOST: bad bool"), "redact_host"},
		{"env_rule_ttl", errors.New("CFG-005: TUNNEL_CACHE_TTL: bad duration"), "rules.ttl"},
		{"env_simple_requires", errors.New("CFG-005: simple mode requires TUNNEL_CACHE_PATH_PREFIXES or TUNNEL_CACHE_PATHS"), "rules"},

		// Rules parsing.
		{"json_invalid", errors.New("CFG-003: invalid rules JSON: unexpected end"), "rules"},
		{"json_rule_index", errors.New("CFG-003: rule #0: bad"), "rules"},

		// Admin.
		{"admin_listen", errors.New(`ADMIN-001: admin listen "0.0.0.0:8080" is not loopback and no token_file is set`), "admin.listen"},
		{"admin_token_file", errors.New(`ADMIN-001: admin token_file "x" is not readable: permission denied`), "admin.token_file"},

		// Ambiguous or unknown errors must not report a field.
		{"unknown", errors.New("boom"), ""},
		{"only_one_source", errors.New("CFG-004: only one of a, b may be set"), ""},
		{"invalid_yaml", errors.New("CFG-007: invalid YAML config: bad"), ""},
		{"read_rules_file", errors.New(`CFG-007: read rules file "x": permission denied`), ""},
		{"yaml_config_size", errors.New("CFG-008: YAML config is 10 bytes, limit is 5"), ""},
		{"rules_count_size", errors.New("CFG-008: 12 rules exceed limit 10"), ""},

		// Multi-error: only the first segment counts.
		{"multi_first_rule", errors.New(`CFG-005: rule "a" ttl must be >= 0; CFG-005: max_size must be > 0`), "rules"},
		{"multi_first_max_size", errors.New(`CFG-005: max_size must be > 0; CFG-005: rule "a" ttl must be >= 0`), "max_size"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := configErrorField(tc.err); got != tc.want {
				t.Fatalf("configErrorField(%q) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

// TestP32SetupWarnLogsStaticField proves the Setup WARN carries the static field
// name and never the configured value that triggered the error.
func TestP32SetupWarnLogsStaticField(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	log, buf := setupLogger()
	res := Setup(context.Background(), *log, setupGetenv(map[string]string{
		"TUNNEL_CACHE_RULES":   setupValidRules(),
		"TUNNEL_CACHE_ENABLED": "maybe",
	}))
	if res.Disabled != DisabledConfigInvalid {
		t.Fatalf("reason=%q, want %q", res.Disabled, DisabledConfigInvalid)
	}

	out := buf.String()
	if !strings.Contains(out, `"field":"enabled"`) {
		t.Fatalf("missing static field in WARN: %s", out)
	}
	if strings.Contains(out, "maybe") {
		t.Fatalf("WARN leaked the configured value: %s", out)
	}
	if !strings.Contains(out, `"reason":"config_invalid"`) {
		t.Fatalf("missing config_invalid reason: %s", out)
	}
}

// TestP32SetupRuleNameCannotHijackField is an end-to-end check that a rule named
// after a field (max_size) is reported as rules, and that neither the name nor
// the invalid host value appears in the WARN.
func TestP32SetupRuleNameCannotHijackField(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	dir := t.TempDir()
	configPath := filepath.Join(dir, "cache.yaml")
	const yaml = "cache:\n" +
		"  enabled: true\n" +
		"  rules:\n" +
		"    - name: max_size\n" +
		"      match:\n" +
		"        path_prefixes: [\"/x/\"]\n" +
		"        hosts: [\"bad host\"]\n"
	if err := os.WriteFile(configPath, []byte(yaml), 0o600); err != nil {
		t.Fatalf("write cache config: %v", err)
	}

	log, buf := setupLogger()
	res := Setup(context.Background(), *log, setupGetenv(map[string]string{
		"CLOUDFLARED_CACHE_CONFIG": configPath,
	}))
	if res.Disabled != DisabledConfigInvalid {
		t.Fatalf("reason=%q, want %q", res.Disabled, DisabledConfigInvalid)
	}

	out := buf.String()
	if !strings.Contains(out, `"field":"rules"`) {
		t.Fatalf("rule-level error must report field=rules: %s", out)
	}
	if strings.Contains(out, "max_size") {
		t.Fatalf("WARN leaked the rule name: %s", out)
	}
	if strings.Contains(out, "bad host") {
		t.Fatalf("WARN leaked the invalid host value: %s", out)
	}
}
