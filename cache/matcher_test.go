package cache

import (
	"net/http"
	"reflect"
	"testing"
)

func mustRuleMatcher(t *testing.T, rules ...Rule) *compiledMatcher {
	t.Helper()
	m, err := compileMatcher(rules)
	if err != nil {
		t.Fatalf("compile matcher: %v", err)
	}
	return m
}

func matchRequest(t *testing.T, m *compiledMatcher, req *http.Request) *Rule {
	t.Helper()
	target, err := parseRequestTarget(req)
	if err != nil {
		t.Fatalf("parse target: %v", err)
	}
	return m.match(req, target)
}

func TestRuleFirstMatchWins(t *testing.T) {
	m := mustRuleMatcher(t,
		Rule{Name: "first", Hosts: []string{"*"}, PathPrefixes: []string{"/a"}, Enabled: true},
		Rule{Name: "second", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true},
	)

	if got := matchRequest(t, m, absoluteRequest(t, "https://example.com/a/x")); got == nil || got.Name != "first" {
		t.Fatalf("got %+v, want first", got)
	}
	if got := matchRequest(t, m, absoluteRequest(t, "https://example.com/b")); got == nil || got.Name != "second" {
		t.Fatalf("got %+v, want second", got)
	}
}

// A disabled first rule must still stop the scan; otherwise a later rule could
// silently re-enable a path the operator explicitly bypassed.
func TestDisabledRuleStillMatches(t *testing.T) {
	m := mustRuleMatcher(t,
		Rule{Name: "disabled", Hosts: []string{"*"}, PathPrefixes: []string{"/a"}, Enabled: false},
		Rule{Name: "later", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true},
	)
	got := matchRequest(t, m, absoluteRequest(t, "https://example.com/a"))
	if got == nil || got.Name != "disabled" {
		t.Fatalf("got %+v, want disabled first rule", got)
	}
}

func TestRuleHostMatching(t *testing.T) {
	tests := []struct {
		name      string
		ruleHost  string
		rawURL    string
		wantMatch bool
	}{
		{name: "any", ruleHost: "*", rawURL: "https://anything.example/a", wantMatch: true},
		{name: "case insensitive", ruleHost: "Example.COM", rawURL: "https://example.com/a", wantMatch: true},
		{name: "trailing dot rule host", ruleHost: "example.com.", rawURL: "https://example.com/a", wantMatch: true},
		{name: "trailing dot request host", ruleHost: "example.com", rawURL: "https://example.com./a", wantMatch: true},
		{name: "different host", ruleHost: "example.com", rawURL: "https://other.example/a", wantMatch: false},
		{name: "rule has no port matches any request port", ruleHost: "example.com", rawURL: "https://example.com:8443/a", wantMatch: true},
		{name: "explicit default port", ruleHost: "example.com:443", rawURL: "https://example.com/a", wantMatch: true},
		{name: "explicit default port matches portless http", ruleHost: "example.com:443", rawURL: "http://example.com/a", wantMatch: true},
		{name: "explicit :80 does not match portless request", ruleHost: "example.com:80", rawURL: "http://example.com/a", wantMatch: false},
		{name: "explicit :80 matches explicit :80", ruleHost: "example.com:80", rawURL: "http://example.com:80/a", wantMatch: true},
		{name: "explicit :80 does not match portless https request", ruleHost: "example.com:80", rawURL: "https://example.com/a", wantMatch: false},
		{name: "explicit non-default port", ruleHost: "example.com:8443", rawURL: "https://example.com:8443/a", wantMatch: true},
		{name: "missing non-default port", ruleHost: "example.com:8443", rawURL: "https://example.com/a", wantMatch: false},
		{name: "ipv6 default port", ruleHost: "[2001:db8::1]:443", rawURL: "https://[2001:DB8::1]/a", wantMatch: true},
		{name: "ipv6 canonical form", ruleHost: "[2001:0db8:0:0::1]:443", rawURL: "https://[2001:db8::1]/a", wantMatch: true},
		{name: "ipv4", ruleHost: "127.0.0.1:8080", rawURL: "http://127.0.0.1:8080/a", wantMatch: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := mustRuleMatcher(t, Rule{
				Name: "r", Hosts: []string{tc.ruleHost}, PathPrefixes: []string{"/"}, Enabled: true,
			})
			got := matchRequest(t, m, absoluteRequest(t, tc.rawURL))
			if (got != nil) != tc.wantMatch {
				t.Fatalf("match=%v want %v", got != nil, tc.wantMatch)
			}
		})
	}
}

