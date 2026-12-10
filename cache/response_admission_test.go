package cache

import (
	"net/http"
	"reflect"
	"testing"
)

func admissionRequest(t *testing.T) *http.Request {
	t.Helper()
	return variantRequest(t, []string{"gzip"}, nil)
}

func admissionResponse(status int, contentLength int64, mutate func(*http.Response)) *http.Response {
	resp := &http.Response{
		StatusCode:    status,
		Header:        make(http.Header),
		ContentLength: contentLength,
		ProtoMajor:    1,
		Body:          http.NoBody,
	}
	if mutate != nil {
		mutate(resp)
	}
	return resp
}

func TestEvaluateResponseAdmission(t *testing.T) {
	const maxObjectSize = 1024
	ptr := func(v int64) *int64 { return &v }

	tests := []struct {
		name string

		reqMutate func(*http.Request)
		bypass    bool
		resp      *http.Response
		cfg       *responseAdmissionConfig

		wantAdmission      responseAdmission
		wantReason         responseReason
		wantRevalidate     bool
		wantTrailerPending bool
		wantVaryNames      []string
		wantMaxAge         *int64
		wantSMaxAge        *int64
	}{
		{name: "200", resp: admissionResponse(200, 10, nil), wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible},
		{name: "203", resp: admissionResponse(203, 10, nil), wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible},
		{name: "204", resp: admissionResponse(204, 0, nil), wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible},
		{name: "206", resp: admissionResponse(206, 10, nil), wantAdmission: responseNotAdmissible, wantReason: responseReasonStatus},
		{name: "301", resp: admissionResponse(301, 10, nil), wantAdmission: responseNotAdmissible, wantReason: responseReasonStatus},
		{name: "302", resp: admissionResponse(302, 10, nil), wantAdmission: responseNotAdmissible, wantReason: responseReasonStatus},
		{name: "308", resp: admissionResponse(308, 10, nil), wantAdmission: responseNotAdmissible, wantReason: responseReasonStatus},
		{name: "404", resp: admissionResponse(404, 10, nil), wantAdmission: responseNotAdmissible, wantReason: responseReasonStatus},
		{name: "410", resp: admissionResponse(410, 10, nil), wantAdmission: responseNotAdmissible, wantReason: responseReasonStatus},
		{name: "500", resp: admissionResponse(500, 10, nil), wantAdmission: responseNotAdmissible, wantReason: responseReasonStatus},
		{name: "503", resp: admissionResponse(503, 10, nil), wantAdmission: responseNotAdmissible, wantReason: responseReasonStatus},
		{name: "101", resp: admissionResponse(101, 0, nil), wantAdmission: responseNotAdmissible, wantReason: responseReasonStatus},
		{
			name: "set-cookie",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Set-Cookie", "a=b")
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonSetCookie,
		},
		{
			name: "empty set-cookie still rejects",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header["Set-Cookie"] = []string{""}
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonSetCookie,
		},
		{
			name: "no-store",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "no-store")
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonNoStore,
		},
		{
			name: "private",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "private")
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonPrivate,
		},
		{
			name: "qualified private",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", `private="f"`)
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonPrivate,
		},
		{
			name: "public does not override private",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "public, private")
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonPrivate,
		},
		{
			name: "public",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "public")
			}),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible,
		},
		{
			name: "no-cache stores but revalidates",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "no-cache")
			}),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible, wantRevalidate: true,
		},
		{
			name: "qualified no-cache stores but revalidates",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", `no-cache="set-cookie"`)
			}),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible, wantRevalidate: true,
		},
		{
			name: "no-store wins over no-cache",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "no-store, no-cache")
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonNoStore,
		},
		{
			name: "max-age",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "max-age=60")
			}),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible, wantMaxAge: ptr(60),
		},
		{
			name: "multiple cache-control field lines",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header["Cache-Control"] = []string{"public", "max-age=60"}
			}),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible, wantMaxAge: ptr(60),
		},
		{
			name: "quoted comma private",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", `private="a,b"`)
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonPrivate,
		},
		{
			name: "escaped quote private",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", `private="a\"b"`)
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonPrivate,
		},
		{
			name: "unterminated cache-control quote",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", `private="abc`)
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonCacheControlInvalid,
		},
		{
			name: "empty cache-control directive",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", ",")
			}),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible,
		},
		{
			name: "s-maxage",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "s-maxage=30")
			}),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible, wantSMaxAge: ptr(30),
		},
		{
			name: "validators",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "must-revalidate, proxy-revalidate, immutable")
			}),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible,
		},
		{
			name: "unknown valid directive ignored",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "stale-while-revalidate=60")
			}),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible,
		},
		{
			name: "invalid cache-control",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "max-age=abc")
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonCacheControlInvalid,
		},
		{
			name: "conflicting cache-control",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "max-age=60, max-age=61")
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonCacheControlInvalid,
		},
		{name: "conflicting cache-control across field lines",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header["Cache-Control"] = []string{"max-age=60", "max-age=61"}
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonCacheControlInvalid,
		},
		{name: "unknown directive does not mask private",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "stale-while-revalidate=60, private")
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonPrivate,
		},
		{name: "public does not override no-store",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Cache-Control", "public, no-store")
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonNoStore,
		},
		{
			name: "vary star",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Vary", "*")
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonVaryStar,
		},
		{
			name: "vary invalid",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Vary", "a/b")
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonVaryInvalid,
		},
		{
			name: "vary names retained",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Vary", "Accept-Language")
			}),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible,
			wantVaryNames: []string{"accept-language"},
		},
		{
			name: "content-encoding empty",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header["Content-Encoding"] = []string{""}
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonContentEncodingEmpty,
		},
		{
			name: "content-encoding identity",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Content-Encoding", "identity")
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonContentEncoding,
		},
		{
			name: "content-encoding gzip",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Content-Encoding", "gzip")
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonContentEncoding,
		},
		{
			name: "content-encoding multi-line",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header["Content-Encoding"] = []string{"gzip", "br"}
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonContentEncoding,
		},
		{name: "content-encoding whitespace-only",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header["Content-Encoding"] = []string{"  "}
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonContentEncodingEmpty,
		},
		{name: "content-encoding empty then value",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header["Content-Encoding"] = []string{"", "gzip"}
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonContentEncoding,
		},
		{
			name:          "content-length unknown",
			resp:          admissionResponse(200, -1, nil),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonContentLengthUnknown,
		},
		{
			name:          "content-length invalid",
			resp:          admissionResponse(200, -2, nil),
			wantAdmission: responseUndecidable, wantReason: responseReasonContentLengthInvalid,
		},
		{
			name:          "content-length over",
			resp:          admissionResponse(200, maxObjectSize+1, nil),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonContentLengthOver,
		},
		{name: "invalid max object size config",
			cfg:           &responseAdmissionConfig{MaxObjectSize: 0},
			resp:          admissionResponse(200, 10, nil),
			wantAdmission: responseUndecidable, wantReason: responseReasonContentLengthInvalid,
		},
		{name: "204 ignores invalid max object size config",
			cfg:           &responseAdmissionConfig{MaxObjectSize: 0},
			resp:          admissionResponse(204, 0, nil),
			wantAdmission: responseUndecidable, wantReason: responseReasonContentLengthInvalid,
		},
		{
			name:          "content-length exact limit",
			resp:          admissionResponse(200, maxObjectSize, nil),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible,
		},
		{
			name:          "204 unknown length",
			resp:          admissionResponse(204, -1, nil),
			wantAdmission: responseUndecidable, wantReason: responseReasonContentLengthUnknown,
		},
		{
			name:          "204 non-zero length",
			resp:          admissionResponse(204, 1, nil),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonContentLength204,
		},
		{
			name: "sse",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Content-Type", "text/event-stream")
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonContentTypeSSE,
		},
		{
			name: "invalid content type",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Content-Type", "text/")
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonContentTypeInvalid,
		},
		{
			name: "multiple content type",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header["Content-Type"] = []string{"text/html", "text/plain"}
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonContentTypeMulti,
		},
		{
			name: "normal content type",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Content-Type", "text/html; charset=utf-8")
			}),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible,
		},
		{
			name: "trailer declared",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header.Set("Trailer", "X-Checksum")
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonTrailerDeclared,
		},
		{name: "trailer declared empty value",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Header["Trailer"] = []string{""}
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonTrailerDeclared,
		},
		{
			name: "trailer present",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Trailer = http.Header{"X-Checksum": {"abc"}}
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonTrailerPresent,
		},
		{
			name: "trailer empty non-nil",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.Trailer = make(http.Header)
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonTrailerPresent,
		},
		{
			name: "http2 trailer unknown becomes pending",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.ProtoMajor = 2
			}),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible, wantTrailerPending: true,
		},
		{name: "http2 trailer empty non-nil",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.ProtoMajor = 2
				resp.Trailer = make(http.Header)
			}),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonTrailerPresent,
		},
		{
			name:          "http1 no trailer",
			resp:          admissionResponse(200, 10, nil),
			wantAdmission: responseAdmissible, wantReason: responseReasonAdmissible,
		},
		{
			name: "http1 chunked trailer unknown",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.TransferEncoding = []string{"chunked"}
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonTrailerUnknown,
		},
		{
			name: "other protocol trailer unknown",
			resp: admissionResponse(200, 10, func(resp *http.Response) {
				resp.ProtoMajor = 0
			}),
			wantAdmission: responseUndecidable, wantReason: responseReasonTrailerUnknown,
		},
		{
			name:          "head does not write",
			reqMutate:     func(req *http.Request) { req.Method = http.MethodHead },
			resp:          admissionResponse(200, 10, nil),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonHeadRequest,
		},
		{
			name:          "bypass request",
			bypass:        true,
			resp:          admissionResponse(200, 10, nil),
			wantAdmission: responseNotAdmissible, wantReason: responseReasonRequestBypass,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := admissionRequest(t)
			if tc.reqMutate != nil {
				tc.reqMutate(req)
			}
			var decision requestDecision
			if tc.bypass {
				req.Header.Set("Authorization", "Bearer secret")
				decision = variantEligibleDecisionOrBypass(t, req)
			} else {
				decision = variantEligibleDecision(t, req)
			}

			cfg := responseAdmissionConfig{MaxObjectSize: maxObjectSize}
			if tc.cfg != nil {
				cfg = *tc.cfg
			}
			got := evaluateResponseAdmission(req, decision, tc.resp, cfg)
			if got.admission != tc.wantAdmission || got.reason != tc.wantReason {
				t.Fatalf("admission=%v reason=%s, want %v/%s", got.admission, got.reason, tc.wantAdmission, tc.wantReason)
			}
			if got.revalidate != tc.wantRevalidate {
				t.Fatalf("revalidate=%v want %v", got.revalidate, tc.wantRevalidate)
			}
			if got.trailerPending != tc.wantTrailerPending {
				t.Fatalf("trailerPending=%v want %v", got.trailerPending, tc.wantTrailerPending)
			}
			if !reflect.DeepEqual(got.varyNames, tc.wantVaryNames) {
				t.Fatalf("varyNames=%v want %v", got.varyNames, tc.wantVaryNames)
			}
			if !equalInt64Ptr(got.cacheControl.MaxAge, tc.wantMaxAge) {
				t.Fatalf("max-age=%v want %v", got.cacheControl.MaxAge, tc.wantMaxAge)
			}
			if !equalInt64Ptr(got.cacheControl.SMaxAge, tc.wantSMaxAge) {
				t.Fatalf("s-maxage=%v want %v", got.cacheControl.SMaxAge, tc.wantSMaxAge)
			}
		})
	}
}

