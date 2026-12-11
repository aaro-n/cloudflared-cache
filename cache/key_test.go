package cache

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func absoluteRequest(t *testing.T, rawURL string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatalf("new request %q: %v", rawURL, err)
	}
	// A valid non-empty AE keeps policy-level tests on the cacheable path;
	// the base key itself never depends on Accept-Encoding.
	req.Header.Set("Accept-Encoding", "gzip")
	return req
}

func serverRequest(host, scheme, path, rawQuery string, header http.Header) *http.Request {
	if header == nil {
		header = make(http.Header)
	}
	return &http.Request{
		Method: http.MethodGet,
		Host:   host,
		URL: &url.URL{
			Scheme:   scheme,
			Path:     path,
			RawQuery: rawQuery,
		},
		Header: header,
	}
}

func mustKey(t *testing.T, req *http.Request) baseKey {
	t.Helper()
	target, err := parseRequestTarget(req)
	if err != nil {
		t.Fatalf("parse target: %v", err)
	}
	return baseKeyForTarget(target)
}

func TestBaseKeyNormalization(t *testing.T) {
	tests := []struct {
		name  string
		a, b  *http.Request
		equal bool
	}{
		{
			name:  "host case and default https port",
			a:     absoluteRequest(t, "https://Example.COM:443/assets/a.css"),
			b:     absoluteRequest(t, "https://example.com/assets/a.css"),
			equal: true,
		},
		{
			name:  "explicit http port differs from no port",
			a:     absoluteRequest(t, "http://example.com:80/a"),
			b:     absoluteRequest(t, "http://example.com/a"),
			equal: false,
		},
		{
			name:  "non-default port is preserved",
			a:     absoluteRequest(t, "https://example.com:8443/a"),
			b:     absoluteRequest(t, "https://example.com/a"),
			equal: false,
		},
		{
			name:  "trailing root dot is normalized",
			a:     absoluteRequest(t, "https://example.com./a"),
			b:     absoluteRequest(t, "https://example.com/a"),
			equal: true,
		},
		{
			name:  "ipv6 canonical form",
			a:     absoluteRequest(t, "https://[2001:0db8:0:0::1]/a"),
			b:     absoluteRequest(t, "https://[2001:db8::1]/a"),
			equal: true,
		},
		{
			name:  "query order is significant",
			a:     absoluteRequest(t, "https://example.com/a?b=2&a=1"),
			b:     absoluteRequest(t, "https://example.com/a?a=1&b=2"),
			equal: false,
		},
		{
			name:  "fragment is ignored",
			a:     absoluteRequest(t, "https://example.com/a#frag"),
			b:     absoluteRequest(t, "https://example.com/a"),
			equal: true,
		},
		{
			name:  "empty path is slash",
			a:     absoluteRequest(t, "https://example.com"),
			b:     absoluteRequest(t, "https://example.com/"),
			equal: true,
		},
		{
			name:  "escaped path is preserved",
			a:     absoluteRequest(t, "https://example.com/a%2Fb"),
			b:     absoluteRequest(t, "https://example.com/a/b"),
			equal: false,
		},
		{
			name:  "ipv6 case and default port",
			a:     absoluteRequest(t, "https://[2001:DB8::1]:443/a"),
			b:     absoluteRequest(t, "https://[2001:db8::1]/a"),
			equal: true,
		},
		{
			name:  "http2 server form defaults https",
			a:     serverRequest("example.com", "", "/a", "", nil),
			b:     absoluteRequest(t, "https://example.com/a"),
			equal: true,
		},
		{
			name: "forwarded proto does not change the key",
			a: serverRequest("example.com", "http", "/a", "", http.Header{
				"X-Forwarded-Proto": []string{"https"},
			}),
			b:     absoluteRequest(t, "https://example.com/a"),
			equal: true,
		},
		{
			name:  "URL scheme http matches https key",
			a:     serverRequest("example.com", "http", "/a", "", nil),
			b:     absoluteRequest(t, "https://example.com/a"),
			equal: true,
		},
		{
			name: "forwarded host is ignored",
			a: serverRequest("example.com", "", "/a", "", http.Header{
				"X-Forwarded-Host": []string{"evil.example"},
			}),
			b:     serverRequest("example.com", "", "/a", "", nil),
			equal: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ka, kb := mustKey(t, tc.a), mustKey(t, tc.b)
			if got := ka.hash == kb.hash; got != tc.equal {
				t.Fatalf("key equality = %v, want %v\n%x\n%x", got, tc.equal, ka.hash, kb.hash)
			}
		})
	}
}