func TestPathPrefixBoundary(t *testing.T) {
	tests := []struct {
		prefix, path string
		want         bool
	}{
		{"/media", "/media", true},
		{"/media", "/media/", true},
		{"/media", "/media/x", true},
		{"/media", "/mediator", false},
		{"/media", "/mediaX", false},
		{"/assets/", "/assets/", true},
		{"/assets/", "/assets/x", true},
		{"/assets/", "/assets", false},
		{"/", "/", true},
		{"/", "/anything", true},
	}
	for _, tc := range tests {
		if got := pathPrefixMatches(tc.prefix, tc.path); got != tc.want {
			t.Fatalf("pathPrefixMatches(%q,%q)=%v want %v", tc.prefix, tc.path, got, tc.want)
		}
	}
}

func TestRuleExactPath(t *testing.T) {
	m := mustRuleMatcher(t, Rule{
		Name: "r", Hosts: []string{"*"}, Paths: []string{"/exact"}, Enabled: true,
	})
	if matchRequest(t, m, absoluteRequest(t, "https://example.com/exact")) == nil {
		t.Fatal("exact path should match")
	}
	if matchRequest(t, m, absoluteRequest(t, "https://example.com/exact/")) != nil {
		t.Fatal("exact path must not match a subpath")
	}
}

func TestRuleExtensionsAreAdditionalFilter(t *testing.T) {
	m := mustRuleMatcher(t, Rule{
		Name: "r", Hosts: []string{"*"}, PathPrefixes: []string{"/assets"}, Extensions: []string{".css"}, Enabled: true,
	})
	if matchRequest(t, m, absoluteRequest(t, "https://example.com/assets/a.CSS")) == nil {
		t.Fatal("extension match should be case-insensitive")
	}
	if matchRequest(t, m, absoluteRequest(t, "https://example.com/assets/a.js")) != nil {
		t.Fatal("non-matching extension must not match")
	}

	// A rule with extensions but no path condition must never become a
	// match-all; config validation also rejects this shape.
	noPath := mustRuleMatcher(t, Rule{
		Name: "r", Hosts: []string{"*"}, Extensions: []string{".css"}, Enabled: true,
	})
	if matchRequest(t, noPath, absoluteRequest(t, "https://example.com/a.css")) != nil {
		t.Fatal("extensions alone must not match")
	}
}

func TestRuleMethods(t *testing.T) {
	m := mustRuleMatcher(t, Rule{
		Name: "get-only", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Methods: []string{"GET"}, Enabled: true,
	})
	if matchRequest(t, m, absoluteRequest(t, "https://example.com/a")) == nil {
		t.Fatal("GET should match")
	}
	head := absoluteRequest(t, "https://example.com/a")
	head.Method = http.MethodHead
	if matchRequest(t, m, head) != nil {
		t.Fatal("HEAD must not match a GET-only rule")
	}
}