func variantEligibleDecisionOrBypass(t *testing.T, req *http.Request) requestDecision {
	t.Helper()
	eng := newTestEngine(t, enabledTestConfig(Rule{
		Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true,
	}))
	decision := eng.evaluateRequest(req)
	if decision.eligible {
		t.Fatal("expected a bypass request")
	}
	return decision
}

func equalInt64Ptr(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func TestResponseDecisionZeroValueFailsClosed(t *testing.T) {
	var decision responseDecision
	if decision.candidate() {
		t.Fatal("zero-value responseDecision must not be a candidate")
	}
	if decision.admission != responseUndecidable {
		t.Fatalf("zero-value admission = %v, want undecidable", decision.admission)
	}
}

func TestEvaluateResponseAdmissionInvalidInput(t *testing.T) {
	req := admissionRequest(t)
	decision := variantEligibleDecision(t, req)
	if got := evaluateResponseAdmission(nil, decision, admissionResponse(200, 10, nil), responseAdmissionConfig{MaxObjectSize: 1024}); got.admission != responseUndecidable || got.reason != responseReasonInvalidInput {
		t.Fatalf("nil request: admission=%v reason=%s", got.admission, got.reason)
	}
	if got := evaluateResponseAdmission(req, decision, nil, responseAdmissionConfig{MaxObjectSize: 1024}); got.admission != responseUndecidable || got.reason != responseReasonInvalidInput {
		t.Fatalf("nil response: admission=%v reason=%s", got.admission, got.reason)
	}
}

func TestEvaluateResponseAdmissionDoesNotMutateOrConsume(t *testing.T) {
	body := &trackingBody{data: "payload"}
	req := admissionRequest(t)
	decision := variantEligibleDecision(t, req)
	resp := &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Vary": {"Accept-Language"}, "Content-Type": {"text/html"}},
		ContentLength: 7,
		ProtoMajor:    1,
		Body:          body,
	}
	beforeHeaders := resp.Header.Clone()
	beforeStatus := resp.StatusCode
	beforeBody := resp.Body
	beforeLength := resp.ContentLength
	beforeTrailer := resp.Trailer
	beforeTransfer := resp.TransferEncoding
	beforeProto := resp.ProtoMajor
	beforeReqHeaders := req.Header.Clone()
	beforeMethod := req.Method

	got := evaluateResponseAdmission(req, decision, resp, responseAdmissionConfig{MaxObjectSize: 1024})
	if !got.candidate() {
		t.Fatalf("response should be admissible: %s", got.reason)
	}
	if !reflect.DeepEqual(resp.Header, beforeHeaders) || resp.StatusCode != beforeStatus || resp.Body != beforeBody ||
		resp.ContentLength != beforeLength || !reflect.DeepEqual(resp.Trailer, beforeTrailer) ||
		!reflect.DeepEqual(resp.TransferEncoding, beforeTransfer) || resp.ProtoMajor != beforeProto {
		t.Fatal("response admission mutated the response")
	}
	if !reflect.DeepEqual(req.Header, beforeReqHeaders) || req.Method != beforeMethod {
		t.Fatal("response admission mutated the request")
	}
	if body.reads != 0 || body.closes != 0 {
		t.Fatalf("response admission consumed the body: reads=%d closes=%d", body.reads, body.closes)
	}
}
