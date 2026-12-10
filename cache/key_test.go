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
			name:  "default http port",
			a:     absoluteRequest(t, "http://example.com:80/a"),
			b:     absoluteRequest(t, "http://example.com/a"),
			equal: true,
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
			name: "forwarded proto wins over URL scheme",
			a: serverRequest("example.com", "http", "/a", "", http.Header{
				"X-Forwarded-Proto": []string{"https"},
			}),
			b:     absoluteRequest(t, "https://example.com/a"),
			equal: true,
		},
		{
			name:  "URL scheme is used without forwarded proto",
			a:     serverRequest("example.com", "http", "/a", "", nil),
			b:     absoluteRequest(t, "http://example.com/a"),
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
	badProto := http.Header{"X-Forwarded-Proto": []string{"https", "http"}}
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
		{name: "invalid forwarded proto", req: serverRequest("example.com", "", "/a", "", badProto), want: errKeyInvalidForwarded},
		{
			name: "unsupported forwarded proto",
			req: serverRequest("example.com", "", "/a", "", http.Header{
				"X-Forwarded-Proto": []string{"ftp"},
			}),
			want: errKeyInvalidForwarded,
		},
		{
			name: "unsupported URL scheme",
			req:  serverRequest("example.com", "ftp", "/a", "", nil),
			want: errKeyInvalidScheme,
		},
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
