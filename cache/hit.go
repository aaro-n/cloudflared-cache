package cache

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// cacheCorruptInvalidateTimeout bounds entry to corruption invalidation. It is
// not a hard timeout: os.Remove cannot be interrupted, so a blocked filesystem
// call may exceed it while holding store.mu (F8-D10).
const cacheCorruptInvalidateTimeout = time.Second

// hasClientConditional reports whether the request carries a conditional header
// whose 304 evaluation belongs to T7. T6 never serves such a request from cache.
func hasClientConditional(h http.Header) bool {
	for name := range h {
		switch {
		case strings.EqualFold(name, "If-None-Match"),
			strings.EqualFold(name, "If-Modified-Since"),
			strings.EqualFold(name, "If-Match"),
			strings.EqualFold(name, "If-Unmodified-Since"):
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

// lookupBypassReason returns the static reason a request did not perform a
// cache lookup. It is only used for BYPASS diagnostics and never carries a
// header value, path or query.
func lookupBypassReason(req *http.Request, decision requestDecision) decisionReason {
	if !decision.eligible {
		return decision.reason
	}
	if req == nil {
		return reasonInvalidRequest
	}
	if req.Method != http.MethodGet {
		return reasonMethodNotCacheable
	}
	if hasClientConditional(req.Header) {
		return reasonClientConditional
	}
	if decision.aeCanonical == "" {
		if !headerHasKey(req.Header, acceptEncodingHeaderName) {
			return reasonAcceptEncodingMissing
		}
		return reasonAcceptEncodingInvalid
	}
	return reasonInvalidRequest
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
	if e.hitPeekHook != nil {
		e.hitPeekHook(id)
	}
	reader, entry, err := st.openObjectEntry(req.Context(), id)
	if err != nil {
		e.handleHitOpenError(id, err)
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
		if errors.Is(err, fs.ErrNotExist) || isInvalidStoredMetadata(err) {
			e.logObjectCorrupt()
			e.invalidateCorruptObject(id, entry.Generation)
		}
		return nil, false
	}
	// The metadata and body must describe the exact generation the read
	// reference pins; otherwise a concurrent replace would mix versions.
	// Generation/BodyLength drift with a newer metadata generation is a normal
	// concurrent replacement and must never invalidate the newer generation.
	// A same-generation mismatch or identity mismatch is corruption of the
	// pinned generation.
	if meta.Identity != id || meta.Generation != entry.Generation || meta.BodyLength != entry.BodyLength {
		if meta.Identity != id || meta.Generation == entry.Generation {
			e.logObjectCorrupt()
			e.invalidateCorruptObject(id, entry.Generation)
		}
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
		Body: newBoundedBodyReader(reader, meta.BodyLength, func() {
			e.logObjectCorrupt()
			e.invalidateCorruptObject(id, entry.Generation)
		}),
		Request: req,
	}
	e.setCacheStatusHeader(resp, cacheStatusHit)
	ok = true
	return resp, true
}

// handleHitOpenError logs and, when the open error pins a corrupt generation,
// invalidates exactly that generation. It never changes the response path: the
// caller still falls back to the origin.
func (e *Engine) handleHitOpenError(id objectIdentity, err error) {
	var openErr *objectOpenError
	if !errors.As(err, &openErr) || !openErr.Invalidate() {
		return
	}
	e.logObjectCorrupt()
	e.invalidateCorruptObject(id, openErr.Generation())
}

// invalidateCorruptObject removes the pinned generation with an independent
// context: a body Close runs after the request context is cancelled, and a
// failed invalidation must not affect the request or shutdown (F8-D3/D4).
func (e *Engine) invalidateCorruptObject(id objectIdentity, generation uint64) {
	st := e.currentStore()
	if st == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), cacheCorruptInvalidateTimeout)
	defer cancel()
	if err := st.removeObjectIfGeneration(ctx, id, generation); err != nil {
		// Never log the error value: it can contain a local path. Store closed
		// during shutdown is an expected no-op for this best-effort cleanup.
		e.log.Warn().
			Str("event", "cache_object_corrupt").
			Str("reason", "cache_object_invalidate_failed").
			Msg("cache object corruption invalidation failed")
	}
}

func (e *Engine) logObjectCorrupt() {
	e.log.Warn().
		Str("event", "cache_object_corrupt").
		Str("reason", "cache_object_corrupt").
		Msg("cache object corrupt; bypassing")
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
