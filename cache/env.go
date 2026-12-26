package cache

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// Requested reports whether cache configuration should be loaded. It is the
// env-only view of the payload-source formula; SetupWithSources additionally
// considers the main-config cache node and the CLI selector.
//
// A payload source requests loading even when TUNNEL_CACHE_ENABLED=false, so a
// valid config can stay disabled with a non-nil Engine. A non-empty
// TUNNEL_CACHE_ENABLED=true also requests loading; a non-empty invalid value
// requests loading so the parser can report CFG-005 rather than silently
// ignoring it.
func Requested(getenv func(string) string) bool {
	_, standaloneSelected := SelectConfigFile("", getenv("CLOUDFLARED_CACHE_CONFIG"))
	return requestedWithSources(false, standaloneSelected, getenv)
}

// requestedWithSources is the full payload-source/request formula. mainPresent
// and standaloneSelected are resolved by Setup before any file is read.
func requestedWithSources(mainPresent, standaloneSelected bool, getenv func(string) string) bool {
	if mainPresent || standaloneSelected || hasNonEnabledCacheEnvSetting(getenv) {
		return true
	}
	enabled, set, invalid := envEnabledState(getenv)
	if invalid {
		return true
	}
	return set && enabled
}

// envEnabledState parses TUNNEL_CACHE_ENABLED without calling Validate. set
// means the trimmed value is non-empty; invalid means it is non-empty but not a
// bool. An invalid value still requests loading so CFG-005 is reported.
func envEnabledState(getenv func(string) string) (enabled, set, invalid bool) {
	raw := strings.TrimSpace(getenv("TUNNEL_CACHE_ENABLED"))
	if raw == "" {
		return false, false, false
	}
	b, err := strconv.ParseBool(raw)
	if err != nil {
		return false, true, true
	}
	return b, true, false
}

// hasCacheEnvSource reports whether any TUNNEL_CACHE_* setting participates in
// the cache config, including TUNNEL_CACHE_ENABLED alone. It excludes
// CLOUDFLARED_CACHE_CONFIG, which is a file selector expressed as the
// standalone source, not an env field layer.
func hasCacheEnvSource(getenv func(string) string) bool {
	if _, set, _ := envEnabledState(getenv); set {
		return true
	}
	return hasNonEnabledCacheEnvSetting(getenv)
}

// Load reads configuration from the process environment.
func Load() (Config, error) { return FromEnv(os.Getenv) }

// envSimpleRuleKeys is the simple-rule variable set (simpleSet identity,
// including TTL/GRACE/KEEP per CFG6-12).
var envSimpleRuleKeys = []string{
	"TUNNEL_CACHE_HOSTS", "TUNNEL_CACHE_PATH_PREFIXES", "TUNNEL_CACHE_PATHS",
	"TUNNEL_CACHE_EXTENSIONS", "TUNNEL_CACHE_METHODS", "TUNNEL_CACHE_TTL",
	"TUNNEL_CACHE_GRACE", "TUNNEL_CACHE_KEEP", "TUNNEL_CACHE_IGNORE_NO_CACHE",
	"TUNNEL_CACHE_ANONYMOUS_ONLY", "TUNNEL_CACHE_CLOUDFLARE_TTL",
}

