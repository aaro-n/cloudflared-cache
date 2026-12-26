package cache

import (
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"time"
)

// Durability controls how much cache state survives a restart.
type Durability string

const (
	DurabilityNone Durability = "none"
	DurabilityMeta Durability = "meta"
	DurabilityFull Durability = "full"
)

// Default storage values from docs/config-reference.md.
const (
	DefaultDiskPath          = "/var/cache/cloudflared"
	DefaultMaxSize           = int64(2) << 30  // 2 GiB
	DefaultMaxObjectSize     = int64(64) << 20 // 64 MiB
	DefaultMemoryIndexBudget = int64(32) << 20 // 32 MiB
)

// ConfigError marks invalid configuration, which must fail startup (CFG-005).
// Non-config errors (future storage init) may be downgraded by the caller.
type ConfigError struct{ Err error }

func (e *ConfigError) Error() string { return e.Err.Error() }
func (e *ConfigError) Unwrap() error { return e.Err }

// Freshness is the default TTL / grace / keep for a rule.
type Freshness struct {
	TTL   time.Duration
	Grace time.Duration
	Keep  time.Duration
}

// StaleConfig controls stale-on-error behavior.
type StaleConfig struct {
	ServeOnOriginError bool
	MaxStale           time.Duration
	Allow500           bool

	// *Set records explicit user settings (D55/PD-07). Defaults never set them,
	// so an explicit value equal to the default still counts as a request.
	ServeOnOriginErrorSet bool
	MaxStaleSet           bool
	Allow500Set           bool
}

// ProbeConfig controls the optional background probe scheduler.
type ProbeConfig struct {
	Enabled bool
	// EnabledSet distinguishes "explicit false" from "inherit global".
	EnabledSet            bool
	Scheduler             string
	Interval              time.Duration
	ScanInterval          time.Duration
	MinInterval           time.Duration
	MaxInterval           time.Duration
	Concurrency           int
	Rate                  Rate
	Timeout               time.Duration
	MaxDownload           int64
	BackoffMin            time.Duration
	BackoffMax            time.Duration
	NotFoundConfirmations int
	NotFoundRecheck       time.Duration
}

// AdminConfig controls the optional local admin API.
type AdminConfig struct {
	Enabled   bool
	Listen    string
	TokenFile string

	// EnabledSet records an explicit admin.enabled (D55/PD-07).
	EnabledSet bool
}

// Rule is one cache rule. The first matching rule wins.
type Rule struct {
	Name string
	// Match
	Hosts          []string
	PathPrefixes   []string
	Paths          []string
	Extensions     []string
	Methods        []string
	RequestHeaders map[string]string
	// Policy
	Enabled             bool
	TTL                 *time.Duration
	Grace               *time.Duration
	Keep                *time.Duration
	IgnoreOriginNoCache bool
	AllowCookiePublic   bool
	AnonymousOnly       bool
	AssumePublicMedia   bool
	CloudflareTTL       string
	Probe               *ProbeConfig

	// *Set records explicit user settings (D55/PD-07) so a value equal to the
	// default still counts as a request for a not-yet-implemented behavior.
	AllowCookiePublicSet bool
	AnonymousOnlySet     bool
	AssumePublicMediaSet bool
}

// Config is the fully resolved cache configuration.
type Config struct {
	Enabled           bool
	DiskPath          string
	MaxSize           int64
	MaxObjectSize     int64
	MinFreeBytes      int64
	MemoryIndexBudget int64
	// MemoryIndexBudgetSet records an explicit memory_index_budget (D55/PD-07).
	MemoryIndexBudgetSet bool
	Durability           Durability

	Defaults Freshness
	Stale    StaleConfig
	Probe    ProbeConfig
	Admin    AdminConfig
	// Logging controls the engine logger (CFG-010): all dimensions default
	// to inherit, i.e. exactly the injected cloudflared logger.
	Logging LoggingConfig
	// SitesDirectory loads additional rules from a sites-enabled style
	// directory at startup (CFG-011); empty means no directory.
	SitesDirectory string

	Metrics bool
	// MetricsSet records whether the user explicitly set metrics (env/YAML/
	// layer). D55: only an explicit metrics=true is config_unsupported; the
	// default true value must not disable the cache.
	MetricsSet   bool
	XCacheHeader bool
	// XCacheHeaderSet records an explicit x_cache_header (D55/PD-07).
	XCacheHeaderSet bool
	// StatusHeader controls the X-Cloudflared-Cache diagnostic response header.
	// It is independent of the Abandoned x_cache_header field and defaults on.
	StatusHeader bool
	RedactHost   bool

	Rules    []Rule
	Source   string   // env | json | file | yaml
	Warnings []string // non-fatal issues to log
}

