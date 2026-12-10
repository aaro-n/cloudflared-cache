package cache

import (
	"net/http"
	"time"
)

// clockFunc and pipelineFunc are internal seams. They are not public config.
type clockFunc func() time.Time

type pipelineFunc func(
	req *http.Request,
	decision requestDecision,
	resp *http.Response,
	in freshnessInput,
	admissionCfg responseAdmissionConfig,
	freshnessCfg freshnessConfig,
) responsePipeline

// responsePipeline is the internal candidate result. T3d computes and discards
// it; it never causes storage or a HIT.
type responsePipeline struct {
	variant       variantDecision
	admission     responseDecision
	freshness     freshnessDecision
	snapshot      responseSnapshot
	internalError bool
}

// cacheCandidate reports whether the response passed the internal snapshot
// candidate decision. It does NOT mean "serve now" and must never be used as a
// HIT predicate: stale, must-revalidate and no-cache results remain candidates
// only in the storage/revalidation sense, and T3b's flags are preserved.
func (p responsePipeline) cacheCandidate() bool {
	if p.internalError {
		return false
	}
	_, ok := p.variant.usableKey()
	return ok && p.admission.candidate() &&
		p.freshness.state != freshnessUndecidable &&
		p.snapshot.ready()
}

// evaluateResponsePipeline runs T2b -> T3a -> T3b -> T3c for one eligible
// response. Every stage is fail-closed; the caller never reads the Body.
func evaluateResponsePipeline(
	req *http.Request,
	decision requestDecision,
	resp *http.Response,
	in freshnessInput,
	admissionCfg responseAdmissionConfig,
	freshnessCfg freshnessConfig,
) responsePipeline {
	if req == nil || resp == nil || !decision.eligible {
		return responsePipeline{}
	}
	variant := evaluateResponseVariant(req, decision, resp)
	admission := evaluateResponseAdmission(req, decision, resp, admissionCfg)
	freshness := evaluateFreshness(admission, resp, in, freshnessCfg)
	snapshot := buildResponseSnapshot(admission, freshness, resp)
	return responsePipeline{
		variant:   variant,
		admission: admission,
		freshness: freshness,
		snapshot:  snapshot,
	}
}

// safeResponsePipeline converts any cache-internal panic into internalError.
// Engine ignores the result and returns the original resp/err.
func safeResponsePipeline(fn func() responsePipeline) (out responsePipeline) {
	defer func() {
		if recover() != nil {
			out = responsePipeline{internalError: true}
		}
	}()
	return fn()
}

// freshnessConfigFor resolves D11/D24 inputs from the matched rule/defaults.
func freshnessConfigFor(decision requestDecision, defaults Freshness) freshnessConfig {
	ttl := defaults.TTL
	ignore := false
	if decision.rule != nil {
		if decision.rule.TTL != nil {
			ttl = *decision.rule.TTL
		}
		ignore = decision.rule.IgnoreOriginNoCache
	}
	return freshnessConfig{RuleTTL: &ttl, IgnoreOriginNoCache: ignore}
}
