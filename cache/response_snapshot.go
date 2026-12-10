package cache

import (
	"net/http"
	"strconv"
	"strings"
)

// snapshotState is T3c's three-way classification. The zero value is
// snapshotUndecidable so partially built results fail closed.
type snapshotState uint8

const (
	snapshotUndecidable snapshotState = iota
	snapshotNotAdmissible
	snapshotReady
)

type snapshotReason string

const (
	snapshotReasonReady                 snapshotReason = "ready"
	snapshotReasonInvalidInput          snapshotReason = "invalid_input"
	snapshotReasonAdmissionNotCandidate snapshotReason = "admission_not_candidate"
	snapshotReasonFreshnessUndecidable  snapshotReason = "freshness_undecidable"
	snapshotReasonStatus                snapshotReason = "status_not_snapshotable"
	snapshotReasonSetCookie             snapshotReason = "set_cookie"
	snapshotReasonContentEncoding       snapshotReason = "content_encoding"
	snapshotReasonUncompressed          snapshotReason = "uncompressed"
	snapshotReasonTrailerDeclared       snapshotReason = "trailer_declared"
	snapshotReasonTrailerPresent        snapshotReason = "trailer_present"
	snapshotReasonTrailerUnknown        snapshotReason = "trailer_unknown"
	snapshotReasonProtocolUnknown       snapshotReason = "protocol_unknown"
	snapshotReasonTransferEncoding      snapshotReason = "transfer_encoding"
	snapshotReasonProtocolHeader        snapshotReason = "protocol_header"
	snapshotReasonContentLength204      snapshotReason = "content_length_204"
	snapshotReasonContentLengthUnknown  snapshotReason = "content_length_unknown"
	snapshotReasonContentLengthInvalid  snapshotReason = "content_length_invalid"
	snapshotReasonContentLengthMismatch snapshotReason = "content_length_mismatch"
	snapshotReasonBodyMissing           snapshotReason = "body_missing"
	snapshotReasonConnectionInvalid     snapshotReason = "connection_invalid"
	snapshotReasonSemanticFieldRemoved  snapshotReason = "semantic_field_removed"
)

// responseSnapshot is the filtered, immutable response representation that can
// be handed to the storage layer. It is a write candidate, not a final commit
// permit: trailerPending must be re-checked at Body EOF by T5.
type responseSnapshot struct {
	state  snapshotState
	reason snapshotReason

	statusCode int
	header     http.Header // deep copy; callers must treat it as read-only
	bodyLength int64

	trailerPending bool

	// freshness is carried verbatim from T3b. T3c never recomputes it.
	freshness freshnessDecision
}

func (s responseSnapshot) ready() bool {
	return s.state == snapshotReady
}

