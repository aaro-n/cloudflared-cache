package cache

// Parser fuzz targets (bounded smoke runs; CI does not run fuzzing).
// Covered here: Cache-Control tokenization and policy parsing, the
// Accept-Encoding parser, the AE-only Vary classifier, and the request
// target / cache-key derivation. Errors are valid outcomes for hostile
// input; only panics and hangs fail. Run locally with, for example:
//
//	go test -run '^$' -fuzz FuzzParseCacheControlPolicy -fuzztime 10s ./cache/

import (
	"net/http"
	"testing"
)

func FuzzSplitCacheControlDirectives(f *testing.F) {
	f.Add("max-age=3600")
	f.Add("no-store, private=\"a, b\"")
	f.Add("no-cache=\"x\", s-maxage=0")
	f.Add("  ,,, ")
	f.Add("max-age=\"unterminated")
	f.Add("n=\x00")
	f.Fuzz(func(t *testing.T, raw string) {
		_, _ = splitCacheControlDirectives(raw)
	})
}

func FuzzParseCacheControlPolicy(f *testing.F) {
	f.Add("max-age=1, no-cache", "public")
	f.Add("s-maxage=5, must-revalidate", "")
	f.Add("private=\"Set-Cookie, x\"", "immutable")
	f.Add("", "")
	f.Add("max-age=99999999999999999999", "max-age=1")
	f.Fuzz(func(t *testing.T, a, b string) {
		_, _ = parseCacheControlPolicy([]string{a, b})
	})
}

func FuzzParseCacheControl(f *testing.F) {
	f.Add("no-store", "")
	f.Add("no-cache, no-store", "")
	f.Add("private=\"quoted, list\"", "")
	f.Fuzz(func(t *testing.T, a, b string) {
		_, _ = parseCacheControl([]string{a, b})
	})
}

func FuzzParseAcceptEncoding(f *testing.F) {
	f.Add("gzip")
	f.Add("br;q=0.5, gzip;q=1.0, *;q=0")
	f.Add("identity;q=0")
	f.Add("\x00\xff")
	f.Add("a,bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	f.Fuzz(func(t *testing.T, raw string) {
		_, _ = parseAcceptEncoding([]string{raw})
	})
}

func FuzzParseVaryNamesAEOnly(f *testing.F) {
	f.Add("Accept-Encoding")
	f.Add("*")
	f.Add("Accept-Encoding, Accept-Language")
	f.Add("")
	f.Add("Accept-Encoding, X-\x00")
	f.Fuzz(func(t *testing.T, raw string) {
		_, _ = parseVaryNamesAEOnly([]string{raw})
	})
}

func FuzzRequestTargetBaseKey(f *testing.F) {
	f.Add(http.MethodGet, "https://example.com/assets/app.css")
	f.Add(http.MethodGet, "https://EXAMPLE.com:8443/a/./b/../c%2F?q=1")
	f.Add(http.MethodGet, "https://[::1]/%2e%2e/x")
	f.Add(http.MethodPost, "http://user:pass@example.com/")
	f.Add(http.MethodGet, "https://example.com")
	f.Fuzz(func(t *testing.T, method, rawURL string) {
		req, err := http.NewRequest(method, rawURL, nil)
		if err != nil {
			return
		}
		target, err := parseRequestTarget(req)
		if err != nil {
			return
		}
		_ = baseKeyForTarget(target)
	})
}
