package cache

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Requested reports whether cache configuration should be loaded. An explicit
// false master switch takes precedence; otherwise, any rules source requests
// loading so a standalone YAML file can enable caching itself.
func Requested(getenv func(string) string) bool {
	if v := strings.TrimSpace(getenv("TUNNEL_CACHE_ENABLED")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			// Invalid value: return true so Load reports the error at startup.
			return true
		}
		return b
	}

	for _, key := range []string{
		"TUNNEL_CACHE_RULES",
		"TUNNEL_CACHE_RULES_FILE",
		"CLOUDFLARED_CACHE_CONFIG",
	} {
		if strings.TrimSpace(getenv(key)) != "" {
			return true
		}
	}
	return false
}

// Load reads configuration from the process environment.
func Load() (Config, error) { return FromEnv(os.Getenv) }

// FromEnv builds a Config from environment variables. getenv is injectable so
// tests do not depend on process state.
func FromEnv(getenv func(string) string) (Config, error) {
	cfg := DefaultConfig()
	cfg.Source = "env"

	var errs []string
	var warnings []string
	addErr := func(format string, args ...any) { errs = append(errs, fmt.Sprintf(format, args...)) }
	get := func(key string) (string, bool) {
		v := strings.TrimSpace(getenv(key))
		return v, v != ""
	}

	inlineRules, hasInline := get("TUNNEL_CACHE_RULES")
	rulesFile, hasRulesFile := get("TUNNEL_CACHE_RULES_FILE")
	yamlFile, hasYAML := get("CLOUDFLARED_CACHE_CONFIG")

	sources := 0
	for _, ok := range []bool{hasInline, hasRulesFile, hasYAML} {
		if ok {
			sources++
		}
	}
	if sources > 1 {
		addErr("CFG-004: only one of TUNNEL_CACHE_RULES, TUNNEL_CACHE_RULES_FILE, CLOUDFLARED_CACHE_CONFIG may be set")
	}

	if hasYAML {
		info, err := os.Stat(yamlFile)
		if err != nil {
			return cfg, fmt.Errorf("CFG-007: read CLOUDFLARED_CACHE_CONFIG: %w", err)
		}
		if info.Size() > maxRulesBytes {
			return cfg, fmt.Errorf("CFG-008: CLOUDFLARED_CACHE_CONFIG is %d bytes, limit is %d", info.Size(), maxRulesBytes)
		}
		data, err := os.ReadFile(yamlFile)
		if err != nil {
			return cfg, fmt.Errorf("CFG-007: read CLOUDFLARED_CACHE_CONFIG: %w", err)
		}
		parsed, err := ParseYAMLConfig(data)
		if err != nil {
			return cfg, err
		}
		cfg = parsed
		cfg.Source = "yaml"
	}

	// Global overrides: environment wins over file and defaults.
	if v, ok := get("TUNNEL_CACHE_ENABLED"); ok {
		if b, err := strconv.ParseBool(v); err != nil {
			addErr("CFG-005: TUNNEL_CACHE_ENABLED: %v", err)
		} else {
			cfg.Enabled = b
		}
	}
	if v, ok := get("TUNNEL_CACHE_DISK_PATH"); ok {
		cfg.DiskPath = v
	} else if v, ok := get("TUNNEL_CACHE_DIRECTORY"); ok {
		cfg.DiskPath = v
	}
	if v, ok := get("TUNNEL_CACHE_MAX_SIZE"); ok {
		if n, err := ParseByteSize(v); err != nil {
			addErr("CFG-005: TUNNEL_CACHE_MAX_SIZE: %v", err)
		} else {
			cfg.MaxSize = n
		}
	}
	if v, ok := get("TUNNEL_CACHE_MAX_OBJECT_SIZE"); ok {
		if n, err := ParseByteSize(v); err != nil {
			addErr("CFG-005: TUNNEL_CACHE_MAX_OBJECT_SIZE: %v", err)
		} else {
			cfg.MaxObjectSize = n
		}
	}
	if v, ok := get("TUNNEL_CACHE_MIN_FREE_BYTES"); ok {
		if n, err := ParseByteSize(v); err != nil {
			addErr("CFG-005: TUNNEL_CACHE_MIN_FREE_BYTES: %v", err)
		} else {
			cfg.MinFreeBytes = n
		}
	}
	if v, ok := get("TUNNEL_CACHE_MEMORY_INDEX_BUDGET"); ok {
		if n, err := ParseByteSize(v); err != nil {
			addErr("CFG-005: TUNNEL_CACHE_MEMORY_INDEX_BUDGET: %v", err)
		} else {
			cfg.MemoryIndexBudget = n
		}
	}
	if v, ok := get("TUNNEL_CACHE_DURABILITY"); ok {
		cfg.Durability = Durability(strings.ToLower(v))
	}

	applyDuration(get, "TUNNEL_CACHE_DEFAULT_TTL", &cfg.Defaults.TTL, addErr)
	applyDuration(get, "TUNNEL_CACHE_DEFAULT_GRACE", &cfg.Defaults.Grace, addErr)
	applyDuration(get, "TUNNEL_CACHE_DEFAULT_KEEP", &cfg.Defaults.Keep, addErr)

	// Probe.
	if v, ok := get("TUNNEL_CACHE_PROBE_ENABLED"); ok {
		if b, err := strconv.ParseBool(v); err != nil {
			addErr("CFG-005: TUNNEL_CACHE_PROBE_ENABLED: %v", err)
		} else {
			cfg.Probe.Enabled = b
		}
	}
	if v, ok := get("TUNNEL_CACHE_PROBE_SCHEDULER"); ok {
		cfg.Probe.Scheduler = strings.ToLower(v)
	}
	applyDuration(get, "TUNNEL_CACHE_PROBE_SCAN_INTERVAL", &cfg.Probe.ScanInterval, addErr)
	applyDuration(get, "TUNNEL_CACHE_PROBE_MIN_INTERVAL", &cfg.Probe.MinInterval, addErr)
	applyDuration(get, "TUNNEL_CACHE_PROBE_MAX_INTERVAL", &cfg.Probe.MaxInterval, addErr)
	applyDuration(get, "TUNNEL_CACHE_PROBE_TIMEOUT", &cfg.Probe.Timeout, addErr)
	applyDuration(get, "TUNNEL_CACHE_PROBE_BACKOFF_MIN", &cfg.Probe.BackoffMin, addErr)
	applyDuration(get, "TUNNEL_CACHE_PROBE_BACKOFF_MAX", &cfg.Probe.BackoffMax, addErr)
	applyDuration(get, "TUNNEL_CACHE_NOT_FOUND_RECHECK", &cfg.Probe.NotFoundRecheck, addErr)
	applyInt(get, "TUNNEL_CACHE_PROBE_CONCURRENCY", &cfg.Probe.Concurrency, addErr)
	applyInt(get, "TUNNEL_CACHE_NOT_FOUND_CONFIRMATIONS", &cfg.Probe.NotFoundConfirmations, addErr)
	if v, ok := get("TUNNEL_CACHE_PROBE_RATE"); ok {
		if r, err := ParseRate(v); err != nil {
			addErr("CFG-005: TUNNEL_CACHE_PROBE_RATE: %v", err)
		} else {
			cfg.Probe.Rate = r
		}
	}
	if v, ok := get("TUNNEL_CACHE_PROBE_MAX_DOWNLOAD"); ok {
		if n, err := ParseByteSize(v); err != nil {
			addErr("CFG-005: TUNNEL_CACHE_PROBE_MAX_DOWNLOAD: %v", err)
		} else {
			cfg.Probe.MaxDownload = n
		}
	}

	// Stale.
	if v, ok := get("TUNNEL_CACHE_SERVE_STALE_ON_ERROR"); ok {
		if b, err := strconv.ParseBool(v); err != nil {
			addErr("CFG-005: TUNNEL_CACHE_SERVE_STALE_ON_ERROR: %v", err)
		} else {
			cfg.Stale.ServeOnOriginError = b
		}
	}
	if v, ok := get("TUNNEL_CACHE_ALLOW_STALE_ON_500"); ok {
		if b, err := strconv.ParseBool(v); err != nil {
			addErr("CFG-005: TUNNEL_CACHE_ALLOW_STALE_ON_500: %v", err)
		} else {
			cfg.Stale.Allow500 = b
		}
	}
	applyDuration(get, "TUNNEL_CACHE_MAX_STALE", &cfg.Stale.MaxStale, addErr)

	// Admin and observability.
	if v, ok := get("TUNNEL_CACHE_ADMIN_ENABLED"); ok {
		if b, err := strconv.ParseBool(v); err != nil {
			addErr("CFG-005: TUNNEL_CACHE_ADMIN_ENABLED: %v", err)
		} else {
			cfg.Admin.Enabled = b
		}
	}
	if v, ok := get("TUNNEL_CACHE_ADMIN_LISTEN"); ok {
		cfg.Admin.Listen = v
	}
	if v, ok := get("TUNNEL_CACHE_ADMIN_TOKEN_FILE"); ok {
		cfg.Admin.TokenFile = v
	}
	applyBool(get, "TUNNEL_CACHE_METRICS", &cfg.Metrics, addErr)
	applyBool(get, "TUNNEL_CACHE_X_CACHE_HEADER", &cfg.XCacheHeader, addErr)
	applyBool(get, "TUNNEL_CACHE_REDACT_HOST", &cfg.RedactHost, addErr)

	simpleSet := false
	for _, key := range []string{
		"TUNNEL_CACHE_HOSTS", "TUNNEL_CACHE_PATH_PREFIXES", "TUNNEL_CACHE_PATHS",
		"TUNNEL_CACHE_EXTENSIONS", "TUNNEL_CACHE_METHODS", "TUNNEL_CACHE_TTL",
		"TUNNEL_CACHE_GRACE", "TUNNEL_CACHE_KEEP", "TUNNEL_CACHE_IGNORE_NO_CACHE",
		"TUNNEL_CACHE_ANONYMOUS_ONLY", "TUNNEL_CACHE_CLOUDFLARE_TTL",
	} {
		if v, ok := get(key); ok && v != "" {
			simpleSet = true
		}
	}

	switch {
	case hasInline:
		if simpleSet {
			addErr("CFG-004: simple TUNNEL_CACHE_* rule variables conflict with TUNNEL_CACHE_RULES")
		}
		rules, warns, err := ParseRulesJSON([]byte(inlineRules), true)
		if err != nil {
			return cfg, err
		}
		cfg.Rules, warnings = rules, append(warnings, warns...)
		cfg.Source = "json"
	case hasRulesFile:
		if simpleSet {
			addErr("CFG-004: simple TUNNEL_CACHE_* rule variables conflict with TUNNEL_CACHE_RULES_FILE")
		}
		rules, warns, err := ParseRulesFile(rulesFile)
		if err != nil {
			return cfg, err
		}
		cfg.Rules, warnings = rules, append(warnings, warns...)
		cfg.Source = "file"
	case hasYAML:
		if simpleSet {
			addErr("CFG-004: simple TUNNEL_CACHE_* rule variables conflict with CLOUDFLARED_CACHE_CONFIG")
		}
	case simpleSet:
		rule, err := simpleRule(getenv)
		if err != nil {
			addErr("CFG-005: %v", err)
		} else {
			cfg.Rules = []Rule{rule}
		}
		cfg.Source = "env"
	}

	cfg.Warnings = append(cfg.Warnings, warnings...)
	if err := cfg.Validate(); err != nil {
		errs = append(errs, err.Error())
	}
	if len(errs) > 0 {
		return cfg, errors.New(strings.Join(errs, "; "))
	}
	return cfg, nil
}

