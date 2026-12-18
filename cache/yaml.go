package cache

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// isEmptyCacheYAML reports whether data carries no YAML document content:
// every byte is ASCII space (0x20), LF (0x0A) or CR (0x0D), including an
// empty input (CFG6-13 / D43 §4). It is the single authoritative empty-content
// test; TAB is deliberately excluded and strings.TrimSpace must not be used.
func isEmptyCacheYAML(data []byte) bool {
	for _, b := range data {
		if b != ' ' && b != '\n' && b != '\r' {
			return false
		}
	}
	return true
}

// ParseYAMLConfig parses the standalone cache YAML file
// (CLOUDFLARED_CACHE_CONFIG). Unknown fields are rejected. Empty content
// (space/LF/CR only) is treated as `{}` per D43 §4.
func ParseYAMLConfig(data []byte) (Config, error) {
	if len(data) > maxRulesBytes {
		return Config{}, fmt.Errorf("CFG-008: YAML config is %d bytes, limit is %d", len(data), maxRulesBytes)
	}
	if isEmptyCacheYAML(data) {
		cfg := DefaultConfig()
		cfg.Source = "yaml"
		return cfg, nil
	}
	var root yamlRoot
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&root); err != nil {
		return Config{}, fmt.Errorf("CFG-007: invalid YAML config: %w", err)
	}
	cfg := DefaultConfig()
	yc := root.Cache

	if yc.Enabled != nil {
		cfg.Enabled = *yc.Enabled
	}
	if v := strings.TrimSpace(yc.Directory); v != "" {
		cfg.DiskPath = v
	}
	if v, err := parseOptionalSize(yc.MaxSize); err != nil {
		return Config{}, fmt.Errorf("CFG-005: max_size: %w", err)
	} else if v != nil {
		cfg.MaxSize = *v
	}
	if v, err := parseOptionalSize(yc.MaxObjectSize); err != nil {
		return Config{}, fmt.Errorf("CFG-005: max_object_size: %w", err)
	} else if v != nil {
		cfg.MaxObjectSize = *v
	}
	if v, err := parseOptionalSize(yc.MinFreeBytes); err != nil {
		return Config{}, fmt.Errorf("CFG-005: min_free_bytes: %w", err)
	} else if v != nil {
		cfg.MinFreeBytes = *v
	}
	if v, err := parseOptionalSize(yc.MemoryIndexBudget); err != nil {
		return Config{}, fmt.Errorf("CFG-005: memory_index_budget: %w", err)
	} else if v != nil {
		cfg.MemoryIndexBudget = *v
		cfg.MemoryIndexBudgetSet = true
	}
	if v := strings.TrimSpace(yc.Durability); v != "" {
		cfg.Durability = Durability(strings.ToLower(v))
	}

	if v, err := parseOptionalDuration(yc.Defaults.TTL); err != nil {
		return Config{}, fmt.Errorf("CFG-005: defaults.ttl: %w", err)
	} else if v != nil {
		cfg.Defaults.TTL = *v
	}
	if v, err := parseOptionalDuration(yc.Defaults.Grace); err != nil {
		return Config{}, fmt.Errorf("CFG-005: defaults.grace: %w", err)
	} else if v != nil {
		cfg.Defaults.Grace = *v
	}
	if v, err := parseOptionalDuration(yc.Defaults.Keep); err != nil {
		return Config{}, fmt.Errorf("CFG-005: defaults.keep: %w", err)
	} else if v != nil {
		cfg.Defaults.Keep = *v
	}

	if len(yc.Rules) > 0 {
		if len(yc.Rules) > maxRuleCount {
			return Config{}, fmt.Errorf("CFG-008: %d rules exceed limit %d", len(yc.Rules), maxRuleCount)
		}
		rules := make([]Rule, 0, len(yc.Rules))
		for i, yr := range yc.Rules {
			blob, err := yaml.Marshal(yr)
			if err != nil {
				return Config{}, fmt.Errorf("CFG-008: rule #%d: %w", i, err)
			}
			if len(blob) > maxSingleRuleBytes {
				return Config{}, fmt.Errorf("CFG-008: rule #%d is %d bytes, limit is %d", i, len(blob), maxSingleRuleBytes)
			}
			r, err := yr.toRule()
			if err != nil {
				return Config{}, fmt.Errorf("CFG-007: rule #%d: %w", i, err)
			}
			rules = append(rules, r)
		}
		cfg.Rules = rules
	}

	if err := applyYAMLProbe(&cfg.Probe, yc.Probe); err != nil {
		return Config{}, fmt.Errorf("CFG-005: probe: %w", err)
	}
	if yc.Stale.ServeOnOriginError != nil {
		cfg.Stale.ServeOnOriginError = *yc.Stale.ServeOnOriginError
		cfg.Stale.ServeOnOriginErrorSet = true
	}
	if v, err := parseOptionalDuration(yc.Stale.MaxStale); err != nil {
		return Config{}, fmt.Errorf("CFG-005: stale.max_stale: %w", err)
	} else if v != nil {
		cfg.Stale.MaxStale = *v
		cfg.Stale.MaxStaleSet = true
	}
	if yc.Stale.Allow500 != nil {
		cfg.Stale.Allow500 = *yc.Stale.Allow500
		cfg.Stale.Allow500Set = true
	}

	if yc.Admin.Enabled != nil {
		cfg.Admin.Enabled = *yc.Admin.Enabled
		cfg.Admin.EnabledSet = true
	}
	if v := strings.TrimSpace(yc.Admin.Listen); v != "" {
		cfg.Admin.Listen = v
	}
	if v := strings.TrimSpace(yc.Admin.TokenFile); v != "" {
		cfg.Admin.TokenFile = v
	}

	if yc.Observability.Metrics != nil {
		cfg.Metrics = *yc.Observability.Metrics
		cfg.MetricsSet = true
	}
	if yc.Observability.XCacheHeader != nil {
		cfg.XCacheHeader = *yc.Observability.XCacheHeader
		cfg.XCacheHeaderSet = true
	}
	if yc.Observability.StatusHeader != nil {
		cfg.StatusHeader = *yc.Observability.StatusHeader
	}
	if yc.Observability.RedactHost != nil {
		cfg.RedactHost = *yc.Observability.RedactHost
	}

	cfg.Source = "yaml"
	return cfg, nil
}

