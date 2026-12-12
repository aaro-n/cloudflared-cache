package cache

import (
	"net/http"
	"testing"
	"time"
)

var (
	pipelineT0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	pipelineT1 = pipelineT0.Add(2 * time.Second)
	pipelineT2 = pipelineT1.Add(8 * time.Second)
)

func pipelineTestRequestDecision(t *testing.T) (*http.Request, requestDecision) {
	t.Helper()
	req := variantRequest(t, []string{"gzip"}, map[string][]string{"Accept-Language": {"en"}})
	return req, variantEligibleDecision(t, req)
}

func pipelineTestResponse(body *trackingBody, mutate func(*http.Response)) *http.Response {
	if body == nil {
		body = &trackingBody{data: "0123456789"}
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Date":           {pipelineT1.Format(http.TimeFormat)},
			"Cache-Control":  {"max-age=60"},
			"Vary":           {"Accept-Encoding"},
			"Content-Type":   {"text/html"},
			"Content-Length": {"10"},
		},
		ContentLength: 10,
		ProtoMajor:    1,
		ProtoMinor:    1,
		Body:          body,
	}
	if mutate != nil {
		mutate(resp)
	}
	return resp
}

func TestEvaluateResponsePipelineComposition(t *testing.T) {
	req, decision := pipelineTestRequestDecision(t)
	body := &trackingBody{data: "0123456789"}
	resp := pipelineTestResponse(body, nil)
	ttl := time.Minute

	got := evaluateResponsePipeline(
		req,
		decision,
		resp,
		freshnessInput{RequestTime: pipelineT0, ResponseTime: pipelineT1, Now: pipelineT2},
		responseAdmissionConfig{MaxObjectSize: 1024},
		freshnessConfig{RuleTTL: &ttl},
	)

	if !got.variant.computed {
		t.Fatalf("variant not computed: %s", got.variant.reason)
	}
	if !got.admission.candidate() {
		t.Fatalf("admission=%v reason=%s", got.admission.admission, got.admission.reason)
	}
	if got.freshness.state != freshnessFresh {
		t.Fatalf("freshness=%v reason=%s", got.freshness.state, got.freshness.reason)
	}
	if !got.snapshot.ready() {
		t.Fatalf("snapshot state=%v reason=%s", got.snapshot.state, got.snapshot.reason)
	}
	if !got.cacheCandidate() {
		t.Fatal("expected a storage candidate")
	}
	if body.reads != 0 || body.closes != 0 {
		t.Fatalf("pipeline consumed the body: reads=%d closes=%d", body.reads, body.closes)
	}
	if resp.Header.Get("Date") != pipelineT1.Format(http.TimeFormat) {
		t.Fatal("pipeline mutated the response header")
	}
}

func TestEvaluateResponsePipelineRejections(t *testing.T) {
	req, decision := pipelineTestRequestDecision(t)
	ttl := time.Minute
	in := freshnessInput{RequestTime: pipelineT0, ResponseTime: pipelineT1, Now: pipelineT2}

	tests := []struct {
		name                string
		mutate              func(*http.Response)
		wantCandidate       bool
		wantAdmission       responseAdmission
		wantVariantComputed bool
	}{
		{
			name: "set-cookie",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Set-Cookie", "a=b")
			},
			wantAdmission:       responseNotAdmissible,
			wantVariantComputed: true,
		},
		{
			name: "content-encoding",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Content-Encoding", "gzip")
			},
			wantAdmission:       responseUndecidable,
			wantVariantComputed: true,
		},
		{
			name: "vary star",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Vary", "*")
			},
			wantAdmission: responseNotAdmissible,
		},
		{
			name: "trailer declared",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Trailer", "X-Checksum")
			},
			wantAdmission:       responseNotAdmissible,
			wantVariantComputed: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := evaluateResponsePipeline(
				req,
				decision,
				pipelineTestResponse(nil, tc.mutate),
				in,
				responseAdmissionConfig{MaxObjectSize: 1024},
				freshnessConfig{RuleTTL: &ttl},
			)
			if got.cacheCandidate() != tc.wantCandidate {
				t.Fatalf("cacheCandidate=%v want %v", got.cacheCandidate(), tc.wantCandidate)
			}
			if got.admission.admission != tc.wantAdmission {
				t.Fatalf("admission=%v want %v", got.admission.admission, tc.wantAdmission)
			}
			if got.variant.computed != tc.wantVariantComputed {
				t.Fatalf("variant computed=%v want %v", got.variant.computed, tc.wantVariantComputed)
			}
			if got.snapshot.ready() {
				t.Fatal("rejected response produced a ready snapshot")
			}
		})
	}
}

