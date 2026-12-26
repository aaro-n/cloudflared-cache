package cache

import (
	"errors"
	"net/http"
	"net/textproto"
	"strings"
)

// decisionReason is a static, low-cardinality diagnostic. It never contains a
// header value, query or path.
type decisionReason string

const (
	reasonEligible decisionReason = "eligible"

	reasonCacheDisabled              decisionReason = "cache_disabled"
	reasonInvalidRequest             decisionReason = "invalid_request"
	reasonMethod                     decisionReason = "method_not_allowed"
	reasonUpgrade                    decisionReason = "upgrade"
	reasonRange                      decisionReason = "range"
	reasonAuthorization              decisionReason = "authorization"
	reasonCookie                     decisionReason = "cookie"
	reasonSignature                  decisionReason = "signature"
	reasonRequestNoStore             decisionReason = "request_no_store"
	reasonRequestCacheControlInvalid decisionReason = "request_cache_control_invalid"
	reasonRequestBody                decisionReason = "request_body"
	reasonAcceptEncodingMissing      decisionReason = "accept_encoding_missing"
	reasonAcceptEncodingEmpty        decisionReason = "accept_encoding_empty"
	reasonAcceptEncodingInvalid      decisionReason = "accept_encoding_invalid"
	reasonAcceptEncodingTooLarge     decisionReason = "accept_encoding_too_large"
	reasonRuleUnmatched              decisionReason = "rule_unmatched"
	reasonRuleDisabled               decisionReason = "rule_disabled"
	reasonInvalidHost                decisionReason = "invalid_host"
	reasonMissingHost                decisionReason = "missing_host"
	reasonInvalidPort                decisionReason = "invalid_port"
	reasonInvalidScheme              decisionReason = "invalid_scheme"
	reasonInvalidPath                decisionReason = "invalid_path"
	reasonUnsafePath                 decisionReason = "unsafe_path"
	reasonURLUserInfo                decisionReason = "url_userinfo"
	reasonNotImplemented             decisionReason = "cache_not_implemented"
	reasonMethodNotCacheable         decisionReason = "method_not_cacheable"
	reasonClientConditional          decisionReason = "client_conditional"

	// T6 read-path outcomes.
	reasonHit  decisionReason = "hit"
	reasonMiss decisionReason = "miss"
)

// requestDecision is T2's request-phase result. It authorizes a future cache
// lookup; T2 itself still passes every request to the origin.
type requestDecision struct {
	eligible bool
	reason   decisionReason
	rule     *Rule
	target   requestTarget
	key      baseKey
	keyOK    bool

	// forceRevalidate is set by a request-side "Cache-Control: no-cache"
	// (RFC 9111 5.2.1.4, F-022): the request stays eligible, but a stored
	// response must not be reused without successful revalidation.
	forceRevalidate bool

	// D42 request admission result, kept for the later variant-key stage.
	acceptEncoding acceptEncoding
	aeCanonical    string
}

func (d requestDecision) cacheKey() (baseKey, bool) {
	if !d.eligible || !d.keyOK {
		return baseKey{}, false
	}
	return d.key, true
}

func (e *Engine) evaluateRequest(req *http.Request) requestDecision {
	if !e.cfg.Enabled {
		return requestDecision{reason: reasonCacheDisabled}
	}
	if req == nil || req.URL == nil {
		return requestDecision{reason: reasonInvalidRequest}
	}

	target, err := parseRequestTarget(req)
	if err != nil {
		return requestDecision{reason: reasonForKeyError(err)}
	}
	decision := requestDecision{
		target: target,
		key:    baseKeyForTarget(target),
		keyOK:  true,
	}
	if pathHasUnsafeSegments(target.escapedPath) {
		decision.reason = reasonUnsafePath
		return decision
	}

	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		decision.reason = reasonMethod
		return decision
	}
	if requestIsUpgrade(req) {
		decision.reason = reasonUpgrade
		return decision
	}
	if headerHasKey(req.Header, "Range") || headerHasKey(req.Header, "If-Range") {
		decision.reason = reasonRange
		return decision
	}
	if headerHasKey(req.Header, "Authorization") {
		decision.reason = reasonAuthorization
		return decision
	}
	if headerHasKey(req.Header, "Cookie") {
		decision.reason = reasonCookie
		return decision
	}
	if headerHasKey(req.Header, "Signature") {
		decision.reason = reasonSignature
		return decision
	}
	if noStore, noCache, invalid := requestCacheControl(req); invalid {
		decision.reason = reasonRequestCacheControlInvalid
		return decision
	} else if noStore {
		decision.reason = reasonRequestNoStore
		return decision
	} else if noCache {
		// The request is still eligible (unlike no-store): lookup proceeds,
		// but reuse of a stored response requires successful revalidation.
		decision.forceRevalidate = true
	}
	if requestHasBody(req) {
		decision.reason = reasonRequestBody
		return decision
	}
	ae, aeCanonical, aeReason := requestAcceptEncoding(req)
	if aeReason != "" {
		decision.reason = aeReason
		return decision
	}
	decision.acceptEncoding = ae
	decision.aeCanonical = aeCanonical

	rule := (*Rule)(nil)
	if e.matcher != nil {
		rule = e.matcher.match(req, target)
	}
	if rule == nil {
		decision.reason = reasonRuleUnmatched
		return decision
	}
	if !rule.Enabled {
		decision.reason = reasonRuleDisabled
		return decision
	}
	decision.rule = rule
	decision.eligible = true
	decision.reason = reasonEligible
	return decision
}