func TestBaseKeyUsesURLHostFallback(t *testing.T) {
	// Client-form requests may leave req.Host empty; the URL host must be used.
	req := absoluteRequest(t, "https://Example.COM/a")
	req.Host = ""
	key := mustKey(t, req)
	if key.host != "example.com" {
		t.Fatalf("host=%q want example.com", key.host)
	}
}

func TestBaseKeyQueryHash(t *testing.T) {
	key := mustKey(t, absoluteRequest(t, "https://example.com/a?b=2&a=1"))
	want := sha256.Sum256([]byte("b=2&a=1"))
	if key.queryHash != want {
		t.Fatalf("query hash mismatch")
	}
}

func TestRequestHostForLogValidates(t *testing.T) {
	if got := requestHostForLog(absoluteRequest(t, "https://Example.COM:8443/a")); got != "example.com" {
		t.Fatalf("valid host log = %q", got)
	}
	bad := serverRequest("bad host", "", "/a", "", nil)
	if got := requestHostForLog(bad); got != "" {
		t.Fatalf("invalid host must not be echoed, got %q", got)
	}
	huge := serverRequest(strings.Repeat("a", 300), "", "/a", "", nil)
	if got := requestHostForLog(huge); got != "" {
		t.Fatalf("oversized host must not be echoed, got %q", got)
	}
}

