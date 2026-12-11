package cache

import (
	"fmt"
	"net/http"
	"net/textproto"
	"sort"
	"strings"
)

// compiledMatcher is the immutable runtime form of the configured rules. Rule
// selection uses request-phase attributes only (D44) and the first matching
// rule wins (D33). A disabled rule still matches and therefore stops the scan:
// it is an explicit BYPASS, not a reason to try a later rule.
type compiledMatcher struct {
	rules []compiledRule
}

type compiledRule struct {
	rule         Rule
	hosts        []compiledHost
	pathPrefixes []string
	paths        []string
	extensions   []string
	methods      []string
	headers      []headerCondition
}

type compiledHost struct {
	any     bool
	host    string
	port    string
	hasPort bool
}

type headerCondition struct {
	canonical string
	value     string // OWS-trimmed; compared case-insensitively
}

func compileMatcher(rules []Rule) (*compiledMatcher, error) {
	m := &compiledMatcher{rules: make([]compiledRule, 0, len(rules))}
	for _, r := range rules {
		cr, err := compileRule(r)
		if err != nil {
			return nil, err
		}
		m.rules = append(m.rules, cr)
	}
	return m, nil
}

func compileRule(r Rule) (compiledRule, error) {
	cr := compiledRule{rule: r}

	for _, raw := range r.Hosts {
		h, err := compileHost(raw)
		if err != nil {
			return cr, fmt.Errorf("rule %q: invalid host %q: %w", r.Name, raw, err)
		}
		cr.hosts = append(cr.hosts, h)
	}
	if len(cr.hosts) == 0 {
		// Parsers materialize an omitted hosts list as "*"; keep programmatic
		// rules consistent with that default.
		cr.hosts = []compiledHost{{any: true}}
	}

	cr.pathPrefixes = append([]string(nil), r.PathPrefixes...)
	cr.paths = append([]string(nil), r.Paths...)
	for _, ext := range r.Extensions {
		ext = strings.ToLower(strings.TrimSpace(ext))
		if ext != "" {
			cr.extensions = append(cr.extensions, ext)
		}
	}

	methods := r.Methods
	if len(methods) == 0 {
		methods = []string{http.MethodGet, http.MethodHead}
	}
	for _, m := range methods {
		m = strings.ToUpper(strings.TrimSpace(m))
		if m != "" {
			cr.methods = append(cr.methods, m)
		}
	}

	seenHeaders := make(map[string]bool, len(r.RequestHeaders))
	for name, value := range r.RequestHeaders {
		if !validHeaderFieldName(name) {
			return cr, fmt.Errorf("rule %q: invalid request header name %q", r.Name, name)
		}
		canonical := textproto.CanonicalMIMEHeaderKey(name)
		lower := strings.ToLower(canonical)
		if seenHeaders[lower] {
			return cr, fmt.Errorf("rule %q: duplicate request header condition %q", r.Name, name)
		}
		seenHeaders[lower] = true
		cr.headers = append(cr.headers, headerCondition{
			canonical: canonical,
			value:     trimOWS(value),
		})
	}
	sort.Slice(cr.headers, func(i, j int) bool { return cr.headers[i].canonical < cr.headers[j].canonical })

	return cr, nil
}

func compileHost(raw string) (compiledHost, error) {
	if raw == "*" {
		return compiledHost{any: true}, nil
	}
	host, port, hasPort, err := splitAuthority(raw)
	if err != nil {
		return compiledHost{}, err
	}
	return compiledHost{host: host, port: port, hasPort: hasPort}, nil
}

func (m *compiledMatcher) match(req *http.Request, target requestTarget) *Rule {
	if m == nil {
		return nil
	}
	for i := range m.rules {
		if m.rules[i].matches(req, target) {
			return &m.rules[i].rule
		}
	}
	return nil
}

func (cr *compiledRule) matches(req *http.Request, target requestTarget) bool {
	if !cr.hostMatches(target) {
		return false
	}
	if !cr.pathMatches(target.escapedPath) {
		return false
	}
	if !cr.extensionMatches(target.escapedPath) {
		return false
	}
	if !cr.methodMatches(req.Method) {
		return false
	}
	return cr.headersMatch(req.Header)
}

func (cr *compiledRule) hostMatches(target requestTarget) bool {
	for _, h := range cr.hosts {
		if h.matches(target) {
			return true
		}
	}
	return false
}

// matches compares the rule host against the request target. A portless rule
// matches any request port. A rule with an explicit port matches only that
// port; target.effectivePort is the explicit port or keyDefaultPort (443),
// never the request protocol's default (D50), so `host:80` matches only an
// explicit `:80`.
func (h compiledHost) matches(target requestTarget) bool {
	if h.any {
		return true
	}
	if h.host != target.host {
		return false
	}
	if !h.hasPort {
		return true
	}
	return h.port == target.effectivePort
}

func (cr *compiledRule) pathMatches(path string) bool {
	// Config validation requires at least one path condition; a rule with none
	// must never become an accidental match-all.
	if len(cr.pathPrefixes) == 0 && len(cr.paths) == 0 {
		return false
	}
	for _, p := range cr.paths {
		if path == p {
			return true
		}
	}
	for _, p := range cr.pathPrefixes {
		if pathPrefixMatches(p, path) {
			return true
		}
	}
	return false
}

// pathPrefixMatches implements boundary matching: /media matches /media and
// /media/... but not /mediator. A configured prefix ending in "/" matches only
// that directory prefix (so /assets/ does not match /assets).
func pathPrefixMatches(prefix, path string) bool {
	if prefix == "/" {
		return strings.HasPrefix(path, "/")
	}
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	if len(path) == len(prefix) {
		return true
	}
	if strings.HasSuffix(prefix, "/") {
		return true
	}
	return path[len(prefix)] == '/'
}

func (cr *compiledRule) extensionMatches(path string) bool {
	if len(cr.extensions) == 0 {
		return true
	}
	lower := strings.ToLower(path)
	for _, ext := range cr.extensions {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func (cr *compiledRule) methodMatches(method string) bool {
	for _, m := range cr.methods {
		if method == m {
			return true
		}
	}
	return false
}

// headersMatch requires every configured condition to be present and for every
// observed field value to equal the expected value (case-insensitive, OWS
// trimmed). Missing and ambiguous multi-value headers do not match.
func (cr *compiledRule) headersMatch(h http.Header) bool {
	for _, cond := range cr.headers {
		values, present := h[cond.canonical]
		if !present || len(values) == 0 {
			return false
		}
		for _, v := range values {
			if !strings.EqualFold(trimOWS(v), cond.value) {
				return false
			}
		}
	}
	return true
}

func validHeaderFieldName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isTChar(name[i]) {
			return false
		}
	}
	return true
}