func simpleRule(getenv func(string) string) (Rule, error) {
	get := func(key string) string { return strings.TrimSpace(getenv(key)) }
	r := Rule{
		Name:          "env-static",
		Hosts:         normalizeHosts(splitCSV(get("TUNNEL_CACHE_HOSTS"))),
		PathPrefixes:  normalizePaths(splitCSV(get("TUNNEL_CACHE_PATH_PREFIXES"))),
		Paths:         normalizePaths(splitCSV(get("TUNNEL_CACHE_PATHS"))),
		Extensions:    normalizeExtensions(splitCSV(get("TUNNEL_CACHE_EXTENSIONS"))),
		Methods:       normalizeMethods(splitCSV(get("TUNNEL_CACHE_METHODS"))),
		Enabled:       true,
		AnonymousOnly: true,
	}
	if len(r.Hosts) == 0 {
		r.Hosts = []string{"*"}
	}
	var err error
	if r.TTL, err = parseOptionalDuration(get("TUNNEL_CACHE_TTL")); err != nil {
		return Rule{}, fmt.Errorf("TUNNEL_CACHE_TTL: %w", err)
	}
	if r.Grace, err = parseOptionalDuration(get("TUNNEL_CACHE_GRACE")); err != nil {
		return Rule{}, fmt.Errorf("TUNNEL_CACHE_GRACE: %w", err)
	}
	if r.Keep, err = parseOptionalDuration(get("TUNNEL_CACHE_KEEP")); err != nil {
		return Rule{}, fmt.Errorf("TUNNEL_CACHE_KEEP: %w", err)
	}
	if v := get("TUNNEL_CACHE_IGNORE_NO_CACHE"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Rule{}, fmt.Errorf("TUNNEL_CACHE_IGNORE_NO_CACHE: %w", err)
		}
		r.IgnoreOriginNoCache = b
	}
	if v := get("TUNNEL_CACHE_ANONYMOUS_ONLY"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Rule{}, fmt.Errorf("TUNNEL_CACHE_ANONYMOUS_ONLY: %w", err)
		}
		r.AnonymousOnly = b
	}
	r.CloudflareTTL = get("TUNNEL_CACHE_CLOUDFLARE_TTL")
	if len(r.PathPrefixes) == 0 && len(r.Paths) == 0 {
		return Rule{}, errors.New("simple mode requires TUNNEL_CACHE_PATH_PREFIXES or TUNNEL_CACHE_PATHS")
	}
	return r, nil
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func applyDuration(get func(string) (string, bool), key string, dst *time.Duration, addErr func(string, ...any)) {
	v, ok := get(key)
	if !ok {
		return
	}
	d, err := ParseDuration(v)
	if err != nil {
		addErr("CFG-005: %s: %v", key, err)
		return
	}
	*dst = d
}

func applyInt(get func(string) (string, bool), key string, dst *int, addErr func(string, ...any)) {
	v, ok := get(key)
	if !ok {
		return
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		addErr("CFG-005: %s: %v", key, err)
		return
	}
	*dst = n
}

func applyBool(get func(string) (string, bool), key string, dst *bool, addErr func(string, ...any)) {
	v, ok := get(key)
	if !ok {
		return
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		addErr("CFG-005: %s: %v", key, err)
		return
	}
	*dst = b
}
