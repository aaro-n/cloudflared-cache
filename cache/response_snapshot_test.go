package cache

import (
	"net/http"
	"reflect"
	"testing"
	"time"
)

func snapshotTestAdmission() responseDecision {
	return responseDecision{admission: responseAdmissible, reason: responseReasonAdmissible}
}

func snapshotTestFreshness() freshnessDecision {
	return freshnessDecision{
		state:        freshnessFresh,
		reason:       freshnessReasonFresh,
		lifetime:     60 * time.Second,
		currentAge:   time.Second,
		ageSeconds:   7,
		source:       freshnessSourceMaxAge,
		dateMissing:  true,
		revalidate:   false,
		staleAllowed: true,
		immutable:    false,
	}
}

func snapshotTestResponse(mutate func(*http.Response)) *http.Response {
	resp := &http.Response{
		StatusCode:    http.StatusOK,
		Header:        make(http.Header),
		ContentLength: 10,
		ProtoMajor:    1,
		ProtoMinor:    1,
		Body:          http.NoBody,
	}
	if mutate != nil {
		mutate(resp)
	}
	return resp
}

func TestBuildResponseSnapshotReady(t *testing.T) {
	fresh := snapshotTestFreshness()
	resp := snapshotTestResponse(func(resp *http.Response) {
		resp.Header = http.Header{
			"Connection":       {"X-Hop"},
			"X-Hop":            {"1"},
			"Age":              {"30"},
			"Content-Length":   {"10"},
			"Cache-Control":    {"max-age=60"},
			"Vary":             {"Accept-Language"},
			"Date":             {"Thu, 10 Dec 2026 12:00:01 GMT"},
			"Expires":          {"Thu, 10 Dec 2026 12:01:01 GMT"},
			"Etag":             {`"abc"`},
			"Last-Modified":    {"Thu, 10 Dec 2026 11:00:00 GMT"},
			"Content-Type":     {"text/html"},
			"Content-Location": {"/a"},
			"X-Custom":         {"v"},
		}
	})

	got := buildResponseSnapshot(snapshotTestAdmission(), fresh, resp)
	if got.state != snapshotReady || got.reason != snapshotReasonReady {
		t.Fatalf("state=%v reason=%s", got.state, got.reason)
	}
	if got.statusCode != http.StatusOK || got.bodyLength != 10 || got.trailerPending {
		t.Fatalf("status=%d bodyLength=%d pending=%v", got.statusCode, got.bodyLength, got.trailerPending)
	}
	if !reflect.DeepEqual(got.freshness, fresh) {
		t.Fatalf("freshness=%+v want %+v", got.freshness, fresh)
	}
	for _, name := range []string{"Connection", "X-Hop", "Age", "Content-Length", "Trailer", "Transfer-Encoding"} {
		if headerHasKey(got.header, name) {
			t.Fatalf("%s should be absent from the snapshot", name)
		}
	}
	for _, name := range []string{"Cache-Control", "Vary", "Date", "Expires", "Etag", "Last-Modified", "Content-Type", "Content-Location", "X-Custom"} {
		if !headerHasKey(got.header, name) {
			t.Fatalf("%s should be present in the snapshot", name)
		}
	}
	if got.header.Get("Etag") != `"abc"` {
		t.Fatalf("etag=%q", got.header.Get("Etag"))
	}
	if resp.Header.Get("Age") != "30" || resp.Header.Get("Content-Length") != "10" || resp.Header.Get("Connection") != "X-Hop" {
		t.Fatal("snapshot build mutated the source response header")
	}
}

