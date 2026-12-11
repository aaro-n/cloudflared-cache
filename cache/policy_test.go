package cache

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func newTestEngine(t *testing.T, cfg Config) *Engine {
	t.Helper()
	eng, err := New(cfg, zerolog.Nop())
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	return eng
}

func enabledTestConfig(rules ...Rule) Config {
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Rules = rules
	return cfg
}

func TestEvaluateRequestEligible(t *testing.T) {
	eng := newTestEngine(t, enabledTestConfig(Rule{
		Name: "assets", Hosts: []string{"example.com"}, PathPrefixes: []string{"/assets/"}, Enabled: true,
	}))
	req := absoluteRequest(t, "https://example.com/assets/a.css?x=1")
	decision := eng.evaluateRequest(req)

	if !decision.eligible {
		t.Fatalf("eligible=false reason=%s", decision.reason)
	}
	if decision.reason != reasonEligible {
		t.Fatalf("reason=%s want eligible", decision.reason)
	}
	if decision.rule == nil || decision.rule.Name != "assets" {
		t.Fatalf("rule=%+v", decision.rule)
	}
	if !decision.keyOK || decision.key.hash == ([32]byte{}) {
		t.Fatal("eligible decision must carry a base key")
	}
	if decision.target.rawQuery != "x=1" {
		t.Fatalf("raw query snapshot = %q", decision.target.rawQuery)
	}
}

// TestEvaluateRequestForwardedProtoIgnored covers D50 N1 at the policy layer:
// no X-Forwarded-Proto value bypasses admission anymore.
func TestEvaluateRequestForwardedProtoIgnored(t *testing.T) {
	eng := newTestEngine(t, enabledTestConfig(Rule{
		Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true,
	}))
	cases := map[string][]string{
		"http":      {"http"},
		"https":     {"https"},
		"invalid":   {"ftp"},
		"empty":     {""},
		"duplicate": {"http", "https"},
		"list":      {"http, https"},
		"ows":       {" https "},
	}
	for name, values := range cases {
		t.Run(name, func(t *testing.T) {
			req := absoluteRequest(t, "https://example.com/a.css")
			req.Header["X-Forwarded-Proto"] = append([]string(nil), values...)
			decision := eng.evaluateRequest(req)
			if !decision.eligible || decision.reason != reasonEligible {
				t.Fatalf("eligible=%v reason=%s", decision.eligible, decision.reason)
			}
		})
	}
}