func applyYAMLProbe(p *ProbeConfig, y yamlProbe) error {
	if y.Enabled != nil {
		p.Enabled = *y.Enabled
		p.EnabledSet = true
	}
	if v := strings.TrimSpace(y.Scheduler); v != "" {
		p.Scheduler = strings.ToLower(v)
	}
	setDur := func(dst *time.Duration, s, field string) error {
		v, err := parseOptionalDuration(s)
		if err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
		if v != nil {
			*dst = *v
		}
		return nil
	}
	for _, item := range []struct {
		dst   *time.Duration
		s     string
		field string
	}{
		{&p.ScanInterval, y.ScanInterval, "scan_interval"},
		{&p.MinInterval, y.MinInterval, "min_interval"},
		{&p.MaxInterval, y.MaxInterval, "max_interval"},
		{&p.Timeout, y.Timeout, "timeout"},
		{&p.BackoffMin, y.FailureBackoffMin, "failure_backoff_min"},
		{&p.BackoffMax, y.FailureBackoffMax, "failure_backoff_max"},
		{&p.NotFoundRecheck, y.NotFoundRecheck, "not_found_recheck"},
	} {
		if err := setDur(item.dst, item.s, item.field); err != nil {
			return err
		}
	}
	if y.Concurrency != nil {
		p.Concurrency = *y.Concurrency
	}
	if v := strings.TrimSpace(y.Rate); v != "" {
		r, err := ParseRate(v)
		if err != nil {
			return fmt.Errorf("rate: %w", err)
		}
		p.Rate = r
	}
	if v, err := parseOptionalSize(y.MaxDownloadBytes); err != nil {
		return fmt.Errorf("max_download_bytes: %w", err)
	} else if v != nil {
		p.MaxDownload = *v
	}
	if y.NotFoundConfirmations != nil {
		p.NotFoundConfirmations = *y.NotFoundConfirmations
	}
	return nil
}

