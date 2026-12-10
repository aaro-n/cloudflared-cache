package cache

import (
	"net/http"
	"strings"
)

// responseHopByHopHeaders are removed both from the stored snapshot and from any
// replayed response. The list follows RFC 9110 §7.6.1 plus the proxy-specific
// fields called out by F-039/F-040.
var responseHopByHopHeaders = map[string]struct{}{
	"Connection":                {},
	"Keep-Alive":                {},
	"Proxy-Connection":          {},
	"Transfer-Encoding":         {},
	"Te":                        {},
	"Trailer":                   {},
	"Upgrade":                   {},
	"Proxy-Authenticate":        {},
	"Proxy-Authorization":       {},
	"Proxy-Authentication-Info": {},
}

// protectedSnapshotHeaders already participated in T3a/T3b or later 304
// merging. If a Connection token would remove one of them, the snapshot is
// refused instead of silently storing an object with different semantics.
var protectedSnapshotHeaders = map[string]struct{}{
	"Cache-Control":    {},
	"Vary":             {},
	"Date":             {},
	"Expires":          {},
	"Etag":             {},
	"Last-Modified":    {},
	"Content-Type":     {},
	"Content-Location": {},
}

// canonicalHeaderCopy deep-copies a header map and canonicalizes field names so
// lookups and deletions cannot be bypassed by non-canonical keys. Duplicate
// differently-cased names are merged.
func canonicalHeaderCopy(src http.Header) http.Header {
	out := make(http.Header, len(src))
	for name, values := range src {
		canonical := http.CanonicalHeaderKey(name)
		out[canonical] = append(out[canonical], values...)
	}
	return out
}

// filterResponseHeaders returns a deep copy with hop-by-hop, proxy-specific and
// regenerated fields removed. Unknown end-to-end fields are preserved.
//
// Callers must reject Set-Cookie, Content-Encoding, Uncompressed and Trailer
// state before calling this helper; filtering must never be used to turn an
// inadmissible response into a storable one.
func filterResponseHeaders(src http.Header) (http.Header, snapshotReason, bool) {
	source := canonicalHeaderCopy(src)
	filtered := source.Clone()

	dynamic := make(map[string]struct{})
	for _, name := range []string{"Connection", "Proxy-Connection"} {
		for _, line := range source.Values(name) {
			if !collectConnectionTokens(line, dynamic) {
				return nil, snapshotReasonConnectionInvalid, false
			}
		}
	}

	for name := range responseHopByHopHeaders {
		filtered.Del(name)
	}
	for name := range dynamic {
		filtered.Del(name)
	}
	filtered.Del("Age")
	filtered.Del("Content-Length")

	for name := range protectedSnapshotHeaders {
		if headerHasKey(source, name) && !headerHasKey(filtered, name) {
			return nil, snapshotReasonSemanticFieldRemoved, false
		}
	}
	return filtered, "", true
}

// collectConnectionTokens parses one Connection/Proxy-Connection field line.
// Empty list members are ignored; a non-empty member must be a valid token.
func collectConnectionTokens(line string, out map[string]struct{}) bool {
	for {
		token := line
		if i := strings.IndexByte(line, ','); i >= 0 {
			token = line[:i]
			line = line[i+1:]
		} else {
			line = ""
		}
		token = trimOWS(token)
		if token != "" {
			for i := 0; i < len(token); i++ {
				if !isTChar(token[i]) {
					return false
				}
			}
			out[http.CanonicalHeaderKey(token)] = struct{}{}
		}
		if line == "" {
			return true
		}
	}
}