func TestBuildResponseSnapshotTrailer(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*http.Response)

		wantState   snapshotState
		wantReason  snapshotReason
		wantPending bool
	}{
		{
			name: "trailer declaration",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Trailer", "X-Checksum")
			},
			wantState: snapshotNotAdmissible, wantReason: snapshotReasonTrailerDeclared,
		},
		{
			name: "trailer actual entries",
			mutate: func(resp *http.Response) {
				resp.Trailer = http.Header{"X-Checksum": {"abc"}}
			},
			wantState: snapshotNotAdmissible, wantReason: snapshotReasonTrailerPresent,
		},
		{
			name: "http2 empty non-nil trailer is pending",
			mutate: func(resp *http.Response) {
				resp.ProtoMajor = 2
				resp.ProtoMinor = 0
				resp.Trailer = make(http.Header)
			},
			wantState: snapshotReady, wantReason: snapshotReasonReady, wantPending: true,
		},
		{
			name: "http2 nil trailer is pending",
			mutate: func(resp *http.Response) {
				resp.ProtoMajor = 2
				resp.ProtoMinor = 0
			},
			wantState: snapshotReady, wantReason: snapshotReasonReady, wantPending: true,
		},
		{
			name: "http1 empty non-nil trailer is absent",
			mutate: func(resp *http.Response) {
				resp.Trailer = make(http.Header)
			},
			wantState: snapshotReady, wantReason: snapshotReasonReady, wantPending: false,
		},
		{
			name: "http1 chunked is rejected by framing",
			mutate: func(resp *http.Response) {
				resp.TransferEncoding = []string{"chunked"}
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonTransferEncoding,
		},
		{
			name: "http1 transfer-encoding header only is rejected",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Transfer-Encoding", "chunked")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonTransferEncoding,
		},
		{
			name: "http3 empty non-nil trailer is unknown",
			mutate: func(resp *http.Response) {
				resp.ProtoMajor = 3
				resp.ProtoMinor = 0
				resp.Trailer = make(http.Header)
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonTrailerUnknown,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildResponseSnapshot(snapshotTestAdmission(), snapshotTestFreshness(), snapshotTestResponse(tc.mutate))
			if got.state != tc.wantState || got.reason != tc.wantReason || got.trailerPending != tc.wantPending {
				t.Fatalf("state=%v reason=%s pending=%v, want %v/%s/%v",
					got.state, got.reason, got.trailerPending, tc.wantState, tc.wantReason, tc.wantPending)
			}
		})
	}
}

