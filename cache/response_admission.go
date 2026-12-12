package cache

import (
	"net/http"
	"net/textproto"
)

// responseAdmission is T3a's three-way classification. Only responseAdmissible
// is a storage candidate; it is not a final write permit (T5 re-checks Body and
// Trailer state at EOF).
type responseAdmission uint8

// The zero value is responseUndecidable so an unset or partially built decision
// fails closed rather than being treated as a storage candidate.
const (
	responseUndecidable responseAdmission = iota
	responseNotAdmissible
	responseAdmissible
)

type responseReason string

const (
	responseReasonAdmissible           responseReason = "admissible"
	responseReasonInvalidInput         responseReason = "invalid_input"
	responseReasonRequestBypass        responseReason = "request_bypass"
	responseReasonHeadRequest          responseReason = "head_request"
	responseReasonStatus               responseReason = "status_not_cacheable"
	responseReasonSetCookie            responseReason = "set_cookie"
	responseReasonCacheControlInvalid  responseReason = "cache_control_invalid"
	responseReasonNoStore              responseReason = "no_store"
	responseReasonPrivate              responseReason = "private"
	responseReasonVaryStar             responseReason = "vary_star"
	responseReasonVaryInvalid          responseReason = "vary_invalid"
	responseReasonContentEncoding      responseReason = "content_encoding_present"
	responseReasonContentEncodingEmpty responseReason = "content_encoding_empty"
	responseReasonContentLengthUnknown responseReason = "content_length_unknown"
	responseReasonContentLengthInvalid responseReason = "content_length_invalid"
	responseReasonContentLengthOver    responseReason = "content_length_over"
	responseReasonContentLength204     responseReason = "content_length_invalid_204"
	responseReasonContentTypeSSE       responseReason = "content_type_sse"
	responseReasonContentTypeInvalid   responseReason = "content_type_invalid"
	responseReasonContentTypeMulti     responseReason = "content_type_multi"
	responseReasonTrailerDeclared      responseReason = "trailer_declared"
	responseReasonTrailerPresent       responseReason = "trailer_present"
	responseReasonTrailerUnknown       responseReason = "trailer_unknown"
)

type responseAdmissionConfig struct {
	MaxObjectSize int64
}

// responseDecision is T3a's admission result. cacheControl and varyNames are
// retained for T3b/T3c; this phase does not compute freshness or filter headers.
type responseDecision struct {
	admission responseAdmission
	reason    responseReason

	// no-cache: storable but must be validated before reuse.
	revalidate bool

	// HTTP/2 may expose trailers only after the body reaches EOF. A candidate
	// with trailerPending=true must be re-checked by T5 before commit.
	trailerPending bool

	cacheControl cacheControlPolicy
	varyNames    []string
}

func (d responseDecision) candidate() bool {
	return d.admission == responseAdmissible
}

