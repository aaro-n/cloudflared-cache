package cache

import (
	"errors"
	"io"
	"net/http"
	"reflect"
	"testing"
)

type responseRecord struct {
	statusCode       int
	status           string
	proto            string
	protoMajor       int
	protoMinor       int
	header           http.Header
	body             io.ReadCloser
	contentLength    int64
	trailer          http.Header
	transferEncoding []string
	uncompressed     bool
	close            bool
	request          *http.Request
}

func captureResponse(resp *http.Response) *responseRecord {
	if resp == nil {
		return nil
	}
	var trailer http.Header
	if resp.Trailer != nil {
		trailer = resp.Trailer.Clone()
	}
	var transfer []string
	if resp.TransferEncoding != nil {
		transfer = append([]string(nil), resp.TransferEncoding...)
	}
	var header http.Header
	if resp.Header != nil {
		header = resp.Header.Clone()
	}
	return &responseRecord{
		statusCode:       resp.StatusCode,
		status:           resp.Status,
		proto:            resp.Proto,
		protoMajor:       resp.ProtoMajor,
		protoMinor:       resp.ProtoMinor,
		header:           header,
		body:             resp.Body,
		contentLength:    resp.ContentLength,
		trailer:          trailer,
		transferEncoding: transfer,
		uncompressed:     resp.Uncompressed,
		close:            resp.Close,
		request:          resp.Request,
	}
}

func assertResponseUnchanged(t *testing.T, resp *http.Response, want *responseRecord) {
	t.Helper()
	if want == nil {
		if resp != nil {
			t.Fatalf("expected nil response, got %+v", resp)
		}
		return
	}
	if resp == nil {
		t.Fatal("expected a response, got nil")
	}
	if resp.StatusCode != want.statusCode || resp.Status != want.status || resp.Proto != want.proto ||
		resp.ProtoMajor != want.protoMajor || resp.ProtoMinor != want.protoMinor {
		t.Fatalf("status/proto changed: %+v", resp)
	}
	if !reflect.DeepEqual(resp.Header, want.header) {
		t.Fatalf("header changed:\n got %v\nwant %v", resp.Header, want.header)
	}
	if resp.Body != want.body || resp.ContentLength != want.contentLength {
		t.Fatalf("body/length changed: body=%v length=%d", resp.Body, resp.ContentLength)
	}
	if !reflect.DeepEqual(resp.Trailer, want.trailer) || !reflect.DeepEqual(resp.TransferEncoding, want.transferEncoding) {
		t.Fatalf("trailer/transfer changed: trailer=%v transfer=%v", resp.Trailer, resp.TransferEncoding)
	}
	if resp.Uncompressed != want.uncompressed || resp.Close != want.close || resp.Request != want.request {
		t.Fatalf("transport fields changed: uncompressed=%v close=%v request=%p", resp.Uncompressed, resp.Close, resp.Request)
	}
}