func TestRuleRequestHeaders(t *testing.T) {
	rule := Rule{
		Name:           "r",
		Hosts:          []string{"*"},
		PathPrefixes:   []string{"/"},
		RequestHeaders: map[string]string{"X-Mode": "Edge", "Accept-Language": "en"},
		Enabled:        true,
	}
	m := mustRuleMatcher(t, rule)

	headerReq := func(h http.Header) *http.Request {
		req := serverRequest("example.com", "", "/a", "", h)
		return req
	}

	if matchRequest(t, m, headerReq(http.Header{
		"X-Mode":          []string{"edge"},
		"Accept-Language": []string{"EN"},
	})) == nil {
		t.Fatal("case-insensitive exact header values should match")
	}
	if matchRequest(t, m, headerReq(http.Header{
		"X-Mode":          []string{"edge"},
		"Accept-Language": []string{"en-US"},
	})) != nil {
		t.Fatal("non-exact header value must not match")
	}
	if matchRequest(t, m, headerReq(http.Header{
		"X-Mode": []string{"edge"},
	})) != nil {
		t.Fatal("missing multi-condition header must not match")
	}
	if matchRequest(t, m, headerReq(http.Header{
		"X-Mode":          []string{"  edge  "},
		"Accept-Language": []string{"en"},
	})) == nil {
		t.Fatal("OWS around header values should be ignored")
	}
}

func TestRuleRequestHeaderMultiValue(t *testing.T) {
	rule := Rule{
		Name:           "r",
		Hosts:          []string{"*"},
		PathPrefixes:   []string{"/"},
		RequestHeaders: map[string]string{"X-Mode": "edge"},
		Enabled:        true,
	}
	m := mustRuleMatcher(t, rule)

	if matchRequest(t, m, serverRequest("example.com", "", "/a", "", http.Header{
		"X-Mode": []string{"edge", "EDGE"},
	})) == nil {
		t.Fatal("duplicate identical values should match")
	}
	if matchRequest(t, m, serverRequest("example.com", "", "/a", "", http.Header{
		"X-Mode": []string{"edge", "other"},
	})) != nil {
		t.Fatal("conflicting multi-value header must not match")
	}
	if matchRequest(t, m, serverRequest("example.com", "", "/a", "", http.Header{
		"X-Mode": []string{"edge, other"},
	})) != nil {
		t.Fatal("comma-combined header line must not match an exact value")
	}
}

func TestRuleRequestHeaderEmptyValue(t *testing.T) {
	rule := Rule{
		Name:           "r",
		Hosts:          []string{"*"},
		PathPrefixes:   []string{"/"},
		RequestHeaders: map[string]string{"X-Empty": ""},
		Enabled:        true,
	}
	m := mustRuleMatcher(t, rule)

	if matchRequest(t, m, serverRequest("example.com", "", "/a", "", http.Header{
		"X-Empty": []string{""},
	})) == nil {
		t.Fatal("present empty header should match an empty expected value")
	}
	if matchRequest(t, m, serverRequest("example.com", "", "/a", "", nil)) != nil {
		t.Fatal("missing header must not match an empty expected value")
	}
}

func TestCompileMatcherRejectsInvalidHeaderCondition(t *testing.T) {
	_, err := compileMatcher([]Rule{{
		Name:           "r",
		PathPrefixes:   []string{"/"},
		RequestHeaders: map[string]string{"Bad Header": "x"},
		Enabled:        true,
	}})
	if err == nil {
		t.Fatal("invalid request header name should fail compilation")
	}
}

func TestRequestHeadersJSONYAMLParity(t *testing.T) {
	jsonRules, _, err := ParseRulesJSON([]byte(`[
		{"name":"a","path_prefix":"/a","request_headers":{"X-Mode":"Edge","Accept-Language":"en"}}
	]`), true)
	if err != nil {
		t.Fatalf("parse JSON rules: %v", err)
	}
	yamlConfig, err := ParseYAMLConfig([]byte(`cache:
  enabled: true
  rules:
    - name: a
      match:
        path_prefixes: ["/a"]
        request_headers:
          X-Mode: Edge
          Accept-Language: en
`))
	if err != nil {
		t.Fatalf("parse YAML config: %v", err)
	}
	if len(yamlConfig.Rules) != 1 {
		t.Fatalf("got %d YAML rules", len(yamlConfig.Rules))
	}
	if !reflect.DeepEqual(jsonRules[0].RequestHeaders, yamlConfig.Rules[0].RequestHeaders) {
		t.Fatalf("request_headers differ: JSON=%v YAML=%v",
			jsonRules[0].RequestHeaders, yamlConfig.Rules[0].RequestHeaders)
	}
}