func parseOptionalSize(s string) (*int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	v, err := ParseByteSize(s)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

type yamlRoot struct {
	Cache yamlCache `yaml:"cache"`
}

type yamlCache struct {
	Enabled           *bool        `yaml:"enabled"`
	Directory         string       `yaml:"directory"`
	MaxSize           string       `yaml:"max_size"`
	MaxObjectSize     string       `yaml:"max_object_size"`
	MinFreeBytes      string       `yaml:"min_free_bytes"`
	MemoryIndexBudget string       `yaml:"memory_index_budget"`
	Durability        string       `yaml:"durability"`
	Defaults          yamlDefaults `yaml:"defaults"`
	Rules             []yamlRule   `yaml:"rules"`
	Probe             yamlProbe    `yaml:"probe"`
	Stale             yamlStale    `yaml:"stale"`
	Admin             yamlAdmin    `yaml:"admin"`
	Observability     yamlObserve  `yaml:"observability"`
}

type yamlDefaults struct {
	TTL   string `yaml:"ttl"`
	Grace string `yaml:"grace"`
	Keep  string `yaml:"keep"`
}

type yamlProbe struct {
	Enabled               *bool  `yaml:"enabled"`
	Scheduler             string `yaml:"scheduler"`
	ScanInterval          string `yaml:"scan_interval"`
	MinInterval           string `yaml:"min_interval"`
	MaxInterval           string `yaml:"max_interval"`
	Concurrency           *int   `yaml:"concurrency"`
	Rate                  string `yaml:"rate"`
	Timeout               string `yaml:"timeout"`
	MaxDownloadBytes      string `yaml:"max_download_bytes"`
	FailureBackoffMin     string `yaml:"failure_backoff_min"`
	FailureBackoffMax     string `yaml:"failure_backoff_max"`
	NotFoundConfirmations *int   `yaml:"not_found_confirmations"`
	NotFoundRecheck       string `yaml:"not_found_recheck"`
}

type yamlStale struct {
	ServeOnOriginError *bool  `yaml:"serve_on_origin_error"`
	MaxStale           string `yaml:"max_stale"`
	Allow500           *bool  `yaml:"allow_500"`
}

type yamlAdmin struct {
	Enabled   *bool  `yaml:"enabled"`
	Listen    string `yaml:"listen"`
	TokenFile string `yaml:"token_file"`
}

type yamlObserve struct {
	Metrics      *bool `yaml:"metrics"`
	XCacheHeader *bool `yaml:"x_cache_header"`
	StatusHeader *bool `yaml:"status_header"`
	RedactHost   *bool `yaml:"redact_host"`
}

type yamlRule struct {
	Name  string         `yaml:"name"`
	Match yamlMatch      `yaml:"match"`
	Cache yamlRulePolicy `yaml:"cache"`
}

type yamlMatch struct {
	Hosts          []string          `yaml:"hosts"`
	PathPrefixes   []string          `yaml:"path_prefixes"`
	Paths          []string          `yaml:"paths"`
	Extensions     []string          `yaml:"extensions"`
	Methods        []string          `yaml:"methods"`
	RequestHeaders map[string]string `yaml:"request_headers"`
}

type yamlRulePolicy struct {
	Enabled             *bool         `yaml:"enabled"`
	TTL                 string        `yaml:"ttl"`
	Grace               string        `yaml:"grace"`
	Keep                string        `yaml:"keep"`
	IgnoreOriginNoCache *bool         `yaml:"ignore_origin_no_cache"`
	AllowCookiePublic   *bool         `yaml:"allow_cookie_public"`
	AnonymousOnly       *bool         `yaml:"anonymous_only"`
	AssumePublicMedia   *bool         `yaml:"assume_public_media"`
	CloudflareTTL       string        `yaml:"cloudflare_ttl"`
	Probe               yamlRuleProbe `yaml:"probe"`
}

type yamlRuleProbe struct {
	Enabled  *bool  `yaml:"enabled"`
	Interval string `yaml:"interval"`
}

func (yr yamlRule) toRule() (Rule, error) {
	r := Rule{
		Name:                 strings.TrimSpace(yr.Name),
		Hosts:                normalizeHosts(yr.Match.Hosts),
		PathPrefixes:         normalizePaths(yr.Match.PathPrefixes),
		Paths:                normalizePaths(yr.Match.Paths),
		Extensions:           normalizeExtensions(yr.Match.Extensions),
		Methods:              normalizeMethods(yr.Match.Methods),
		RequestHeaders:       yr.Match.RequestHeaders,
		Enabled:              boolValue(yr.Cache.Enabled, true),
		IgnoreOriginNoCache:  boolValue(yr.Cache.IgnoreOriginNoCache, false),
		AllowCookiePublic:    boolValue(yr.Cache.AllowCookiePublic, false),
		AnonymousOnly:        boolValue(yr.Cache.AnonymousOnly, true),
		AssumePublicMedia:    boolValue(yr.Cache.AssumePublicMedia, false),
		CloudflareTTL:        strings.TrimSpace(yr.Cache.CloudflareTTL),
		AllowCookiePublicSet: yr.Cache.AllowCookiePublic != nil,
		AnonymousOnlySet:     yr.Cache.AnonymousOnly != nil,
		AssumePublicMediaSet: yr.Cache.AssumePublicMedia != nil,
	}
	if len(r.Hosts) == 0 {
		r.Hosts = []string{"*"}
	}
	var err error
	if r.TTL, err = parseOptionalDuration(yr.Cache.TTL); err != nil {
		return Rule{}, fmt.Errorf("cache.ttl: %w", err)
	}
	if r.Grace, err = parseOptionalDuration(yr.Cache.Grace); err != nil {
		return Rule{}, fmt.Errorf("cache.grace: %w", err)
	}
	if r.Keep, err = parseOptionalDuration(yr.Cache.Keep); err != nil {
		return Rule{}, fmt.Errorf("cache.keep: %w", err)
	}
	if yr.Cache.Probe.Enabled != nil || yr.Cache.Probe.Interval != "" {
		p := &ProbeConfig{Enabled: boolValue(yr.Cache.Probe.Enabled, false), EnabledSet: yr.Cache.Probe.Enabled != nil}
		if yr.Cache.Probe.Interval != "" {
			d, err := ParseDuration(yr.Cache.Probe.Interval)
			if err != nil {
				return Rule{}, fmt.Errorf("cache.probe.interval: %w", err)
			}
			p.Interval = d
		}
		r.Probe = p
	}
	return r, nil
}