func TestEngineT3dPassthroughEquivalence(t *testing.T) {
	sentinel := errors.New("origin down")

	cases := []struct {
		name  string
		setup func(t *testing.T) (*http.Request, *scriptedOrigin, *trackingBody)
	}{
		{
			name: "plain 200",
			setup: func(t *testing.T) (*http.Request, *scriptedOrigin, *trackingBody) {
				req := t3dRequest(t)
				body := &trackingBody{data: "hello"}
				resp := t3dResponse(200, http.Header{
					"Date":          {t3dT0.Format(http.TimeFormat)},
					"Cache-Control": {"max-age=60"},
					"Vary":          {"Accept-Encoding"},
					"Content-Type":  {"text/html"},
					"X-Custom":      {"v"},
					"Server":        {"origin"},
				}, body, 5)
				resp.Request = req
				return req, &scriptedOrigin{resp: resp}, body
			},
		},
		{
			name: "filterable hop-by-hop headers",
			setup: func(t *testing.T) (*http.Request, *scriptedOrigin, *trackingBody) {
				req := t3dRequest(t)
				body := &trackingBody{data: "hello"}
				resp := t3dResponse(200, http.Header{
					"Date":           {t3dT0.Format(http.TimeFormat)},
					"Cache-Control":  {"max-age=60"},
					"Connection":     {"keep-alive"},
					"Keep-Alive":     {"timeout=5"},
					"Age":            {"10"},
					"Content-Length": {"5"},
					"X-Custom":       {"v"},
				}, body, 5)
				resp.Request = req
				return req, &scriptedOrigin{resp: resp}, body
			},
		},
		{
			name: "uncompressed and close",
			setup: func(t *testing.T) (*http.Request, *scriptedOrigin, *trackingBody) {
				req := t3dRequest(t)
				body := &trackingBody{data: "raw"}
				resp := t3dResponse(200, http.Header{
					"Date":          {t3dT0.Format(http.TimeFormat)},
					"Cache-Control": {"max-age=60"},
				}, body, 3)
				resp.Request = req
				resp.Uncompressed = true
				resp.Close = true
				return req, &scriptedOrigin{resp: resp}, body
			},
		},
		{
			name: "204 no content",
			setup: func(t *testing.T) (*http.Request, *scriptedOrigin, *trackingBody) {
				resp := t3dResponse(http.StatusNoContent, http.Header{"X-Test": {"v"}}, http.NoBody, 0)
				return t3dRequest(t), &scriptedOrigin{resp: resp}, nil
			},
		},
		{
			name: "set-cookie",
			setup: func(t *testing.T) (*http.Request, *scriptedOrigin, *trackingBody) {
				body := &trackingBody{data: "cookie"}
				resp := t3dResponse(200, http.Header{
					"Date":          {t3dT0.Format(http.TimeFormat)},
					"Cache-Control": {"max-age=60"},
					"Set-Cookie":    {"a=b"},
				}, body, 6)
				return t3dRequest(t), &scriptedOrigin{resp: resp}, body
			},
		},
		{
			name: "content-encoding",
			setup: func(t *testing.T) (*http.Request, *scriptedOrigin, *trackingBody) {
				body := &trackingBody{data: "encoded"}
				resp := t3dResponse(200, http.Header{
					"Date":             {t3dT0.Format(http.TimeFormat)},
					"Cache-Control":    {"max-age=60"},
					"Content-Encoding": {"gzip"},
				}, body, 7)
				return t3dRequest(t), &scriptedOrigin{resp: resp}, body
			},
		},
		{
			name: "trailer declared",
			setup: func(t *testing.T) (*http.Request, *scriptedOrigin, *trackingBody) {
				body := &trackingBody{data: "trailer"}
				resp := t3dResponse(200, http.Header{
					"Date":          {t3dT0.Format(http.TimeFormat)},
					"Cache-Control": {"max-age=60"},
					"Trailer":       {"X-Checksum"},
				}, body, 7)
				return t3dRequest(t), &scriptedOrigin{resp: resp}, body
			},
		},
		{
			name: "vary star",
			setup: func(t *testing.T) (*http.Request, *scriptedOrigin, *trackingBody) {
				body := &trackingBody{data: "vary"}
				resp := t3dResponse(200, http.Header{
					"Date":          {t3dT0.Format(http.TimeFormat)},
					"Cache-Control": {"max-age=60"},
					"Vary":          {"*"},
				}, body, 4)
				return t3dRequest(t), &scriptedOrigin{resp: resp}, body
			},
		},
		{
			name: "origin error",
			setup: func(t *testing.T) (*http.Request, *scriptedOrigin, *trackingBody) {
				return t3dRequest(t), &scriptedOrigin{err: sentinel}, nil
			},
		},
		{
			name: "response and error",
			setup: func(t *testing.T) (*http.Request, *scriptedOrigin, *trackingBody) {
				body := &trackingBody{data: "partial"}
				resp := t3dResponse(200, http.Header{"X-Test": {"v"}}, body, 7)
				return t3dRequest(t), &scriptedOrigin{resp: resp, err: sentinel}, body
			},
		},
		{
			name: "nil response nil error",
			setup: func(t *testing.T) (*http.Request, *scriptedOrigin, *trackingBody) {
				return t3dRequest(t), &scriptedOrigin{}, nil
			},
		},
		{
			name: "bypass request",
			setup: func(t *testing.T) (*http.Request, *scriptedOrigin, *trackingBody) {
				req := t3dRequest(t)
				req.Header.Set("Authorization", "Bearer secret")
				body := &trackingBody{data: "bypass"}
				resp := t3dResponse(200, http.Header{"X-Test": {"v"}}, body, 6)
				return req, &scriptedOrigin{resp: resp}, body
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, origin, body := tc.setup(t)
			cfg := t3dConfig()
			// T3d passthrough equivalence covers the origin response fields; the
			// diagnostic status header is covered separately.
			cfg.StatusHeader = false
			eng := newTestEngine(t, cfg)
			want := captureResponse(origin.resp)

			got, err := eng.RoundTrip(req, origin)
			if got != origin.resp {
				t.Fatalf("engine replaced the origin response: got %p want %p", got, origin.resp)
			}
			if err != origin.err {
				t.Fatalf("engine changed the error: got %v want %v", err, origin.err)
			}
			if origin.calls != 1 || origin.last != req {
				t.Fatalf("origin calls=%d last=%p want %p", origin.calls, origin.last, req)
			}
			assertResponseUnchanged(t, got, want)
			if body != nil {
				if body.reads != 0 || body.closes != 0 {
					t.Fatalf("engine consumed the body: reads=%d closes=%d", body.reads, body.closes)
				}
				data, readErr := io.ReadAll(body)
				if readErr != nil {
					t.Fatalf("read body: %v", readErr)
				}
				if string(data) != body.data {
					t.Fatalf("body content=%q want %q", data, body.data)
				}
				_ = body.Close()
			}
		})
	}
}