// TestEvaluateRequestEmptySchemeEligible covers D50 N5: a QUIC relative-target
// request (empty URL.Scheme, relative path, req.Host set) is eligible.
func TestEvaluateRequestEmptySchemeEligible(t *testing.T) {
	eng := newTestEngine(t, enabledTestConfig(Rule{
		Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true,
	}))
	req := serverRequest("example.com", "", "/a.css", "", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	decision := eng.evaluateRequest(req)
	if !decision.eligible || decision.reason != reasonEligible {
		t.Fatalf("eligible=%v reason=%s", decision.eligible, decision.reason)
	}
}

func TestEvaluateRequestCacheDisabled(t *testing.T) {
	eng := newTestEngine(t, DefaultConfig())
	decision := eng.evaluateRequest(absoluteRequest(t, "https://example.com/assets/a.css"))
	if decision.eligible || decision.reason != reasonCacheDisabled {
		t.Fatalf("eligible=%v reason=%s", decision.eligible, decision.reason)
	}
}

func TestEvaluateRequestAdmissionBypasses(t *testing.T) {
	rules := []Rule{{
		Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true,
	}}

	tests := []struct {
		name   string
		mutate func(*http.Request)
		want   decisionReason
	}{
		{name: "post", mutate: func(r *http.Request) { r.Method = http.MethodPost }, want: reasonMethod},
		{name: "upgrade header", mutate: func(r *http.Request) { r.Header.Set("Upgrade", "websocket") }, want: reasonUpgrade},
		{name: "connection upgrade token", mutate: func(r *http.Request) {
			r.Header.Set("Connection", "keep-alive, UpGrAdE")
		}, want: reasonUpgrade},
		{name: "range", mutate: func(r *http.Request) { r.Header.Set("Range", "bytes=0-1") }, want: reasonRange},
		{name: "if-range", mutate: func(r *http.Request) { r.Header.Set("If-Range", "etag") }, want: reasonRange},
		{name: "authorization", mutate: func(r *http.Request) { r.Header.Set("Authorization", "Bearer x") }, want: reasonAuthorization},
		{name: "empty authorization still bypasses", mutate: func(r *http.Request) { r.Header["Authorization"] = []string{""} }, want: reasonAuthorization},
		{name: "cookie", mutate: func(r *http.Request) { r.Header.Set("Cookie", "a=b") }, want: reasonCookie},
		{name: "signature", mutate: func(r *http.Request) { r.Header.Set("Signature", "sig") }, want: reasonSignature},
		{name: "request no-store", mutate: func(r *http.Request) { r.Header.Set("Cache-Control", "no-store") }, want: reasonRequestNoStore},
		{name: "invalid request cache-control", mutate: func(r *http.Request) { r.Header.Set("Cache-Control", "max-age=") }, want: reasonRequestCacheControlInvalid},
		{
			name: "get content length body",
			mutate: func(r *http.Request) {
				r.Body = io.NopCloser(strings.NewReader("x"))
				r.ContentLength = 1
			},
			want: reasonRequestBody,
		},
		{
			name: "head chunked body",
			mutate: func(r *http.Request) {
				r.Method = http.MethodHead
				r.TransferEncoding = []string{"chunked"}
			},
			want: reasonRequestBody,
		},
		{
			name: "unknown body length",
			mutate: func(r *http.Request) {
				r.ContentLength = -1
			},
			want: reasonRequestBody,
		},
		{name: "URL userinfo", mutate: func(r *http.Request) {
			r.URL.User = url.UserPassword("user", "pass")
		}, want: reasonURLUserInfo},
		{name: "dot segment", mutate: func(r *http.Request) {
			r.URL.Path = "/assets/../secret"
			r.URL.RawPath = ""
		}, want: reasonUnsafePath},
		{name: "encoded dot segment", mutate: func(r *http.Request) {
			r.URL.Path = "/assets/../secret"
			r.URL.RawPath = "/assets/%2e%2e/secret"
		}, want: reasonUnsafePath},
		{name: "encoded slash", mutate: func(r *http.Request) {
			r.URL.Path = "/assets//secret"
			r.URL.RawPath = "/assets/%2Fsecret"
		}, want: reasonUnsafePath},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			eng := newTestEngine(t, enabledTestConfig(rules...))
			req := absoluteRequest(t, "https://example.com/a.css")
			tc.mutate(req)
			decision := eng.evaluateRequest(req)
			if decision.eligible || decision.reason != tc.want {
				t.Fatalf("eligible=%v reason=%s want %s", decision.eligible, decision.reason, tc.want)
			}
		})
	}
}

func TestEvaluateRequestAcceptEncodingAdmission(t *testing.T) {
	rules := []Rule{{Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true}}
	tests := []struct {
		name          string
		ae            []string
		wantEligible  bool
		wantReason    decisionReason
		wantCanonical string
	}{
		{name: "missing", ae: nil, wantReason: reasonAcceptEncodingMissing},
		{name: "explicit empty", ae: []string{""}, wantReason: reasonAcceptEncodingEmpty},
		{name: "whitespace empty", ae: []string{"  "}, wantReason: reasonAcceptEncodingEmpty},
		{name: "multi field", ae: []string{"gzip", "br"}, wantReason: reasonAcceptEncodingInvalid},
		{name: "malformed", ae: []string{"gzip;q="}, wantReason: reasonAcceptEncodingInvalid},
		{name: "duplicate token", ae: []string{"gzip, gzip"}, wantReason: reasonAcceptEncodingInvalid},
		{
			name:       "oversized",
			ae:         []string{strings.Repeat("a", maxVariantSize+1)},
			wantReason: reasonAcceptEncodingTooLarge,
		},
		{
			name: "normalized full instruction",
			ae:   []string{"gzip;q=1, br;q=0.5"}, wantEligible: true,
			wantCanonical: "br;q=0.5,gzip",
		},
		{
			name: "q zero is preserved",
			ae:   []string{"gzip;q=0, identity"}, wantEligible: true,
			wantCanonical: "gzip;q=0,identity",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			eng := newTestEngine(t, enabledTestConfig(rules...))
			req := absoluteRequest(t, "https://example.com/a.css")
			if tc.ae == nil {
				req.Header.Del("Accept-Encoding")
			} else {
				req.Header["Accept-Encoding"] = tc.ae
			}
			decision := eng.evaluateRequest(req)
			if decision.eligible != tc.wantEligible {
				t.Fatalf("eligible=%v reason=%s", decision.eligible, decision.reason)
			}
			if !tc.wantEligible {
				if decision.reason != tc.wantReason {
					t.Fatalf("reason=%s want %s", decision.reason, tc.wantReason)
				}
				return
			}
			if decision.aeCanonical != tc.wantCanonical {
				t.Fatalf("ae canonical=%q want %q", decision.aeCanonical, tc.wantCanonical)
			}
		})
	}
}

