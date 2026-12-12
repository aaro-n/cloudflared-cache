package cache

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// hasClientConditional reports whether the request carries a conditional header
// whose 304 evaluation belongs to T7. T6 never serves such a request from cache.
func hasClientConditional(h http.Header) bool {
	for _, name := range []string{"If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since"} {
		if headerHasKey(h, name) {
			return true
		}
	}
	return false
}

// lookupIdentity builds the AE-only storage identity for a cacheable GET. It
// returns false for any request shape T6 must not read from cache: non-GET,
// ineligible, conditional, or without an explicit Accept-Encoding variant.
func (e *Engine) lookupIdentity(req *http.Request, decision requestDecision) (objectIdentity, bool) {
	if req == nil || req.Method != http.MethodGet {
		return objectIdentity{}, false
	}
	if !decision.eligible || decision.aeCanonical == "" {
		return objectIdentity{}, false
	}
	if hasClientConditional(req.Header) {
		return objectIdentity{}, false
	}
	base, ok := decision.cacheKey()
	if !ok {
		return objectIdentity{}, false
	}
	variant, err := variantKeyForCanonicalAE(req.Header, nil, decision.aeCanonical)
	if err != nil {
		return objectIdentity{}, false
	}
	return newObjectIdentity(base.hash, variant.hash), true
}

// serveHit opens a freshness-checked object and synthesizes a HIT response. Any
// failure path closes the read reference and returns false so the caller can
// fall back to the origin without changing the client response (D54).
func (e *Engine) serveHit(req *http.Request, decision requestDecision, id objectIdentity) (*http.Response, bool) {
	st := e.currentStore()
	if st == nil {
		return nil, false
	}
	now := e.nowTime()
	// Cheap pre-check: do not open (and pin) objects already known to be stale
	// or requiring validation. The post-open recheck below is authoritative.
	if entry, ok := st.peekEntry(id); !ok || !entry.serviceable(now) {
		return nil, false
	}
	reader, entry, err := st.openObjectEntry(req.Context(), id)
	if err != nil {
		return nil, false
	}
	ok := false
	defer func() {
		if !ok {
			_ = reader.Close()
		}
	}()

	meta, err := st.readMetadata(id)
	if err != nil {
		return nil, false
	}
	// The metadata and body must describe the exact generation the read
	// reference pins; otherwise a concurrent replace would mix versions.
	if meta.Identity != id || meta.Generation != entry.Generation || meta.BodyLength != entry.BodyLength {
		return nil, false
	}
	if !meta.serviceable(now) {
		return nil, false
	}
	if !ceAcceptable(meta.ContentEncoding, decision.acceptEncoding) {
		return nil, false
	}
	header, _, filtered := filterResponseHeaders(meta.Header)
	if !filtered {
		return nil, false
	}
	if header == nil {
		header = make(http.Header)
	}
	header.Set("Content-Length", strconv.FormatInt(meta.BodyLength, 10))
	header.Set("Age", strconv.FormatInt(cacheCurrentAge(meta.Freshness, now), 10))

	resp := &http.Response{
		Status:        hitStatus(meta.Status),
		StatusCode:    meta.Status,
		Proto:         req.Proto,
		ProtoMajor:    req.ProtoMajor,
		ProtoMinor:    req.ProtoMinor,
		Header:        header,
		ContentLength: meta.BodyLength,
		Body:          reader,
		Request:       req,
	}
	ok = true
	return resp, true
}

func hitStatus(code int) string {
	if text := http.StatusText(code); text != "" {
		return fmt.Sprintf("%d %s", code, text)
	}
	return strconv.Itoa(code)
}

// cacheCurrentAge recomputes RFC 9111 current age at serve time. It never reuses
// a stored Age; it extends the corrected initial age by resident time.
func cacheCurrentAge(f storedFreshness, now time.Time) int64 {
	age := f.OriginAge
	if age < 0 {
		age = 0
	}
	if !f.ResponseTime.IsZero() && now.After(f.ResponseTime) {
		age = saturatingAddSeconds(age, durationToSeconds(now.Sub(f.ResponseTime)))
	}
	return clampDeltaSeconds(age)
}

// ceAcceptable reports whether a stored Content-Encoding can be served to a
// request with the given Accept-Encoding. identity is always acceptable.
func ceAcceptable(contentEncoding string, ae acceptEncoding) bool {
	for _, raw := range strings.Split(contentEncoding, ",") {
		token := strings.TrimSpace(raw)
		if token == "" || strings.EqualFold(token, "identity") {
			continue
		}
		if !acceptEncodingAllows(ae, token) {
			return false
		}
	}
	return true
}

func acceptEncodingAllows(ae acceptEncoding, token string) bool {
	for _, d := range ae.directives {
		if strings.EqualFold(d.token, token) {
			return d.q > 0
		}
	}
	for _, d := range ae.directives {
		if d.token == "*" {
			return d.q > 0
		}
	}
	return false
}