// buildResponseSnapshot validates and filters one origin response for storage.
// It only reads resp headers and framing metadata; it never touches the Body.
func buildResponseSnapshot(admission responseDecision, freshness freshnessDecision, resp *http.Response) responseSnapshot {
	if resp == nil {
		return snapshotResult(snapshotUndecidable, snapshotReasonInvalidInput)
	}
	if !admission.candidate() {
		return snapshotResult(snapshotNotAdmissible, snapshotReasonAdmissionNotCandidate)
	}
	if freshness.state == freshnessUndecidable {
		return snapshotResult(snapshotUndecidable, snapshotReasonFreshnessUndecidable)
	}

	switch resp.StatusCode {
	case http.StatusOK, http.StatusNonAuthoritativeInfo, http.StatusNoContent:
	default:
		return snapshotResult(snapshotNotAdmissible, snapshotReasonStatus)
	}

	h := canonicalHeaderCopy(resp.Header)

	if resp.ProtoMajor < 1 || resp.ProtoMajor > 3 {
		return snapshotResult(snapshotUndecidable, snapshotReasonProtocolUnknown)
	}
	if len(resp.TransferEncoding) > 0 || headerHasKey(h, "Transfer-Encoding") {
		return snapshotResult(snapshotUndecidable, snapshotReasonTransferEncoding)
	}
	if resp.ProtoMajor >= 2 {
		for _, name := range []string{"Connection", "Keep-Alive", "Proxy-Connection", "Upgrade"} {
			if headerHasKey(h, name) {
				return snapshotResult(snapshotUndecidable, snapshotReasonProtocolHeader)
			}
		}
	}
	if state, reason := validateContentLengthHeader(resp.ContentLength, h); state != snapshotReady {
		return snapshotResult(state, reason)
	}

	// These checks run before filtering: removing a prohibited field must not
	// turn an inadmissible response into a storable one.
	if headerHasKey(h, "Set-Cookie") {
		return snapshotResult(snapshotNotAdmissible, snapshotReasonSetCookie)
	}
	if headerHasKey(h, "Content-Encoding") {
		return snapshotResult(snapshotUndecidable, snapshotReasonContentEncoding)
	}
	if resp.Uncompressed {
		return snapshotResult(snapshotUndecidable, snapshotReasonUncompressed)
	}

	trailerState, trailerReason, pending := snapshotTrailerState(h, resp)
	if trailerState != snapshotReady {
		return snapshotResult(trailerState, trailerReason)
	}

	var bodyLength int64
	if resp.StatusCode == http.StatusNoContent {
		if resp.ContentLength != 0 {
			return snapshotResult(snapshotNotAdmissible, snapshotReasonContentLength204)
		}
	} else {
		if resp.ContentLength < 0 {
			return snapshotResult(snapshotUndecidable, snapshotReasonContentLengthUnknown)
		}
		if resp.Body == nil {
			return snapshotResult(snapshotUndecidable, snapshotReasonBodyMissing)
		}
		bodyLength = resp.ContentLength
	}

	header, reason, ok := filterResponseHeaders(h)
	if !ok {
		return snapshotResult(snapshotUndecidable, reason)
	}

	return responseSnapshot{
		state:          snapshotReady,
		reason:         snapshotReasonReady,
		statusCode:     resp.StatusCode,
		header:         header,
		bodyLength:     bodyLength,
		trailerPending: pending,
		freshness:      freshness,
	}
}

// snapshotTrailerState distinguishes declared, confirmed and pending trailers.
// Only actual entries count as present; a non-nil but empty map is not enough.
func snapshotTrailerState(h http.Header, resp *http.Response) (snapshotState, snapshotReason, bool) {
	if headerHasKey(h, "Trailer") {
		return snapshotNotAdmissible, snapshotReasonTrailerDeclared, false
	}
	if len(resp.Trailer) > 0 {
		return snapshotNotAdmissible, snapshotReasonTrailerPresent, false
	}
	switch resp.ProtoMajor {
	case 2:
		// HTTP/2 trailers are delivered after the body; T5 must re-check.
		return snapshotReady, "", true
	case 1:
		// buildResponseSnapshot already rejects transfer codings before this
		// point; the guard keeps the helper safe if it is reused directly.
		if len(resp.TransferEncoding) == 0 && !headerHasKey(h, "Transfer-Encoding") {
			return snapshotReady, "", false
		}
		return snapshotUndecidable, snapshotReasonTrailerUnknown, false
	default:
		return snapshotUndecidable, snapshotReasonTrailerUnknown, false
	}
}

// validateContentLengthHeader checks the wire CL against resp.ContentLength.
// The header is removed from the snapshot later; bodyLength is authoritative.
func validateContentLengthHeader(contentLength int64, h http.Header) (snapshotState, snapshotReason) {
	if !headerHasKey(h, "Content-Length") {
		return snapshotReady, ""
	}
	values := h.Values("Content-Length")
	if len(values) == 0 {
		return snapshotUndecidable, snapshotReasonContentLengthInvalid
	}
	var parsed int64
	have := false
	for _, line := range values {
		for _, raw := range strings.Split(line, ",") {
			part := trimOWS(raw)
			if part == "" {
				return snapshotUndecidable, snapshotReasonContentLengthInvalid
			}
			n, ok := parseContentLengthValue(part)
			if !ok {
				return snapshotUndecidable, snapshotReasonContentLengthInvalid
			}
			if !have {
				parsed = n
				have = true
				continue
			}
			if n != parsed {
				return snapshotUndecidable, snapshotReasonContentLengthInvalid
			}
		}
	}
	if contentLength >= 0 && parsed != contentLength {
		return snapshotUndecidable, snapshotReasonContentLengthMismatch
	}
	return snapshotReady, ""
}

func parseContentLengthValue(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func snapshotResult(state snapshotState, reason snapshotReason) responseSnapshot {
	return responseSnapshot{state: state, reason: reason}
}