func TestEvaluateRequestEncodedSpaceAllowed(t *testing.T) {
	eng := newTestEngine(t, enabledTestConfig(Rule{
		Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/assets"}, Enabled: true,
	}))
	req := absoluteRequest(t, "https://example.com/assets/a%20b.css")
	decision := eng.evaluateRequest(req)
	if !decision.eligible {
		t.Fatalf("ordinary percent-encoding should remain eligible, reason=%s", decision.reason)
	}
}

func TestBypassDecisionHasNoUsableCacheKey(t *testing.T) {
	eng := newTestEngine(t, enabledTestConfig(Rule{
		Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true,
	}))

	req := absoluteRequest(t, "https://example.com/a")
	req.Header.Set("Authorization", "Bearer secret")
	decision := eng.evaluateRequest(req)
	if decision.eligible {
		t.Fatal("authorization request must not be eligible")
	}
	if _, ok := decision.cacheKey(); ok {
		t.Fatal("bypass decision must not expose a usable cache key")
	}

	okReq := absoluteRequest(t, "https://example.com/a")
	okDecision := eng.evaluateRequest(okReq)
	if _, ok := okDecision.cacheKey(); !ok {
		t.Fatalf("eligible decision should expose a key, reason=%s", okDecision.reason)
	}
}

func TestEvaluateRequestConnectionKeepAliveIsAllowed(t *testing.T) {
	eng := newTestEngine(t, enabledTestConfig(Rule{
		Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true,
	}))
	req := absoluteRequest(t, "https://example.com/a.css")
	req.Header.Set("Connection", "keep-alive")
	decision := eng.evaluateRequest(req)
	if !decision.eligible {
		t.Fatalf("connection keep-alive must not bypass, reason=%s", decision.reason)
	}
}

func TestEvaluateRequestRuleSelection(t *testing.T) {
	tests := []struct {
		name   string
		rules  []Rule
		url    string
		want   bool
		reason decisionReason
	}{
		{
			name:  "unmatched",
			rules: []Rule{{Name: "assets", Hosts: []string{"*"}, PathPrefixes: []string{"/assets/"}, Enabled: true}},
			url:   "https://example.com/other",
			want:  false, reason: reasonRuleUnmatched,
		},
		{
			name: "extension does not match",
			rules: []Rule{{
				Name: "css", Hosts: []string{"*"}, PathPrefixes: []string{"/assets"}, Extensions: []string{".css"}, Enabled: true,
			}},
			url:  "https://example.com/assets/a.js",
			want: false, reason: reasonRuleUnmatched,
		},
		{
			name: "disabled first rule stops scan",
			rules: []Rule{
				{Name: "disabled", Hosts: []string{"*"}, PathPrefixes: []string{"/a"}, Enabled: false},
				{Name: "later", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true},
			},
			url:  "https://example.com/a",
			want: false, reason: reasonRuleDisabled,
		},
		{
			name:  "host mismatch",
			rules: []Rule{{Name: "other", Hosts: []string{"other.example"}, PathPrefixes: []string{"/"}, Enabled: true}},
			url:   "https://example.com/a",
			want:  false, reason: reasonRuleUnmatched,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			eng := newTestEngine(t, enabledTestConfig(tc.rules...))
			decision := eng.evaluateRequest(absoluteRequest(t, tc.url))
			if decision.eligible != tc.want || decision.reason != tc.reason {
				t.Fatalf("eligible=%v reason=%s want %v/%s", decision.eligible, decision.reason, tc.want, tc.reason)
			}
		})
	}
}

func TestEvaluateRequestQueryAffectsKey(t *testing.T) {
	eng := newTestEngine(t, enabledTestConfig(Rule{
		Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true,
	}))
	a := eng.evaluateRequest(absoluteRequest(t, "https://example.com/a?x=1"))
	b := eng.evaluateRequest(absoluteRequest(t, "https://example.com/a?x=2"))
	if !a.eligible || !b.eligible {
		t.Fatalf("both requests should be eligible: %s %s", a.reason, b.reason)
	}
	if a.key.hash == b.key.hash {
		t.Fatal("different raw queries must produce different base keys")
	}
}

func TestEvaluateRequestDoesNotMutateRequest(t *testing.T) {
	eng := newTestEngine(t, enabledTestConfig(Rule{
		Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true,
	}))
	req := absoluteRequest(t, "https://Example.COM:443/a?x=1")
	method, host, query, path := req.Method, req.Host, req.URL.RawQuery, req.URL.Path
	eng.evaluateRequest(req)
	if req.Method != method || req.Host != host || req.URL.RawQuery != query || req.URL.Path != path {
		t.Fatal("request eligibility must not mutate the request")
	}
}
