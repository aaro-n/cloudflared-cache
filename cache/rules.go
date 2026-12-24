package cache

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	maxInlineRulesBytes  = 64 << 10
	warnInlineRulesBytes = 8 << 10
	maxRulesBytes        = 4 << 20
	maxRuleCount         = 1000
	maxSingleRuleBytes   = 8 << 10
)

// ParseRulesJSON parses TUNNEL_CACHE_RULES / TUNNEL_CACHE_RULES_FILE data.
// inline selects the stricter inline size limits.
func ParseRulesJSON(data []byte, inline bool) ([]Rule, []string, error) {
	var warnings []string
	if inline {
		if len(data) > maxInlineRulesBytes {
			return nil, nil, fmt.Errorf("CFG-008: inline rules are %d bytes, limit is %d; use TUNNEL_CACHE_RULES_FILE", len(data), maxInlineRulesBytes)
		}
		if len(data) > warnInlineRulesBytes {
			warnings = append(warnings, fmt.Sprintf("CFG-008: inline rules are %d bytes; consider a rules file", len(data)))
		}
	} else if len(data) > maxRulesBytes {
		return nil, nil, fmt.Errorf("CFG-008: rules file is %d bytes, limit is %d", len(data), maxRulesBytes)
	}

	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, nil, fmt.Errorf("CFG-003: invalid rules JSON: %w", err)
	}
	if len(raw) > maxRuleCount {
		return nil, nil, fmt.Errorf("CFG-008: %d rules exceed limit %d", len(raw), maxRuleCount)
	}
	rules := make([]Rule, 0, len(raw))
	for i, item := range raw {
		if len(item) > maxSingleRuleBytes {
			return nil, nil, fmt.Errorf("CFG-008: rule #%d is %d bytes, limit is %d", i, len(item), maxSingleRuleBytes)
		}
		var jr jsonRule
		dec := json.NewDecoder(bytes.NewReader(item))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&jr); err != nil {
			return nil, nil, fmt.Errorf("CFG-003: rule #%d: %w", i, err)
		}
		rule, err := jr.toRule()
		if err != nil {
			return nil, nil, fmt.Errorf("CFG-003: rule #%d: %w", i, err)
		}
		rules = append(rules, rule)
	}
	return rules, warnings, nil
}

// ParseRulesFile reads and parses a JSON rules file. It uses the same safe
// open/fstat path as the standalone YAML config: non-regular files (FIFO,
// directory, device) and symlinks are rejected without being followed, and
// error text never includes the local path.
func ParseRulesFile(path string) ([]Rule, []string, error) {
	f, info, reason := openRegularInput(path)
	if reason != "" {
		return nil, nil, fmt.Errorf("CFG-007: read rules file: %s", reason)
	}
	defer func() { _ = f.Close() }()
	if info.Size() > maxRulesBytes {
		return nil, nil, fmt.Errorf("CFG-008: rules file is %d bytes, limit is %d", info.Size(), maxRulesBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRulesBytes+1))
	if err != nil {
		return nil, nil, fmt.Errorf("CFG-007: read rules file: read failed")
	}
	if len(data) > maxRulesBytes {
		return nil, nil, fmt.Errorf("CFG-008: rules file is %d bytes, limit is %d", len(data), maxRulesBytes)
	}
	return ParseRulesJSON(data, false)
}

type jsonRule struct {
	Name         string   `json:"name"`
	Host         string   `json:"host"`
	Hosts        []string `json:"hosts"`
	PathPrefix   string   `json:"path_prefix"`
	PathPrefixes []string `json:"path_prefixes"`
	Path         string   `json:"path"`
	Paths        []string `json:"paths"`
	Extensions   []string `json:"extensions"`
	Methods      []string `json:"methods"`
	// D44: request-phase header conditions must be expressible in every
	// formal config source; matching semantics stay identical to YAML.
	RequestHeaders map[string]string `json:"request_headers"`

	Enabled             *bool      `json:"enabled"`
	LocalTTL            string     `json:"local_ttl"`
	Grace               string     `json:"grace"`
	Keep                string     `json:"keep"`
	IgnoreOriginNoCache *bool      `json:"ignore_origin_no_cache"`
	AnonymousOnly       *bool      `json:"anonymous_only"`
	AssumePublicMedia   *bool      `json:"assume_public_media"`
	AllowCookiePublic   *bool      `json:"allow_cookie_public"`
	CloudflareTTL       string     `json:"cloudflare_ttl"`
	Probe               *jsonProbe `json:"probe"`
}