func TestBuildResponseSnapshotFraming(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*http.Response)

		wantState  snapshotState
		wantReason snapshotReason
	}{
		{
			name: "transfer encoding field",
			mutate: func(resp *http.Response) {
				resp.TransferEncoding = []string{"chunked"}
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonTransferEncoding,
		},
		{
			name: "transfer encoding header only",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Transfer-Encoding", "chunked")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonTransferEncoding,
		},
		{
			name: "http2 connection header",
			mutate: func(resp *http.Response) {
				resp.ProtoMajor = 2
				resp.Header.Set("Connection", "keep-alive")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonProtocolHeader,
		},
		{
			name: "http2 keep-alive header",
			mutate: func(resp *http.Response) {
				resp.ProtoMajor = 2
				resp.Header.Set("Keep-Alive", "timeout=5")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonProtocolHeader,
		},
		{
			name: "http2 upgrade header",
			mutate: func(resp *http.Response) {
				resp.ProtoMajor = 2
				resp.Header.Set("Upgrade", "h2c")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonProtocolHeader,
		},
		{
			name: "http2 proxy-connection header",
			mutate: func(resp *http.Response) {
				resp.ProtoMajor = 2
				resp.Header.Set("Proxy-Connection", "keep-alive")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonProtocolHeader,
		},
		{
			name: "http1 connection header is filtered",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Connection", "keep-alive")
			},
			wantState: snapshotReady, wantReason: snapshotReasonReady,
		},
		{
			name: "unknown protocol",
			mutate: func(resp *http.Response) {
				resp.ProtoMajor = 0
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonProtocolUnknown,
		},
		{
			name: "unsupported protocol",
			mutate: func(resp *http.Response) {
				resp.ProtoMajor = 4
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonProtocolUnknown,
		},
		{
			name: "invalid content-length header",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Content-Length", "abc")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonContentLengthInvalid,
		},
		{
			name: "empty content-length value",
			mutate: func(resp *http.Response) {
				resp.Header["Content-Length"] = []string{""}
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonContentLengthInvalid,
		},
		{
			name: "empty content-length list member",
			mutate: func(resp *http.Response) {
				resp.Header["Content-Length"] = []string{"10,,"}
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonContentLengthInvalid,
		},
		{
			name: "overflowing content-length value",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Content-Length", "99999999999999999999")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonContentLengthInvalid,
		},
		{
			name: "invalid connection token",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Connection", "X Foo")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonConnectionInvalid,
		},
		{
			name: "connection removes protected field",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Connection", "Cache-Control")
				resp.Header.Set("Cache-Control", "max-age=60")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonSemanticFieldRemoved,
		},
		{
			name: "conflicting content-length headers",
			mutate: func(resp *http.Response) {
				resp.Header["Content-Length"] = []string{"10", "11"}
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonContentLengthInvalid,
		},
		{
			name: "content-length header mismatch",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Content-Length", "11")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonContentLengthMismatch,
		},
		{
			name: "content-length header match",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Content-Length", "10")
			},
			wantState: snapshotReady, wantReason: snapshotReasonReady,
		},
		{
			name: "204 valid",
			mutate: func(resp *http.Response) {
				resp.StatusCode = http.StatusNoContent
				resp.ContentLength = 0
				resp.Header.Set("Content-Length", "0")
			},
			wantState: snapshotReady, wantReason: snapshotReasonReady,
		},
		{
			name: "204 with non-zero length",
			mutate: func(resp *http.Response) {
				resp.StatusCode = http.StatusNoContent
				resp.ContentLength = 1
				resp.Header.Set("Content-Length", "1")
			},
			wantState: snapshotNotAdmissible, wantReason: snapshotReasonContentLength204,
		},
		{
			name: "unknown length",
			mutate: func(resp *http.Response) {
				resp.ContentLength = -1
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonContentLengthUnknown,
		},
		{
			name: "missing body",
			mutate: func(resp *http.Response) {
				resp.Body = nil
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonBodyMissing,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildResponseSnapshot(snapshotTestAdmission(), snapshotTestFreshness(), snapshotTestResponse(tc.mutate))
			if got.state != tc.wantState || got.reason != tc.wantReason {
				t.Fatalf("state=%v reason=%s, want %v/%s", got.state, got.reason, tc.wantState, tc.wantReason)
			}
			if got.state == snapshotReady {
				if tc.name == "204 valid" && got.bodyLength != 0 {
					t.Fatalf("204 bodyLength=%d", got.bodyLength)
				}
				if headerHasKey(got.header, "Content-Length") {
					t.Fatal("snapshot kept Content-Length")
				}
			}
		})
	}
}

func TestBuildResponseSnapshotSafety(t *testing.T) {
	nonCandidate := responseDecision{admission: responseNotAdmissible, reason: responseReasonStatus}
	headCandidate := responseDecision{admission: responseNotAdmissible, reason: responseReasonHeadRequest}
	undecidableFreshness := freshnessDecision{state: freshnessUndecidable, reason: freshnessReasonDateInvalid}

	tests := []struct {
		name       string
		admission  responseDecision
		freshness  freshnessDecision
		mutate     func(*http.Response)
		wantState  snapshotState
		wantReason snapshotReason
	}{
		{
			name: "set-cookie",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Set-Cookie", "a=b")
			},
			wantState: snapshotNotAdmissible, wantReason: snapshotReasonSetCookie,
		},
		{
			name: "empty set-cookie",
			mutate: func(resp *http.Response) {
				resp.Header["Set-Cookie"] = []string{""}
			},
			wantState: snapshotNotAdmissible, wantReason: snapshotReasonSetCookie,
		},
		{
			name: "set-cookie cannot be hidden by connection",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Connection", "Set-Cookie")
				resp.Header.Set("Set-Cookie", "a=b")
			},
			wantState: snapshotNotAdmissible, wantReason: snapshotReasonSetCookie,
		},
		{
			name: "content-encoding gzip",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Content-Encoding", "gzip")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonContentEncoding,
		},
		{
			name: "content-encoding identity",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Content-Encoding", "identity")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonContentEncoding,
		},
		{
			name: "empty content-encoding",
			mutate: func(resp *http.Response) {
				resp.Header["Content-Encoding"] = []string{""}
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonContentEncoding,
		},
		{
			name: "content-encoding cannot be hidden by connection",
			mutate: func(resp *http.Response) {
				resp.Header.Set("Connection", "Content-Encoding")
				resp.Header.Set("Content-Encoding", "gzip")
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonContentEncoding,
		},
		{
			name: "uncompressed",
			mutate: func(resp *http.Response) {
				resp.Uncompressed = true
			},
			wantState: snapshotUndecidable, wantReason: snapshotReasonUncompressed,
		},
		{
			name:       "non-candidate admission",
			admission:  nonCandidate,
			wantState:  snapshotNotAdmissible,
			wantReason: snapshotReasonAdmissionNotCandidate,
		},
		{
			name:       "head request",
			admission:  headCandidate,
			wantState:  snapshotNotAdmissible,
			wantReason: snapshotReasonAdmissionNotCandidate,
		},
		{
			name:       "undecidable freshness",
			freshness:  undecidableFreshness,
			wantState:  snapshotUndecidable,
			wantReason: snapshotReasonFreshnessUndecidable,
		},
		{
			name: "status 206",
			mutate: func(resp *http.Response) {
				resp.StatusCode = http.StatusPartialContent
			},
			wantState: snapshotNotAdmissible, wantReason: snapshotReasonStatus,
		},
		{
			name: "status 301",
			mutate: func(resp *http.Response) {
				resp.StatusCode = http.StatusMovedPermanently
			},
			wantState: snapshotNotAdmissible, wantReason: snapshotReasonStatus,
		},
		{
			name: "status 404",
			mutate: func(resp *http.Response) {
				resp.StatusCode = http.StatusNotFound
			},
			wantState: snapshotNotAdmissible, wantReason: snapshotReasonStatus,
		},
		{
			name: "status 500",
			mutate: func(resp *http.Response) {
				resp.StatusCode = http.StatusInternalServerError
			},
			wantState: snapshotNotAdmissible, wantReason: snapshotReasonStatus,
		},
		{
			name: "status 101",
			mutate: func(resp *http.Response) {
				resp.StatusCode = http.StatusSwitchingProtocols
			},
			wantState: snapshotNotAdmissible, wantReason: snapshotReasonStatus,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			admission := tc.admission
			if admission.admission == responseUndecidable {
				admission = snapshotTestAdmission()
			}
			freshness := tc.freshness
			if freshness.state == freshnessUndecidable && tc.wantReason != snapshotReasonFreshnessUndecidable {
				freshness = snapshotTestFreshness()
			}
			got := buildResponseSnapshot(admission, freshness, snapshotTestResponse(tc.mutate))
			if got.state != tc.wantState || got.reason != tc.wantReason {
				t.Fatalf("state=%v reason=%s, want %v/%s", got.state, got.reason, tc.wantState, tc.wantReason)
			}
		})
	}
}

func TestBuildResponseSnapshotInvalidInput(t *testing.T) {
	got := buildResponseSnapshot(snapshotTestAdmission(), snapshotTestFreshness(), nil)
	if got.state != snapshotUndecidable || got.reason != snapshotReasonInvalidInput {
		t.Fatalf("state=%v reason=%s", got.state, got.reason)
	}
}

func TestBuildResponseSnapshotCarriesFreshness(t *testing.T) {
	stale := freshnessDecision{
		state:        freshnessStale,
		reason:       freshnessReasonStale,
		lifetime:     0,
		currentAge:   10 * time.Second,
		ageSeconds:   10,
		staleAllowed: true,
	}
	got := buildResponseSnapshot(snapshotTestAdmission(), stale, snapshotTestResponse(nil))
	if !got.ready() || !reflect.DeepEqual(got.freshness, stale) {
		t.Fatalf("stale snapshot: ready=%v freshness=%+v", got.ready(), got.freshness)
	}

	revalidate := stale
	revalidate.state = freshnessFresh
	revalidate.reason = freshnessReasonFresh
	revalidate.revalidate = true
	got = buildResponseSnapshot(snapshotTestAdmission(), revalidate, snapshotTestResponse(nil))
	if !got.ready() || !reflect.DeepEqual(got.freshness, revalidate) || !got.freshness.revalidate {
		t.Fatalf("no-cache snapshot: ready=%v freshness=%+v", got.ready(), got.freshness)
	}
}

func TestBuildResponseSnapshotDoesNotMutateOrConsume(t *testing.T) {
	body := &trackingBody{data: "payload"}
	admission := snapshotTestAdmission()
	fresh := snapshotTestFreshness()
	resp := &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Connection": {"X-Hop"}, "X-Hop": {"1"}, "X-Custom": {"v"}, "Content-Length": {"10"}},
		ContentLength: 10,
		ProtoMajor:    1,
		Body:          body,
		Trailer:       make(http.Header),
	}
	beforeHeader := resp.Header.Clone()
	beforeStatus := resp.StatusCode
	beforeLength := resp.ContentLength
	beforeTrailer := resp.Trailer
	beforeBody := resp.Body
	beforeAdmission := admission
	beforeFreshness := fresh

	got := buildResponseSnapshot(admission, fresh, resp)
	if got.state != snapshotReady {
		t.Fatalf("state=%v reason=%s", got.state, got.reason)
	}
	if !reflect.DeepEqual(resp.Header, beforeHeader) || resp.StatusCode != beforeStatus ||
		resp.ContentLength != beforeLength || !reflect.DeepEqual(resp.Trailer, beforeTrailer) ||
		resp.Body != beforeBody {
		t.Fatal("snapshot build mutated the source response")
	}
	if !reflect.DeepEqual(admission, beforeAdmission) || !reflect.DeepEqual(fresh, beforeFreshness) {
		t.Fatal("snapshot build mutated admission or freshness")
	}
	if body.reads != 0 || body.closes != 0 {
		t.Fatalf("snapshot build consumed the body: reads=%d closes=%d", body.reads, body.closes)
	}

	got.header.Set("X-New", "1")
	if headerHasKey(resp.Header, "X-New") {
		t.Fatal("mutating the snapshot changed the source header")
	}
	resp.Header.Set("X-Source", "1")
	if headerHasKey(got.header, "X-Source") {
		t.Fatal("mutating the source changed the snapshot")
	}
}

func TestResponseSnapshotZeroValueFailsClosed(t *testing.T) {
	var got responseSnapshot
	if got.ready() {
		t.Fatal("zero-value snapshot must not be ready")
	}
	if got.state != snapshotUndecidable {
		t.Fatalf("zero-value state=%v", got.state)
	}
}