// DefaultConfig returns the built-in defaults. Cache is disabled by default.
func DefaultConfig() Config {
	return Config{
		Enabled:           false,
		DiskPath:          DefaultDiskPath,
		MaxSize:           DefaultMaxSize,
		MaxObjectSize:     DefaultMaxObjectSize,
		MinFreeBytes:      0,
		MemoryIndexBudget: DefaultMemoryIndexBudget,
		Durability:        DurabilityMeta,
		Defaults: Freshness{
			TTL:   time.Hour,
			Grace: 30 * time.Minute,
			Keep:  24 * time.Hour,
		},
		Stale: StaleConfig{
			ServeOnOriginError: true,
			MaxStale:           30 * time.Minute,
			Allow500:           false,
		},
		Probe: ProbeConfig{
			Enabled:               false,
			Scheduler:             "edf",
			ScanInterval:          5 * time.Minute,
			MinInterval:           15 * time.Minute,
			MaxInterval:           60 * time.Minute,
			Concurrency:           1,
			Rate:                  Rate{Count: 2, Per: time.Minute},
			Timeout:               30 * time.Second,
			MaxDownload:           64 << 20,
			BackoffMin:            time.Minute,
			BackoffMax:            time.Hour,
			NotFoundConfirmations: 2,
			NotFoundRecheck:       time.Minute,
		},
		Admin: AdminConfig{
			Enabled: false,
			Listen:  "127.0.0.1:8080",
		},
		Logging: LoggingConfig{
			Level:  LogLevelInherit,
			Output: LogOutputInherit,
			Format: LogFormatInherit,
		},
		Metrics:      true,
		XCacheHeader: false,
		StatusHeader: true,
		RedactHost:   false,
	}
}