func TestEvaluateResponsePipelineCandidateSemantics(t *testing.T) {
	req, decision := pipelineTestRequestDecision(t)
	ttl := time.Minute
	in := freshnessInput{RequestTime: pipelineT0, ResponseTime: pipelineT1, Now: pipelineT2}

	tests := []struct {
		name             string
		cacheControl     string
		wantFreshness    freshnessState
		wantRevalidate   bool
		wantStaleAllowed bool
	}{
		{
			name:             "stale max-age zero",
			cacheControl:     "max-age=0",
			wantFreshness:    freshnessStale,
			wantStaleAllowed: true,
		},
		{
			name:           "no-cache requires validation",
			cacheControl:   "no-cache, max-age=60",
			wantFreshness:  freshnessFresh,
			wantRevalidate: true,
		},
		{
			name:             "stale must-revalidate",
			cacheControl:     "must-revalidate, max-age=0",
			wantFreshness:    freshnessStale,
			wantStaleAllowed: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := evaluateResponsePipeline(
				req,
				decision,
				pipelineTestResponse(nil, func(resp *http.Response) {
					resp.Header.Set("Cache-Control", tc.cacheControl)
				}),
				in,
				responseAdmissionConfig{MaxObjectSize: 1024},
				freshnessConfig{RuleTTL: &ttl},
			)
			if !got.cacheCandidate() {
				t.Fatalf("expected storage candidate: admission=%v freshness=%v snapshot=%v",
					got.admission.admission, got.freshness.state, got.snapshot.state)
			}
			if got.freshness.state != tc.wantFreshness {
				t.Fatalf("freshness=%v want %v", got.freshness.state, tc.wantFreshness)
			}
			if got.freshness.revalidate != tc.wantRevalidate {
				t.Fatalf("revalidate=%v want %v", got.freshness.revalidate, tc.wantRevalidate)
			}
			if got.freshness.staleAllowed != tc.wantStaleAllowed {
				t.Fatalf("staleAllowed=%v want %v", got.freshness.staleAllowed, tc.wantStaleAllowed)
			}
		})
	}
}

func TestEvaluateResponsePipelineInvalidInput(t *testing.T) {
	req, decision := pipelineTestRequestDecision(t)
	resp := pipelineTestResponse(nil, nil)
	in := freshnessInput{RequestTime: pipelineT0, ResponseTime: pipelineT1, Now: pipelineT2}
	ttl := time.Minute
	cfg := responseAdmissionConfig{MaxObjectSize: 1024}
	fresh := freshnessConfig{RuleTTL: &ttl}

	for _, tc := range []struct {
		name     string
		req      *http.Request
		decision requestDecision
		resp     *http.Response
	}{
		{name: "nil request", req: nil, decision: decision, resp: resp},
		{name: "nil response", req: req, decision: decision, resp: nil},
		{name: "not eligible", req: req, decision: requestDecision{}, resp: resp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := evaluateResponsePipeline(tc.req, tc.decision, tc.resp, in, cfg, fresh)
			if got.cacheCandidate() || got.variant.computed || got.admission.candidate() || got.snapshot.ready() {
				t.Fatalf("invalid input produced a result: %+v", got)
			}
		})
	}
}

func TestEvaluateResponsePipelineZeroTimes(t *testing.T) {
	req, decision := pipelineTestRequestDecision(t)
	ttl := time.Minute
	got := evaluateResponsePipeline(
		req,
		decision,
		pipelineTestResponse(nil, nil),
		freshnessInput{},
		responseAdmissionConfig{MaxObjectSize: 1024},
		freshnessConfig{RuleTTL: &ttl},
	)
	if got.cacheCandidate() {
		t.Fatal("zero times must not produce a candidate")
	}
	if !got.variant.computed || !got.admission.candidate() {
		t.Fatalf("variant/admission should still be computed: variant=%v admission=%v", got.variant.computed, got.admission.admission)
	}
	if got.freshness.state != freshnessUndecidable || got.snapshot.ready() {
		t.Fatalf("freshness=%v snapshot=%v, want undecidable/not-ready", got.freshness.state, got.snapshot.state)
	}
}

func TestSafeResponsePipelineRecovers(t *testing.T) {
	got := safeResponsePipeline(func() responsePipeline {
		panic("boom")
	})
	if !got.internalError || got.cacheCandidate() {
		t.Fatalf("panic was not fail-closed: %+v", got)
	}

	got = safeResponsePipeline(func() responsePipeline {
		return responsePipeline{}
	})
	if got.internalError || got.cacheCandidate() {
		t.Fatalf("normal closure returned %+v", got)
	}
}

func TestFreshnessConfigFor(t *testing.T) {
	ruleTTL := 5 * time.Minute
	rule := &Rule{TTL: &ruleTTL, IgnoreOriginNoCache: true}
	got := freshnessConfigFor(requestDecision{rule: rule}, Freshness{TTL: time.Hour})
	if got.RuleTTL == nil || *got.RuleTTL != ruleTTL || !got.IgnoreOriginNoCache {
		t.Fatalf("rule config=%+v", got)
	}

	got = freshnessConfigFor(requestDecision{rule: &Rule{}}, Freshness{TTL: time.Hour})
	if got.RuleTTL == nil || *got.RuleTTL != time.Hour || got.IgnoreOriginNoCache {
		t.Fatalf("default config=%+v", got)
	}

	got = freshnessConfigFor(requestDecision{}, Freshness{TTL: time.Hour})
	if got.RuleTTL == nil || *got.RuleTTL != time.Hour || got.IgnoreOriginNoCache {
		t.Fatalf("nil rule config=%+v", got)
	}
}