type jsonProbe struct {
	Enabled  *bool  `json:"enabled"`
	Interval string `json:"interval"`
}

func (jr jsonRule) toRule() (Rule, error) {
	r := Rule{
		Name:                 strings.TrimSpace(jr.Name),
		Hosts:                normalizeHosts(appendString(jr.Hosts, jr.Host)),
		PathPrefixes:         normalizePaths(appendString(jr.PathPrefixes, jr.PathPrefix)),
		Paths:                normalizePaths(appendString(jr.Paths, jr.Path)),
		Extensions:           normalizeExtensions(jr.Extensions),
		Methods:              normalizeMethods(jr.Methods),
		RequestHeaders:       jr.RequestHeaders,
		Enabled:              boolValue(jr.Enabled, true),
		IgnoreOriginNoCache:  boolValue(jr.IgnoreOriginNoCache, false),
		AnonymousOnly:        boolValue(jr.AnonymousOnly, true),
		AssumePublicMedia:    boolValue(jr.AssumePublicMedia, false),
		AllowCookiePublic:    boolValue(jr.AllowCookiePublic, false),
		CloudflareTTL:        strings.TrimSpace(jr.CloudflareTTL),
		AnonymousOnlySet:     jr.AnonymousOnly != nil,
		AssumePublicMediaSet: jr.AssumePublicMedia != nil,
		AllowCookiePublicSet: jr.AllowCookiePublic != nil,
	}
	if len(r.Hosts) == 0 {
		r.Hosts = []string{"*"}
	}
	var err error
	if r.TTL, err = parseOptionalDuration(jr.LocalTTL); err != nil {
		return Rule{}, fmt.Errorf("local_ttl: %w", err)
	}
	if r.Grace, err = parseOptionalDuration(jr.Grace); err != nil {
		return Rule{}, fmt.Errorf("grace: %w", err)
	}
	if r.Keep, err = parseOptionalDuration(jr.Keep); err != nil {
		return Rule{}, fmt.Errorf("keep: %w", err)
	}
	if jr.Probe != nil {
		p := &ProbeConfig{Enabled: boolValue(jr.Probe.Enabled, false), EnabledSet: jr.Probe.Enabled != nil}
		if jr.Probe.Interval != "" {
			d, err := ParseDuration(jr.Probe.Interval)
			if err != nil {
				return Rule{}, fmt.Errorf("probe.interval: %w", err)
			}
			p.Interval = d
		}
		r.Probe = p
	}
	return r, nil
}

func appendString(list []string, one string) []string {
	out := append([]string(nil), list...)
	if strings.TrimSpace(one) != "" {
		out = append(out, one)
	}
	return out
}

func normalizeHosts(in []string) []string {
	out := make([]string, 0, len(in))
	for _, h := range in {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" {
			out = append(out, h)
		}
	}
	return out
}

func normalizePaths(in []string) []string {
	out := make([]string, 0, len(in))
	for _, p := range in {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		out = append(out, p)
	}
	return out
}

func normalizeExtensions(in []string) []string {
	out := make([]string, 0, len(in))
	for _, e := range in {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" {
			continue
		}
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		out = append(out, e)
	}
	return out
}

func normalizeMethods(in []string) []string {
	if len(in) == 0 {
		return []string{"GET", "HEAD"}
	}
	out := make([]string, 0, len(in))
	for _, m := range in {
		m = strings.ToUpper(strings.TrimSpace(m))
		if m != "" {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return []string{"GET", "HEAD"}
	}
	return out
}

func boolValue(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func parseOptionalDuration(s string) (*time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	d, err := ParseDuration(s)
	if err != nil {
		return nil, err
	}
	return &d, nil
}