func reasonForKeyError(err error) decisionReason {
	switch {
	case errors.Is(err, errKeyMissingHost):
		return reasonMissingHost
	case errors.Is(err, errKeyInvalidPort):
		return reasonInvalidPort
	case errors.Is(err, errKeyInvalidScheme):
		return reasonInvalidScheme
	case errors.Is(err, errKeyInvalidPath):
		return reasonInvalidPath
	case errors.Is(err, errKeyURLUserInfo):
		return reasonURLUserInfo
	case errors.Is(err, errKeyNilRequest):
		return reasonInvalidRequest
	default:
		return reasonInvalidHost
	}
}

// pathHasUnsafeSegments rejects cache-deception shapes that an origin may
// normalize differently: dot-segments and percent-encoded dot/separators. It is
// a BYPASS, not a path rewrite, so the original request is still forwarded.
func pathHasUnsafeSegments(escapedPath string) bool {
	lower := strings.ToLower(escapedPath)
	if strings.Contains(lower, "%2e") || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
		return true
	}
	for _, seg := range strings.Split(escapedPath, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

// requestIsUpgrade treats an Upgrade header (even empty) and a Connection token
// "upgrade" as unsafe. cloudflared sets Connection: keep-alive on normal HTTP
// requests, so only the token is inspected.
func requestIsUpgrade(req *http.Request) bool {
	if headerHasKey(req.Header, "Upgrade") {
		return true
	}
	return headerHasToken(req.Header, "Connection", "upgrade")
}

func headerHasToken(h http.Header, name, token string) bool {
	for _, line := range h.Values(name) {
		for _, part := range strings.Split(line, ",") {
			if strings.EqualFold(trimOWS(part), token) {
				return true
			}
		}
	}
	return false
}

// requestCacheControl reports request-side no-store and no-cache. A
// malformed field is conservatively treated as invalid so the request
// bypasses.
func requestCacheControl(req *http.Request) (noStore, noCache, invalid bool) {
	values := req.Header.Values("Cache-Control")
	if len(values) == 0 {
		return false, false, false
	}
	cc, err := parseCacheControl(values)
	if err != nil {
		return false, false, true
	}
	return cc.NoStore, cc.NoCache, false
}

// requestAcceptEncoding enforces D42 request admission: missing or empty AE
// bypasses, non-empty AE must parse into the normalized full negotiation
// instruction. The parsed value is reused by the later variant-key stage so
// the request header is not interpreted differently in two places.
func requestAcceptEncoding(req *http.Request) (acceptEncoding, string, decisionReason) {
	values, present := req.Header[textproto.CanonicalMIMEHeaderKey(acceptEncodingHeaderName)]
	if !present || len(values) == 0 {
		return acceptEncoding{}, "", reasonAcceptEncodingMissing
	}
	if len(values) != 1 {
		return acceptEncoding{}, "", reasonAcceptEncodingInvalid
	}
	if trimOWS(values[0]) == "" {
		return acceptEncoding{}, "", reasonAcceptEncodingEmpty
	}
	ae, err := parseAcceptEncoding(values)
	if err != nil {
		if errors.Is(err, errAcceptEncodingTooLarge) {
			return acceptEncoding{}, "", reasonAcceptEncodingTooLarge
		}
		return acceptEncoding{}, "", reasonAcceptEncodingInvalid
	}
	return ae, canonicalAcceptEncoding(ae), ""
}

// requestHasBody only uses HTTP framing metadata. Do not inspect req.Body:
// net/http's HTTP/2 server always installs a non-NoBody requestBody wrapper,
// even for requests without a body.
func requestHasBody(req *http.Request) bool {
	return req.ContentLength != 0 || len(req.TransferEncoding) > 0
}