// evaluateResponseAdmission classifies one origin response for an eligible T2
// request. It only reads headers and never touches the Body, status or headers.
// Response admission does not depend on freshness (T3b) or header filtering
// (T3c).
func evaluateResponseAdmission(
	req *http.Request,
	reqDecision requestDecision,
	resp *http.Response,
	cfg responseAdmissionConfig,
) responseDecision {
	if req == nil || resp == nil {
		return responseDecision{admission: responseUndecidable, reason: responseReasonInvalidInput}
	}
	if !reqDecision.eligible {
		return responseDecision{admission: responseNotAdmissible, reason: responseReasonRequestBypass}
	}
	if req.Method == http.MethodHead {
		return responseDecision{admission: responseNotAdmissible, reason: responseReasonHeadRequest}
	}

	switch resp.StatusCode {
	case http.StatusOK, http.StatusNonAuthoritativeInfo, http.StatusNoContent:
	default:
		return responseDecision{admission: responseNotAdmissible, reason: responseReasonStatus}
	}

	if headerHasKey(resp.Header, "Set-Cookie") {
		return responseDecision{admission: responseNotAdmissible, reason: responseReasonSetCookie}
	}

	cc, err := parseCacheControlPolicy(resp.Header.Values("Cache-Control"))
	if err != nil {
		return responseDecision{admission: responseUndecidable, reason: responseReasonCacheControlInvalid}
	}
	if cc.NoStore {
		return responseDecision{
			admission:    responseNotAdmissible,
			reason:       responseReasonNoStore,
			cacheControl: cc,
		}
	}
	if cc.Private {
		return responseDecision{
			admission:    responseNotAdmissible,
			reason:       responseReasonPrivate,
			cacheControl: cc,
		}
	}

	decision := responseDecision{
		admission:    responseAdmissible,
		reason:       responseReasonAdmissible,
		revalidate:   cc.NoCache,
		cacheControl: cc,
	}
	fail := func(state responseAdmission, reason responseReason) responseDecision {
		decision.admission = state
		decision.reason = reason
		return decision
	}

	// Vary is AE-only per PD-01 B / D52: any non-AE field rejects the response.
	names, outcome := parseVaryNamesAEOnly(resp.Header.Values("Vary"))
	switch outcome {
	case varyNeverStore:
		return fail(responseNotAdmissible, responseReasonVaryStar)
	case varyUnsupported:
		return fail(responseNotAdmissible, responseReasonVaryInvalid)
	}
	decision.varyNames = names

	switch contentEncodingAdmission(resp.Header) {
	case cePresent:
		return fail(responseUndecidable, responseReasonContentEncoding)
	case ceEmpty:
		return fail(responseUndecidable, responseReasonContentEncodingEmpty)
	}

	if state, reason := contentLengthAdmission(resp.StatusCode, resp.ContentLength, cfg.MaxObjectSize); state != responseAdmissible {
		return fail(state, reason)
	}

	switch classifyContentType(resp.Header.Values("Content-Type")) {
	case contentTypeSSE:
		return fail(responseNotAdmissible, responseReasonContentTypeSSE)
	case contentTypeInvalid:
		return fail(responseUndecidable, responseReasonContentTypeInvalid)
	case contentTypeMulti:
		return fail(responseUndecidable, responseReasonContentTypeMulti)
	}

	state, reason, pending := trailerAdmission(resp)
	if state != responseAdmissible {
		return fail(state, reason)
	}
	decision.trailerPending = pending

	return decision
}

type contentEncodingState uint8

const (
	ceAbsent contentEncodingState = iota
	ceEmpty
	cePresent
)

// contentEncodingAdmission implements the scoped T3a policy: only an absent
// Content-Encoding is allowed. Any present value (including identity/gzip) is
// undecidable until PD-02 is decided.
func contentEncodingAdmission(h http.Header) contentEncodingState {
	values, present := h[textproto.CanonicalMIMEHeaderKey("Content-Encoding")]
	if !present {
		return ceAbsent
	}
	for _, v := range values {
		if trimOWS(v) != "" {
			return cePresent
		}
	}
	return ceEmpty
}

func contentLengthAdmission(statusCode int, contentLength, maxObjectSize int64) (responseAdmission, responseReason) {
	if maxObjectSize <= 0 {
		return responseUndecidable, responseReasonContentLengthInvalid
	}
	if statusCode == http.StatusNoContent {
		switch {
		case contentLength == 0:
			return responseAdmissible, responseReasonAdmissible
		case contentLength < 0:
			return responseUndecidable, responseReasonContentLengthUnknown
		default:
			return responseNotAdmissible, responseReasonContentLength204
		}
	}

	switch {
	case contentLength == -1:
		return responseNotAdmissible, responseReasonContentLengthUnknown
	case contentLength < -1:
		return responseUndecidable, responseReasonContentLengthInvalid
	case contentLength > maxObjectSize:
		return responseNotAdmissible, responseReasonContentLengthOver
	default:
		return responseAdmissible, responseReasonAdmissible
	}
}

// trailerAdmission implements the scoped T3a policy:
//   - Trailer declaration or present trailer values -> not admissible;
//   - HTTP/2 with resp.Trailer == nil -> candidate, pending final check at EOF;
//   - other protocols with uncertain trailer state -> undecidable.
func trailerAdmission(resp *http.Response) (responseAdmission, responseReason, bool) {
	if headerHasKey(resp.Header, "Trailer") {
		return responseNotAdmissible, responseReasonTrailerDeclared, false
	}
	if resp.Trailer != nil {
		return responseNotAdmissible, responseReasonTrailerPresent, false
	}

	switch observeTrailer(resp) {
	case trailerPresent:
		return responseNotAdmissible, responseReasonTrailerPresent, false
	case trailerAbsent:
		return responseAdmissible, responseReasonAdmissible, false
	case trailerUnknown:
		if resp.ProtoMajor == 2 {
			return responseAdmissible, responseReasonAdmissible, true
		}
		return responseUndecidable, responseReasonTrailerUnknown, false
	default:
		return responseUndecidable, responseReasonTrailerUnknown, false
	}
}