func TestParseRequestTargetErrors(t *testing.T) {
	tests := []struct {
		name string
		req  *http.Request
		want error
	}{
		{name: "nil request", req: nil, want: errKeyNilRequest},
		{name: "missing host", req: serverRequest("", "", "/a", "", nil), want: errKeyMissingHost},
		{name: "empty host labels", req: serverRequest("bad..example", "", "/a", "", nil), want: errKeyInvalidHost},
		{name: "space in host", req: serverRequest("bad host", "", "/a", "", nil), want: errKeyInvalidHost},
		{name: "unbracketed ipv6", req: serverRequest("::1", "", "/a", "", nil), want: errKeyInvalidHost},
		{name: "unterminated bracket", req: serverRequest("[::1", "", "/a", "", nil), want: errKeyInvalidHost},
		{name: "zero port", req: serverRequest("example.com:0", "", "/a", "", nil), want: errKeyInvalidPort},
		{name: "large port", req: serverRequest("example.com:70000", "", "/a", "", nil), want: errKeyInvalidPort},
		{name: "non-numeric port", req: serverRequest("example.com:abc", "", "/a", "", nil), want: errKeyInvalidPort},
		{name: "empty port", req: serverRequest("example.com:", "", "/a", "", nil), want: errKeyInvalidPort},
		{
			name: "unsupported URL scheme",
			req:  serverRequest("example.com", "ftp", "/a", "", nil),
			want: errKeyInvalidScheme,
		},
		{name: "URL scheme leading space", req: serverRequest("example.com", " http", "/a", "", nil), want: errKeyInvalidScheme},
		{name: "URL scheme trailing space", req: serverRequest("example.com", "https ", "/a", "", nil), want: errKeyInvalidScheme},
		{name: "URL scheme leading tab", req: serverRequest("example.com", "\thttps", "/a", "", nil), want: errKeyInvalidScheme},
		{name: "URL scheme with colon", req: serverRequest("example.com", "http:", "/a", "", nil), want: errKeyInvalidScheme},
		{name: "URL scheme with inner space", req: serverRequest("example.com", "http x", "/a", "", nil), want: errKeyInvalidScheme},
		{name: "websocket scheme", req: serverRequest("example.com", "ws", "/a", "", nil), want: errKeyInvalidScheme},
		{name: "secure websocket scheme", req: serverRequest("example.com", "wss", "/a", "", nil), want: errKeyInvalidScheme},
		{name: "asterisk path", req: serverRequest("example.com", "", "*", "", nil), want: errKeyInvalidPath},
		{
			name: "URL userinfo",
			req: &http.Request{
				Method: http.MethodGet,
				Host:   "example.com",
				URL: &url.URL{
					Scheme: "http",
					Host:   "example.com",
					User:   url.UserPassword("user", "pass"),
					Path:   "/a",
				},
				Header: make(http.Header),
			},
			want: errKeyURLUserInfo,
		},
		{
			name: "opaque URL",
			req: &http.Request{
				Method: http.MethodGet,
				Host:   "example.com",
				URL:    &url.URL{Opaque: "example.com/a"},
				Header: make(http.Header),
			},
			want: errKeyInvalidPath,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseRequestTarget(tc.req)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

// TestBaseKeyIgnoresForwardedProto covers D50 N1: any X-Forwarded-Proto value
// (missing, valid, invalid, empty, duplicate, list, OWS-padded) must not bypass
// keying or change the base key.
func TestBaseKeyIgnoresForwardedProto(t *testing.T) {
	variants := map[string]http.Header{
		"missing":   nil,
		"http":      {"X-Forwarded-Proto": {"http"}},
		"https":     {"X-Forwarded-Proto": {"https"}},
		"upper":     {"X-Forwarded-Proto": {"HTTP"}},
		"invalid":   {"X-Forwarded-Proto": {"ftp"}},
		"empty":     {"X-Forwarded-Proto": {""}},
		"duplicate": {"X-Forwarded-Proto": {"http", "https"}},
		"list":      {"X-Forwarded-Proto": {"http, https"}},
		"ows":       {"X-Forwarded-Proto": {" https "}},
	}
	want := mustKey(t, serverRequest("example.com", "", "/a", "", nil)).hash
	for name, header := range variants {
		t.Run(name, func(t *testing.T) {
			got := mustKey(t, serverRequest("example.com", "", "/a", "", header))
			if got.hash != want {
				t.Fatalf("X-Forwarded-Proto variant %q changed the base key", name)
			}
		})
	}
}

// TestBaseKeyURLSchemeDoesNotChangeKey covers D50 N2/N5: an empty scheme (QUIC
// relative target) and any case variant of http/https all normalize to the same
// fixed scheme namespace.
func TestBaseKeyURLSchemeDoesNotChangeKey(t *testing.T) {
	want := mustKey(t, serverRequest("example.com", "https", "/a", "", nil)).hash
	for _, scheme := range []string{"", "http", "https", "HTTP", "HttpS"} {
		got := mustKey(t, serverRequest("example.com", scheme, "/a", "", nil))
		if got.hash != want {
			t.Fatalf("scheme %q changed the base key", scheme)
		}
	}
}

// TestBaseKeyPortNormalizationFixed443 covers D50 N6: a portless request and an
// explicit :443 collapse to one key; :80 and :8080 stay distinct regardless of
// the request's URL scheme.
func TestBaseKeyPortNormalizationFixed443(t *testing.T) {
	base := mustKey(t, absoluteRequest(t, "https://example.com/a"))
	for _, u := range []string{
		"https://example.com:443/a",
		"http://example.com:443/a",
		"http://example.com/a",
	} {
		if mustKey(t, absoluteRequest(t, u)).hash != base.hash {
			t.Fatalf("%s must share the default-port key", u)
		}
	}
	for _, u := range []string{
		"http://example.com:80/a",
		"https://example.com:80/a",
		"https://example.com:8080/a",
	} {
		if mustKey(t, absoluteRequest(t, u)).hash == base.hash {
			t.Fatalf("%s must not share the default-port key", u)
		}
	}
}

// TestNormalizePort covers D50 N8: the default port is an explicit argument and
// is not derived from keySchemeToken or the request protocol.
func TestNormalizePort(t *testing.T) {
	tests := []struct {
		port    string
		hasPort bool
		def     string
		want    string
	}{
		{port: "", hasPort: false, def: "443", want: ""},
		{port: "443", hasPort: true, def: "443", want: ""},
		{port: "80", hasPort: true, def: "443", want: "80"},
		{port: "8080", hasPort: true, def: "443", want: "8080"},
		{port: "443", hasPort: true, def: "80", want: "443"},
		{port: "80", hasPort: true, def: "80", want: ""},
	}
	for _, tc := range tests {
		if got := normalizePort(tc.port, tc.hasPort, tc.def); got != tc.want {
			t.Fatalf("normalizePort(%q,%v,%q)=%q want %q", tc.port, tc.hasPort, tc.def, got, tc.want)
		}
	}
}

// TestBaseKeyVersionIsolation covers D50 N9: the key version is v2 and a v2 key
// can never collide with the v1 preimage for the same request.
func TestBaseKeyVersionIsolation(t *testing.T) {
	if baseKeyVersion != "v2" {
		t.Fatalf("baseKeyVersion = %q, want v2", baseKeyVersion)
	}
	// v1 preimage for https://example.com/a (no port, scheme https, no query).
	v1 := sha256.Sum256([]byte("v1\nexample.com\n\nhttps\n/a\n"))
	got := mustKey(t, absoluteRequest(t, "https://example.com/a"))
	if got.hash == v1 {
		t.Fatal("v2 key must differ from the v1 preimage")
	}
}