// envPayloadSourceKeys is the exact env field whitelist from design §3.1.1:
// the 45 non-ENABLED TUNNEL_CACHE_* variables read by this package.
var envPayloadSourceKeys = []string{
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

func envGet(getenv func(string) string, key string) (string, bool) {
	v := strings.TrimSpace(getenv(key))
	return v, v != ""
}

// envRuleSourcesResult reports which env rule sources are present (CFG6-12
// source-level detection, independent of file contents).
type envRuleSourcesResult struct {
	Simple    bool
	Inline    bool
	RulesFile bool
}

// envRuleSources identifies the three env rule sources for reuse by the
// cross-source CFG-004 check (T-CFG6-5) and the legacy FromEnv wrapper.
func envRuleSources(getenv func(string) string) envRuleSourcesResult {
	var r envRuleSourcesResult
	if _, ok := envGet(getenv, "TUNNEL_CACHE_RULES"); ok {
		r.Inline = true
	}
	if _, ok := envGet(getenv, "TUNNEL_CACHE_RULES_FILE"); ok {
		r.RulesFile = true
	}
	for _, key := range envSimpleRuleKeys {
		if _, ok := envGet(getenv, key); ok {
			r.Simple = true
			break
		}
	}
	return r
}

// hasNonEnabledCacheEnvSetting reports whether any §3.1.1 whitelist variable
// is non-empty after trimming. TUNNEL_CACHE_ENABLED and
// CLOUDFLARED_CACHE_CONFIG are deliberately excluded; non-empty invalid values
// still count.
func hasNonEnabledCacheEnvSetting(getenv func(string) string) bool {
	for _, key := range envPayloadSourceKeys {
		if _, ok := envGet(getenv, key); ok {
			return true
		}
	}
	return false
}

// FromEnvLayer parses TUNNEL_CACHE_* variables into a ConfigLayer. It never
// reads CLOUDFLARED_CACHE_CONFIG, does not call Config.Validate and does not
// perform cross-source CFG-004 checks. Whitespace-only values are unset;
// invalid non-empty values produce field errors and other fields keep parsing.
// Env-internal rule source conflicts are appended as CFG-004 errors.
func FromEnvLayer(getenv func(string) string) (ConfigLayer, []string, error) {
	layer, warnings, err, _ := fromEnvLayerInternal(getenv, false)
	return layer, warnings, err
}

// fromEnvLayerInternal is shared by FromEnvLayer and the legacy FromEnv
// wrapper. suppressSimple lets the wrapper reproduce the legacy switch branch
// where CLOUDFLARED_CACHE_CONFIG takes precedence over simple env variables
// (only the wrapper knows about that selector). fatal reports a rule-source
// parse error that the wrapper must return directly (legacy early-return).
func fromEnvLayerInternal(getenv func(string) string, suppressSimple bool) (ConfigLayer, []string, error, bool) {
	var layer ConfigLayer
	var errs []string
	var warnings []string
	addErr := func(format string, args ...any) { errs = append(errs, fmt.Sprintf(format, args...)) }
	get := func(key string) (string, bool) { return envGet(getenv, key) }
	sources := envRuleSources(getenv)

	if sources.Inline && sources.RulesFile {
		// Legacy wording retained for error-text compatibility.
		addErr("CFG-004: only one of TUNNEL_CACHE_RULES, TUNNEL_CACHE_RULES_FILE, CLOUDFLARED_CACHE_CONFIG may be set")
	}

	setBool := func(key string, dst *Optional[bool]) {
		v, ok := get(key)
		if !ok {
			return
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			addErr("CFG-005: %s: %v", key, err)
			return
		}
		*dst = Optional[bool]{Set: true, Value: b}
	}
	setSize := func(key string, dst *Optional[FlexByteSize]) {
		v, ok := get(key)
		if !ok {
			return
		}
		n, err := ParseByteSize(v)
		if err != nil {
			addErr("CFG-005: %s: %v", key, err)
			return
		}
		*dst = Optional[FlexByteSize]{Set: true, Value: FlexByteSize(n)}
	}
	setDuration := func(key string, dst *Optional[FlexDuration]) {
		v, ok := get(key)
		if !ok {
			return
		}
		d, err := ParseDuration(v)
		if err != nil {
			addErr("CFG-005: %s: %v", key, err)
			return
		}
		*dst = Optional[FlexDuration]{Set: true, Value: FlexDuration(d)}
	}
	setInt := func(key string, dst *Optional[int]) {
		v, ok := get(key)
		if !ok {
			return
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			addErr("CFG-005: %s: %v", key, err)
			return
		}
		*dst = Optional[int]{Set: true, Value: n}
	}

	setBool("TUNNEL_CACHE_ENABLED", &layer.Enabled)
	if v, ok := get("TUNNEL_CACHE_DISK_PATH"); ok {
		layer.DiskPath = Optional[string]{Set: true, Value: v}
	} else if v, ok := get("TUNNEL_CACHE_DIRECTORY"); ok {
		layer.DiskPath = Optional[string]{Set: true, Value: v}
	}
	setSize("TUNNEL_CACHE_MAX_SIZE", &layer.MaxSize)
	setSize("TUNNEL_CACHE_MAX_OBJECT_SIZE", &layer.MaxObjectSize)
	setSize("TUNNEL_CACHE_MIN_FREE_BYTES", &layer.MinFreeBytes)
	setSize("TUNNEL_CACHE_MEMORY_INDEX_BUDGET", &layer.MemoryIndexBudget)
	if v, ok := get("TUNNEL_CACHE_DURABILITY"); ok {
		layer.Durability = Optional[Durability]{Set: true, Value: Durability(strings.ToLower(v))}
	}
	setDuration("TUNNEL_CACHE_DEFAULT_TTL", &layer.Defaults.TTL)
	setDuration("TUNNEL_CACHE_DEFAULT_GRACE", &layer.Defaults.Grace)
	setDuration("TUNNEL_CACHE_DEFAULT_KEEP", &layer.Defaults.Keep)

	// Probe.
	setBool("TUNNEL_CACHE_PROBE_ENABLED", &layer.Probe.Enabled)
	if v, ok := get("TUNNEL_CACHE_PROBE_SCHEDULER"); ok {
		layer.Probe.Scheduler = Optional[string]{Set: true, Value: strings.ToLower(v)}
	}
	setDuration("TUNNEL_CACHE_PROBE_SCAN_INTERVAL", &layer.Probe.ScanInterval)
	setDuration("TUNNEL_CACHE_PROBE_MIN_INTERVAL", &layer.Probe.MinInterval)
	setDuration("TUNNEL_CACHE_PROBE_MAX_INTERVAL", &layer.Probe.MaxInterval)
	setDuration("TUNNEL_CACHE_PROBE_TIMEOUT", &layer.Probe.Timeout)
	setDuration("TUNNEL_CACHE_PROBE_BACKOFF_MIN", &layer.Probe.BackoffMin)
	setDuration("TUNNEL_CACHE_PROBE_BACKOFF_MAX", &layer.Probe.BackoffMax)
	setDuration("TUNNEL_CACHE_NOT_FOUND_RECHECK", &layer.Probe.NotFoundRecheck)
	setInt("TUNNEL_CACHE_PROBE_CONCURRENCY", &layer.Probe.Concurrency)
	setInt("TUNNEL_CACHE_NOT_FOUND_CONFIRMATIONS", &layer.Probe.NotFoundConfirmations)
	if v, ok := get("TUNNEL_CACHE_PROBE_RATE"); ok {
		r, err := ParseRate(v)
		if err != nil {
			addErr("CFG-005: TUNNEL_CACHE_PROBE_RATE: %v", err)
		} else {
			layer.Probe.Rate = Optional[Rate]{Set: true, Value: r}
		}
	}
	setSize("TUNNEL_CACHE_PROBE_MAX_DOWNLOAD", &layer.Probe.MaxDownload)

	// Stale.
	setBool("TUNNEL_CACHE_SERVE_STALE_ON_ERROR", &layer.Stale.ServeOnOriginError)
	setBool("TUNNEL_CACHE_ALLOW_STALE_ON_500", &layer.Stale.Allow500)
	setDuration("TUNNEL_CACHE_MAX_STALE", &layer.Stale.MaxStale)

	// Admin and observability.
	setBool("TUNNEL_CACHE_ADMIN_ENABLED", &layer.Admin.Enabled)
	if v, ok := get("TUNNEL_CACHE_ADMIN_LISTEN"); ok {
		layer.Admin.Listen = Optional[string]{Set: true, Value: v}
	}
	if v, ok := get("TUNNEL_CACHE_ADMIN_TOKEN_FILE"); ok {
		layer.Admin.TokenFile = Optional[string]{Set: true, Value: v}
	}
	setBool("TUNNEL_CACHE_METRICS", &layer.Observability.Metrics)
	setBool("TUNNEL_CACHE_X_CACHE_HEADER", &layer.Observability.XCacheHeader)
	setBool("TUNNEL_CACHE_STATUS_HEADER", &layer.Observability.StatusHeader)
	setBool("TUNNEL_CACHE_REDACT_HOST", &layer.Observability.RedactHost)

	// Logging overlay (CFG-010). CLOUDFLARED_CACHE_LOG_* variables are pure
	// per-field overlays: they are deliberately absent from envPayloadSourceKeys,
	// so they never make the cache requested by themselves and only take
	// effect when the cache is otherwise configured. Enum values are lowercased
	// like TUNNEL_CACHE_DURABILITY; invalid values fail validation (CFG-010).
	if v, ok := get("CLOUDFLARED_CACHE_LOG_LEVEL"); ok {
		layer.Logging.Level = Optional[LoggingLevel]{Set: true, Value: LoggingLevel(strings.ToLower(v))}
	}
	if v, ok := get("CLOUDFLARED_CACHE_LOG_OUTPUT"); ok {
		layer.Logging.Output = Optional[LoggingOutput]{Set: true, Value: LoggingOutput(strings.ToLower(v))}
	}
	if v, ok := get("CLOUDFLARED_CACHE_LOG_FILE"); ok {
		layer.Logging.File = Optional[string]{Set: true, Value: v}
	}
	if v, ok := get("CLOUDFLARED_CACHE_LOG_FORMAT"); ok {
		layer.Logging.Format = Optional[LoggingFormat]{Set: true, Value: LoggingFormat(strings.ToLower(v))}
	}

	switch {
	case sources.Inline:
		if sources.Simple {
			addErr("CFG-004: simple TUNNEL_CACHE_* rule variables conflict with TUNNEL_CACHE_RULES")
		}
		inline, _ := get("TUNNEL_CACHE_RULES")
		rules, warns, err := ParseRulesJSON([]byte(inline), true)
		if err != nil {
			return layer, nil, err, true
		}
		layer.Rules = Optional[[]Rule]{Set: true, Value: rules}
		warnings = append(warnings, warns...)
	case sources.RulesFile:
		if sources.Simple {
			addErr("CFG-004: simple TUNNEL_CACHE_* rule variables conflict with TUNNEL_CACHE_RULES_FILE")
		}
		rulesFile, _ := get("TUNNEL_CACHE_RULES_FILE")
		rules, warns, err := ParseRulesFile(rulesFile)
		if err != nil {
			return layer, nil, err, true
		}
		layer.Rules = Optional[[]Rule]{Set: true, Value: rules}
		warnings = append(warnings, warns...)
	case sources.Simple && !suppressSimple:
		rule, err := simpleRule(getenv)
		if err != nil {
			addErr("CFG-005: %v", err)
		} else {
			layer.Rules = Optional[[]Rule]{Set: true, Value: []Rule{rule}}
		}
	}

	if len(errs) > 0 {
		return layer, warnings, errors.New(strings.Join(errs, "; ")), false
	}
	return layer, warnings, nil, false
}

// FromEnv builds a Config from environment variables. It keeps the legacy API:
// CLOUDFLARED_CACHE_CONFIG is still read here (ParseYAMLConfig), env fields are
// parsed once by FromEnvLayer and overlaid, derived *Set markers are restored,
// and the merged config is validated once.
func FromEnv(getenv func(string) string) (Config, error) {
	cfg := DefaultConfig()
	cfg.Source = "env"
	get := func(key string) (string, bool) { return envGet(getenv, key) }
	sources := envRuleSources(getenv)

	yamlFile, hasYAML := get("CLOUDFLARED_CACHE_CONFIG")
	if hasYAML {
		f, info, reason := openRegularInput(yamlFile)
		if reason != "" {
			return cfg, fmt.Errorf("CFG-007: read CLOUDFLARED_CACHE_CONFIG: %s", reason)
		}
		defer func() { _ = f.Close() }()
		if info.Size() > maxRulesBytes {
			return cfg, fmt.Errorf("CFG-008: CLOUDFLARED_CACHE_CONFIG is %d bytes, limit is %d", info.Size(), maxRulesBytes)
		}
		data, err := io.ReadAll(io.LimitReader(f, maxRulesBytes+1))
		if err != nil {
			return cfg, fmt.Errorf("CFG-007: read CLOUDFLARED_CACHE_CONFIG: read failed")
		}
		if len(data) > maxRulesBytes {
			return cfg, fmt.Errorf("CFG-008: CLOUDFLARED_CACHE_CONFIG is %d bytes, limit is %d", len(data), maxRulesBytes)
		}
		parsed, err := ParseYAMLConfig(data)
		if err != nil {
			return cfg, err
		}
		cfg = parsed
		cfg.Source = "yaml"
	}

	suppressSimple := hasYAML && !sources.Inline && !sources.RulesFile
	layer, warnings, layerErr, fatal := fromEnvLayerInternal(getenv, suppressSimple)
	if err := applyLayer(&cfg, layer); err != nil {
		return cfg, fmt.Errorf("CFG-005: %v", err)
	}
	applyLegacySetMarkers(&cfg, get)
	if fatal {
		// Legacy early return: rule parse errors discard earlier accumulated errors.
		return cfg, layerErr
	}

	switch {
	case sources.Inline:
		cfg.Source = "json"
	case sources.RulesFile:
		cfg.Source = "file"
	case hasYAML:
		cfg.Source = "yaml"
	default:
		cfg.Source = "env"
	}
	cfg.Warnings = append(cfg.Warnings, warnings...)

	var parts []string
	if hasYAML && (sources.Inline || sources.RulesFile) && !(sources.Inline && sources.RulesFile) {
		parts = append(parts, "CFG-004: only one of TUNNEL_CACHE_RULES, TUNNEL_CACHE_RULES_FILE, CLOUDFLARED_CACHE_CONFIG may be set")
	}
	if layerErr != nil {
		parts = append(parts, layerErr.Error())
	}
	if hasYAML && !sources.Inline && !sources.RulesFile && sources.Simple {
		parts = append(parts, "CFG-004: simple TUNNEL_CACHE_* rule variables conflict with CLOUDFLARED_CACHE_CONFIG")
	}
	if err := cfg.Validate(); err != nil {
		parts = append(parts, err.Error())
	}
	if len(parts) > 0 {
		return cfg, errors.New(strings.Join(parts, "; "))
	}
	return cfg, nil
}

// applyLegacySetMarkers restores the explicit-setting markers that FromEnv
// historically derived from env key presence (including parse-error cases).
func applyLegacySetMarkers(cfg *Config, get func(string) (string, bool)) {
	if _, ok := get("TUNNEL_CACHE_MEMORY_INDEX_BUDGET"); ok {
		cfg.MemoryIndexBudgetSet = true
	}
	if _, ok := get("TUNNEL_CACHE_PROBE_ENABLED"); ok {
		cfg.Probe.EnabledSet = true
	}
	if _, ok := get("TUNNEL_CACHE_SERVE_STALE_ON_ERROR"); ok {
		cfg.Stale.ServeOnOriginErrorSet = true
	}
	if _, ok := get("TUNNEL_CACHE_MAX_STALE"); ok {
		cfg.Stale.MaxStaleSet = true
	}
	if _, ok := get("TUNNEL_CACHE_ALLOW_STALE_ON_500"); ok {
		cfg.Stale.Allow500Set = true
	}
	if _, ok := get("TUNNEL_CACHE_ADMIN_ENABLED"); ok {
		cfg.Admin.EnabledSet = true
	}
	if _, ok := get("TUNNEL_CACHE_METRICS"); ok {
		cfg.MetricsSet = true
	}
	if _, ok := get("TUNNEL_CACHE_X_CACHE_HEADER"); ok {
		cfg.XCacheHeaderSet = true
	}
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
		r.AnonymousOnlySet = true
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
