package cache

import (
	"fmt"
	"strconv"
	"strings"
)

// cacheControl captures only the directives needed for the E-003 candidate
// decision and the request-side admission (F-022). It deliberately does not
// interpret freshness or other directives.
type cacheControl struct {
	NoStore bool
	NoCache bool
	Private bool
}

// parseCacheControl parses Cache-Control field values and reports the presence
// of no-store and private. Directive names are matched case-insensitively.
// Unknown directives are validated syntactically but otherwise ignored.
//
// Any input that cannot be parsed reliably returns an error so the caller can
// classify the response as undecidable. This parser does not implement cache
// admission policy and does not interpret max-age, s-maxage, public and other
// directives.
func parseCacheControl(values []string) (cacheControl, error) {
	var out cacheControl
	for _, raw := range values {
		directives, err := splitCacheControlDirectives(raw)
		if err != nil {
			return cacheControl{}, err
		}
		for _, d := range directives {
			switch strings.ToLower(d.name) {
			case "no-store":
				if d.hasValue {
					return cacheControl{}, fmt.Errorf("cache-control: no-store must not have an argument")
				}
				out.NoStore = true
			case "no-cache":
				// The qualified form is not defined for requests (RFC 9111
				// 5.2.1.4 note); accepting any form as no-cache is the
				// conservative superset on the request side.
				out.NoCache = true
			case "private":
				// private may carry a field-name list; the list is not
				// interpreted here.
				out.Private = true
			}
		}
	}
	return out, nil
}

// cacheControlPolicy is the full admission/freshness-relevant directive set.
// T3a uses only the admission fields; freshness fields are retained for T3b.
type cacheControlPolicy struct {
	NoStore         bool
	NoCache         bool
	Private         bool
	Public          bool
	MustRevalidate  bool
	ProxyRevalidate bool
	Immutable       bool
	MaxAge          *int64 // seconds
	SMaxAge         *int64 // seconds
}

// parseCacheControlPolicy parses all Cache-Control field lines with a strict,
// stateful grammar. Syntactically valid unknown directives are ignored; known
// directives with invalid arguments, duplicate conflicting delta-seconds, or
// malformed syntax return an error so the response is undecidable.
func parseCacheControlPolicy(values []string) (cacheControlPolicy, error) {
	var out cacheControlPolicy
	seenDelta := map[string]string{}

	for _, raw := range values {
		directives, err := splitCacheControlDirectives(raw)
		if err != nil {
			return cacheControlPolicy{}, err
		}
		for _, d := range directives {
			switch strings.ToLower(d.name) {
			case "no-store":
				if d.hasValue {
					return cacheControlPolicy{}, fmt.Errorf("cache-control: no-store must not have an argument")
				}
				out.NoStore = true
			case "no-cache":
				if d.hasValue && !d.quoted {
					return cacheControlPolicy{}, fmt.Errorf("cache-control: no-cache argument must be a quoted field list")
				}
				out.NoCache = true
			case "private":
				if d.hasValue && !d.quoted {
					return cacheControlPolicy{}, fmt.Errorf("cache-control: private argument must be a quoted field list")
				}
				out.Private = true
			case "public":
				if d.hasValue {
					return cacheControlPolicy{}, fmt.Errorf("cache-control: public must not have an argument")
				}
				out.Public = true
			case "must-revalidate":
				if d.hasValue {
					return cacheControlPolicy{}, fmt.Errorf("cache-control: must-revalidate must not have an argument")
				}
				out.MustRevalidate = true
			case "proxy-revalidate":
				if d.hasValue {
					return cacheControlPolicy{}, fmt.Errorf("cache-control: proxy-revalidate must not have an argument")
				}
				out.ProxyRevalidate = true
			case "immutable":
				if d.hasValue {
					return cacheControlPolicy{}, fmt.Errorf("cache-control: immutable must not have an argument")
				}
				out.Immutable = true
			case "max-age", "s-maxage":
				if !d.hasValue || d.quoted {
					return cacheControlPolicy{}, fmt.Errorf("cache-control: %s requires an unquoted delta-seconds value", d.name)
				}
				n, err := parseDeltaSeconds(d.value)
				if err != nil {
					return cacheControlPolicy{}, fmt.Errorf("cache-control: %s: %w", d.name, err)
				}
				canonical := strconv.FormatInt(n, 10)
				name := strings.ToLower(d.name)
				if prev, ok := seenDelta[name]; ok && prev != canonical {
					return cacheControlPolicy{}, fmt.Errorf("cache-control: conflicting %s directives", name)
				}
				seenDelta[name] = canonical
				if name == "max-age" {
					out.MaxAge = &n
				} else {
					out.SMaxAge = &n
				}
			default:
				// Unknown but syntactically valid directives are ignored (RFC 9111).
			}
		}
	}
	return out, nil
}

func parseDeltaSeconds(s string) (int64, error) {
	if s == "" {
		return 0, fmt.Errorf("empty delta-seconds")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("invalid delta-seconds")
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid delta-seconds")
	}
	return n, nil
}

type cacheDirective struct {
	name     string
	hasValue bool
	value    string
	quoted   bool
}

// splitCacheControlDirectives tokenizes a single Cache-Control field line. It
// handles comma-separated directives, quoted-string values (including escaped
// quotes and commas inside quotes), optional whitespace, and empty list
// elements. Malformed input returns an error.
func splitCacheControlDirectives(s string) ([]cacheDirective, error) {
	var out []cacheDirective
	i, n := 0, len(s)
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == ',') {
			i++
		}
		if i >= n {
			break
		}

		start := i
		for i < n && isTChar(s[i]) {
			i++
		}
		if i == start {
			return nil, fmt.Errorf("cache-control: invalid directive name")
		}
		name := s[start:i]

		for i < n && (s[i] == ' ' || s[i] == '\t') {
			i++
		}

		hasValue := false
		value := ""
		quoted := false
		if i < n && s[i] == '=' {
			hasValue = true
			i++
			for i < n && (s[i] == ' ' || s[i] == '\t') {
				i++
			}
			if i >= n {
				return nil, fmt.Errorf("cache-control: missing directive value")
			}
			if s[i] == '"' {
				next, err := skipQuotedString(s, i)
				if err != nil {
					return nil, err
				}
				quoted = true
				value = s[i:next]
				i = next
			} else {
				vstart := i
				for i < n && isTChar(s[i]) {
					i++
				}
				if i == vstart {
					return nil, fmt.Errorf("cache-control: invalid directive value")
				}
				value = s[vstart:i]
			}
		}

		for i < n && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i < n && s[i] != ',' {
			return nil, fmt.Errorf("cache-control: unexpected character %q", s[i])
		}
		out = append(out, cacheDirective{name: name, hasValue: hasValue, value: value, quoted: quoted})
	}
	return out, nil
}

// skipQuotedString validates a quoted-string starting at s[i] == '"' and
// returns the index just past its closing quote.
func skipQuotedString(s string, i int) (int, error) {
	i++ // opening quote
	for i < len(s) {
		switch s[i] {
		case '\\':
			i++
			if i >= len(s) {
				return 0, fmt.Errorf("cache-control: unterminated quoted-string escape")
			}
			i++
		case '"':
			return i + 1, nil
		default:
			i++
		}
	}
	return 0, fmt.Errorf("cache-control: unterminated quoted-string")
}
