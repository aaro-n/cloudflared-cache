package cache

import (
	"errors"
	"net/http"
)

// variantReason is a static diagnostic for T2b. It is not a production log
// field and never contains header names, values, paths or queries.
type variantReason string

const (
	variantComputed       variantReason = "computed"
	variantRequestBypass  variantReason = "request_bypass"
	variantInvalidInput   variantReason = "invalid_input"
	variantVaryStar       variantReason = "vary_star"
	variantVaryInvalid    variantReason = "vary_invalid"
	variantBudgetExceeded variantReason = "variant_budget_exceeded"
	variantAEInvalid      variantReason = "accept_encoding_invalid"
	variantNamesInvalid   variantReason = "variant_names_invalid"
	variantInternalError  variantReason = "internal_error"
)

// variantDecision is the response-variant identity for one eligible request.
// computed=false always carries a zero key; there is no partial result.
type variantDecision struct {
	computed bool
	reason   variantReason
	names    []string
	key      variantKey
}

// usableKey returns a key only for a computed identity. Consumers must use this
// gate instead of reading key directly, so a bypassed variant can never be
// stored or looked up as baseKey || zeroHash.
func (v variantDecision) usableKey() (variantKey, bool) {
	if !v.computed {
		return variantKey{}, false
	}
	return v.key, true
}

// evaluateResponseVariant computes the AE-only variant identity (PD-01 B / D52)
// for an eligible T2 request. It only reads request/response headers: it never
// mutates either object, never touches the Body, and never changes the T2
// admission decision. Any non-AE Vary field makes the response unstorable.
//
// Response admission (status, Cache-Control, Set-Cookie, CE, freshness) is
// intentionally out of scope; T3 decides whether a response may be stored.
func evaluateResponseVariant(req *http.Request, decision requestDecision, resp *http.Response) variantDecision {
	if req == nil || resp == nil {
		return variantDecision{reason: variantInvalidInput}
	}
	if !decision.eligible {
		return variantDecision{reason: variantRequestBypass}
	}
	if decision.aeCanonical == "" {
		return variantDecision{reason: variantAEInvalid}
	}

	names, outcome := parseVaryNamesAEOnly(resp.Header.Values("Vary"))
	switch outcome {
	case varyNeverStore:
		return variantDecision{reason: variantVaryStar}
	case varyUnsupported:
		return variantDecision{reason: variantVaryInvalid}
	}

	key, err := variantKeyForCanonicalAE(req.Header, names, decision.aeCanonical)
	if err != nil {
		return variantDecision{reason: variantReasonForError(err)}
	}
	return variantDecision{
		computed: true,
		reason:   variantComputed,
		names:    names,
		key:      key,
	}
}

// safeEvaluateResponseVariant is the Engine-facing wrapper. A cache-internal
// panic must not affect the proxy path (fail-open).
func safeEvaluateResponseVariant(req *http.Request, decision requestDecision, resp *http.Response) (vd variantDecision) {
	defer func() {
		if recover() != nil {
			vd = variantDecision{reason: variantInternalError}
		}
	}()
	return evaluateResponseVariant(req, decision, resp)
}

func variantReasonForError(err error) variantReason {
	switch {
	case errors.Is(err, bypassReasonBudgetExceeded):
		return variantBudgetExceeded
	case errors.Is(err, bypassReasonAEInvalid):
		return variantAEInvalid
	case errors.Is(err, bypassReasonNamesInvalid):
		return variantNamesInvalid
	default:
		return variantInternalError
	}
}
