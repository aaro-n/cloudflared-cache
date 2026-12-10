package cache

import (
	"net/http"
	"testing"
)

func candidateFixture() (*requestView, *http.Response, candidateConfig) {
	v := &requestView{
		method: http.MethodGet,
		shapes: map[string]fieldObservation{},
		aeOK:   true,
		aeLen:  20,
	}
	resp := &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{},
		ProtoMajor:    1,
		ContentLength: 10,
		Body:          http.NoBody,
	}
	cfg := candidateConfig{
		MaxObjectSize: 1 << 20,
		VaryNameMax:   64,
		BudgetMax:     int64(maxVariantSize),
	}
	return v, resp, cfg
}

func TestEvaluateCandidate(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(v *requestView, resp *http.Response, cfg *candidateConfig)
		want    candidateState
		reasons candidateReasons
	}{
		{
			name:  "all conditions pass",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {},
			want:  candidateStateCandidate,
		},
		{
			name:    "HEAD is excluded",
			setup:   func(v *requestView, resp *http.Response, cfg *candidateConfig) { v.method = http.MethodHead },
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{Method: 1},
		},
		{
			name:    "Upgrade is excluded",
			setup:   func(v *requestView, resp *http.Response, cfg *candidateConfig) { v.upgrade = true },
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{Upgrade: 1},
		},
		{
			name:    "non-200 status is outside E-003 candidates",
			setup:   func(v *requestView, resp *http.Response, cfg *candidateConfig) { resp.StatusCode = http.StatusNotFound },
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{Status: 1},
		},
		{
			name:    "nil Body is diagnostic only",
			setup:   func(v *requestView, resp *http.Response, cfg *candidateConfig) { resp.Body = nil },
			want:    candidateStateCandidate,
			reasons: candidateReasons{BodyNil: 1},
		},
		{
			name:    "Set-Cookie is excluded",
			setup:   func(v *requestView, resp *http.Response, cfg *candidateConfig) { resp.Header.Set("Set-Cookie", "a=b") },
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{SetCookie: 1},
		},
		{
			name: "Cache-Control no-store is excluded",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {
				resp.Header.Set("Cache-Control", "no-store")
			},
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{CacheControl: 1},
		},
		{
			name: "Cache-Control private is excluded",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {
				resp.Header.Set("Cache-Control", "private")
			},
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{CacheControl: 1},
		},
		{
			name: "Cache-Control parse error is undecidable",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {
				resp.Header.Set("Cache-Control", "no-store=foo")
			},
			want:    candidateStateUndecidable,
			reasons: candidateReasons{CacheControlParse: 1},
		},
		{
			name: "multi-line Cache-Control keeps quoted commas intact",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {
				resp.Header.Add("Cache-Control", `private="a,b"`)
				resp.Header.Add("Cache-Control", "no-store")
			},
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{CacheControl: 1},
		},
		{
			name:    "Vary star is excluded",
			setup:   func(v *requestView, resp *http.Response, cfg *candidateConfig) { resp.Header.Set("Vary", "*") },
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{VaryStar: 1},
		},
		{
			name:    "invalid Vary member is excluded",
			setup:   func(v *requestView, resp *http.Response, cfg *candidateConfig) { resp.Header.Set("Vary", "a/b") },
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{VaryInvalid: 1},
		},
		{
			name:    "Vary budget over is excluded",
			setup:   func(v *requestView, resp *http.Response, cfg *candidateConfig) { v.aeLen = maxVariantSize + 1 },
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{BudgetOver: 1},
		},
		{
			name:    "ContentLength unknown is excluded",
			setup:   func(v *requestView, resp *http.Response, cfg *candidateConfig) { resp.ContentLength = -1 },
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{CLUnknown: 1},
		},
		{
			name:    "ContentLength below -1 is undecidable",
			setup:   func(v *requestView, resp *http.Response, cfg *candidateConfig) { resp.ContentLength = -2 },
			want:    candidateStateUndecidable,
			reasons: candidateReasons{CLInvalid: 1},
		},
		{
			name: "ContentLength over max is excluded",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {
				resp.ContentLength = cfg.MaxObjectSize + 1
			},
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{CLOver: 1},
		},
		{
			name: "ContentLength in range passes",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {
				resp.ContentLength = cfg.MaxObjectSize
			},
			want: candidateStateCandidate,
		},
		{
			name:    "invalid max_object_size makes ContentLength undecidable",
			setup:   func(v *requestView, resp *http.Response, cfg *candidateConfig) { cfg.MaxObjectSize = 0 },
			want:    candidateStateUndecidable,
			reasons: candidateReasons{CLConfig: 1},
		},
		{
			name: "SSE Content-Type is excluded",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {
				resp.Header.Set("Content-Type", "text/event-stream; charset=utf-8")
			},
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{ContentTypeSSE: 1},
		},
		{
			name:  "missing Content-Type is not SSE",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {},
			want:  candidateStateCandidate,
		},
		{
			name: "ordinary Content-Type passes",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {
				resp.Header.Set("Content-Type", "application/json")
			},
			want: candidateStateCandidate,
		},
		{
			name: "invalid Content-Type is undecidable",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {
				resp.Header.Set("Content-Type", "not a media type")
			},
			want:    candidateStateUndecidable,
			reasons: candidateReasons{ContentTypeParse: 1},
		},
		{
			name: "multiple Content-Type values are undecidable",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {
				resp.Header.Add("Content-Type", "text/plain")
				resp.Header.Add("Content-Type", "text/html")
			},
			want:    candidateStateUndecidable,
			reasons: candidateReasons{ContentTypeMulti: 1},
		},
		{
			name:    "Trailer present is excluded",
			setup:   func(v *requestView, resp *http.Response, cfg *candidateConfig) { resp.Trailer = http.Header{"X": nil} },
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{TrailerPresent: 1},
		},
		{
			name: "Trailer unknown is undecidable",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {
				resp.TransferEncoding = []string{"chunked"}
			},
			want:    candidateStateUndecidable,
			reasons: candidateReasons{TrailerUnknown: 1},
		},
		{
			name:  "Trailer absent passes",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {},
			want:  candidateStateCandidate,
		},
		{
			name: "definite exclusion wins over undecidable and both are counted",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {
				resp.Header.Set("Set-Cookie", "a=b")
				resp.TransferEncoding = []string{"chunked"}
			},
			want:    candidateStateNonCandidate,
			reasons: candidateReasons{SetCookie: 1, TrailerUnknown: 1},
		},
		{
			name: "multiple definite exclusions are all counted",
			setup: func(v *requestView, resp *http.Response, cfg *candidateConfig) {
				resp.Header.Set("Set-Cookie", "a=b")
				resp.Header.Set("Cache-Control", "no-store")
				resp.ContentLength = -1
				resp.Trailer = http.Header{"X": nil}
			},
			want: candidateStateNonCandidate,
			reasons: candidateReasons{
				SetCookie: 1, CacheControl: 1, CLUnknown: 1, TrailerPresent: 1,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, resp, cfg := candidateFixture()
			tc.setup(v, resp, &cfg)
			got := evaluateCandidate(v, resp, cfg)
			if got.State != tc.want {
				t.Fatalf("state = %v, want %v (reasons %+v)", got.State, tc.want, got.Reasons)
			}
			if got.Reasons != tc.reasons {
				t.Fatalf("reasons = %+v, want %+v", got.Reasons, tc.reasons)
			}
		})
	}
}
