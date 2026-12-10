package cache

import (
	"net/http"
	"strings"
)

// trailerState is the outcome of observing Trailer metadata on an origin
// response at the moment http.Response is returned by RoundTrip.
type trailerState uint8

const (
	// trailerAbsent means the response framing cannot carry a Trailer Section.
	trailerAbsent trailerState = iota
	// trailerPresent means the transport exposed trailer metadata. The response
	// is excluded from candidates by conservative policy, even if the origin
	// never sends actual trailer values.
	trailerPresent
	// trailerUnknown means trailers may exist but the transport did not expose
	// enough information without consuming the body.
	trailerUnknown
)

// observeTrailer determines whether a response's trailer metadata is observable
// at RoundTrip return, without reading the body.
//
// Approved rules:
//   - resp.Trailer != nil -> present.
//   - HTTP/1.1 non-chunked, no Trailer header -> absent.
//   - HTTP/1.1 non-chunked, but Trailer header present -> unknown (anomaly).
//   - HTTP/1.1 chunked, resp.Trailer == nil -> unknown.
//   - HTTP/2 (and other protocols), resp.Trailer == nil -> unknown.
func observeTrailer(resp *http.Response) trailerState {
	if resp == nil {
		return trailerUnknown
	}
	if resp.Trailer != nil {
		return trailerPresent
	}
	if resp.ProtoMajor == 1 {
		if !hasChunkedTransfer(resp.TransferEncoding) {
			if headerHasKey(resp.Header, "Trailer") {
				return trailerUnknown
			}
			return trailerAbsent
		}
		return trailerUnknown
	}
	return trailerUnknown
}

func hasChunkedTransfer(te []string) bool {
	for _, v := range te {
		if strings.EqualFold(v, "chunked") {
			return true
		}
	}
	return false
}

// headerHasKey reports whether the canonical key is present regardless of its
// value. An empty Trailer header still signals the protocol anomaly and must
// not be treated as absent.
func headerHasKey(h http.Header, key string) bool {
	if h == nil {
		return false
	}
	_, ok := h[http.CanonicalHeaderKey(key)]
	return ok
}