// Validate checks the resolved config. Errors are prefixed with the requirement
// code so operators can map them back to docs/requirements.md.
func (c Config) Validate() error {
	var errs []string
	add := func(code, format string, args ...any) {
		errs = append(errs, fmt.Sprintf("%s: %s", code, fmt.Sprintf(format, args...)))
	}

	for _, msg := range validateLogging(c.Logging) {
		errs = append(errs, msg)
	}
	if c.SitesDirectory != "" {
		if !filepath.IsAbs(c.SitesDirectory) {
			add("CFG-011", "sites_directory %q must be an absolute path", c.SitesDirectory)
		}
	}

	switch c.Durability {
	case DurabilityNone, DurabilityMeta, DurabilityFull:
	default:
		add("CFG-005", "invalid durability %q (want none|meta|full)", c.Durability)
	}
	if c.MaxSize <= 0 {
		add("CFG-005", "max_size must be > 0")
	}
	if c.MaxObjectSize <= 0 {
		add("CFG-005", "max_object_size must be > 0")
	}
	if c.MaxObjectSize > c.MaxSize {
		add("CFG-005", "max_object_size (%d) must be <= max_size (%d)", c.MaxObjectSize, c.MaxSize)
	}
	if c.MinFreeBytes < 0 {
		add("CFG-005", "min_free_bytes must be >= 0")
	}
	if c.MemoryIndexBudget <= 0 {
		add("CFG-005", "memory_index_budget must be > 0")
	}
	if c.Defaults.TTL < 0 {
		add("CFG-005", "default ttl must be >= 0")
	}
	if c.Defaults.Grace < 0 {
		add("CFG-005", "default grace must be >= 0")
	}
	if c.Defaults.Keep < 0 {
		add("CFG-005", "default keep must be >= 0")
	}
	if c.Stale.MaxStale < 0 {
		add("CFG-005", "max_stale must be >= 0")
	}

	if c.Probe.Enabled && !c.Enabled {
		add("CFG-005", "probe.enabled requires cache.enabled")
	}
	if c.Probe.Scheduler != "edf" {
		add("CFG-005", "probe scheduler %q not allowed (only \"edf\")", c.Probe.Scheduler)
	}
	if c.Probe.MinInterval > c.Probe.MaxInterval {
		add("CFG-005", "probe min_interval must be <= max_interval")
	}
	if c.Probe.MinInterval <= 0 || c.Probe.MaxInterval <= 0 {
		add("CFG-005", "probe min_interval/max_interval must be > 0")
	}
	if c.Probe.Concurrency <= 0 {
		add("CFG-005", "probe concurrency must be > 0")
	}
	if c.Probe.ScanInterval <= 0 {
		add("CFG-005", "probe scan_interval must be > 0")
	}
	if c.Probe.MaxDownload <= 0 {
		add("CFG-005", "probe max_download must be > 0")
	}
	if c.Probe.Rate.Zero() {
		add("CFG-005", "probe rate must be > 0")
	}
	if c.Probe.Timeout <= 0 {
		add("CFG-005", "probe timeout must be > 0")
	}
	if c.Probe.BackoffMin <= 0 || c.Probe.BackoffMax <= 0 {
		add("CFG-005", "probe backoff must be > 0")
	}
	if c.Probe.BackoffMin > c.Probe.BackoffMax {
		add("CFG-005", "probe backoff_min must be <= backoff_max")
	}
	if c.Probe.NotFoundConfirmations < 1 {
		add("CFG-005", "not_found_confirmations must be >= 1")
	}
	if c.Probe.NotFoundRecheck <= 0 {
		add("CFG-005", "not_found_recheck must be > 0")
	}

	if c.Admin.Enabled {
		if !isLoopbackListen(c.Admin.Listen) && c.Admin.TokenFile == "" {
			add("ADMIN-001", "admin listen %q is not loopback and no token_file is set", c.Admin.Listen)
		}
		if c.Admin.TokenFile != "" {
			// Open with the same safe open/fstat path as other config inputs:
			// a FIFO or device must never block startup validation, and a
			// symlink is not followed. The opened fd is closed without reading.
			f, info, reason := openRegularInput(c.Admin.TokenFile)
			switch {
			case reason == "not a regular file":
				add("ADMIN-001", "admin token_file %q must be a regular file", c.Admin.TokenFile)
			case reason != "":
				add("ADMIN-001", "admin token_file %q is not readable: %s", c.Admin.TokenFile, reason)
			default:
				_ = f.Close()
				if info.Mode().Perm()&0o077 != 0 {
					add("ADMIN-001", "admin token_file %q must not be group/world accessible; use chmod 600", c.Admin.TokenFile)
				}
			}
		}
	}

	if c.Enabled && len(c.Rules) == 0 {
		add("CFG-005", "cache enabled but no rules configured")
	}
	seen := map[string]bool{}
	for i, r := range c.Rules {
		label := r.Name
		if label == "" {
			label = fmt.Sprintf("#%d", i)
			add("CFG-005", "rule %s has empty name", label)
		}
		if seen[r.Name] && r.Name != "" {
			add("CFG-005", "duplicate rule name %q", r.Name)
		}
		seen[r.Name] = true
		if len(r.PathPrefixes) == 0 && len(r.Paths) == 0 {
			add("CFG-005", "rule %q must set path_prefixes or paths", label)
		}
		for _, host := range r.Hosts {
			if !validRuleHost(host) {
				add("CFG-005", "rule %q has invalid host %q", label, host)
			}
		}
		for _, m := range r.Methods {
			switch strings.ToUpper(m) {
			case "GET", "HEAD":
			default:
				add("CFG-005", "rule %q method %q not allowed (GET|HEAD)", label, m)
			}
		}
		headerNames := make(map[string]bool, len(r.RequestHeaders))
		for name := range r.RequestHeaders {
			if !validHeaderFieldName(name) {
				add("CFG-005", "rule %q has invalid request_headers name %q", label, name)
				continue
			}
			lower := strings.ToLower(name)
			if headerNames[lower] {
				add("CFG-005", "rule %q has duplicate request_headers condition %q (names are case-insensitive)", label, name)
				continue
			}
			headerNames[lower] = true
		}
		if r.TTL != nil && *r.TTL < 0 {
			add("CFG-005", "rule %q ttl must be >= 0", label)
		}
		if r.Grace != nil && *r.Grace < 0 {
			add("CFG-005", "rule %q grace must be >= 0", label)
		}
		if r.Keep != nil && *r.Keep < 0 {
			add("CFG-005", "rule %q keep must be >= 0", label)
		}
		if r.AssumePublicMedia && r.AllowCookiePublic {
			add("CFG-005", "rule %q cannot set assume_public_media and allow_cookie_public together", label)
		}
		if r.AssumePublicMedia && !r.AnonymousOnly {
			add("CFG-005", "rule %q assume_public_media requires anonymous_only", label)
		}
		if r.CloudflareTTL != "" {
			if _, err := ParseDuration(r.CloudflareTTL); err != nil {
				add("CFG-005", "rule %q invalid cloudflare_ttl: %v", label, err)
			}
		}
	}

	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func isLoopbackListen(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		host = listen
	}
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if host == "" {
		return false // binds all interfaces
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
