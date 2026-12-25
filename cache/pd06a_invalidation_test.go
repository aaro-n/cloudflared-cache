package cache

// PD-06A (RFC 9111 section 4.4): a non-error response to an unsafe request
// method must invalidate every stored variant of the target URI. PD-06B
// (same-origin Location/Content-Location invalidation) is not implemented.

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

type pd06aOrigin struct {
	mu       sync.Mutex
	requests []*http.Request
	fn       func(req *http.Request, call int) (*http.Response, error)
}

func (o *pd06aOrigin) RoundTrip(req *http.Request) (*http.Response, error) {
	o.mu.Lock()
	o.requests = append(o.requests, req)
	call := len(o.requests)
	fn := o.fn
	o.mu.Unlock()
	return fn(req, call)
}

func (o *pd06aOrigin) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.requests)
}

func pd06aReq(t *testing.T, method, host, target, ae string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, "https://"+host+target, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Host = host
	if ae != "" {
		req.Header.Set("Accept-Encoding", ae)
	}
	return req
}

func pd06aResp(status int, body string, headers map[string]string) *http.Response {
	resp := t5Response(body, nil)
	resp.StatusCode = status
	resp.Status = fmt.Sprintf("%d %s", status, http.StatusText(status))
	if body == "" {
		resp.ContentLength = 0
	}
	for k, v := range headers {
		resp.Header.Set(k, v)
	}
	return resp
}

func pd06aRTT(t *testing.T, eng *Engine, req *http.Request, origin Origin) (*http.Response, string, error) {
	t.Helper()
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		return resp, "", err
	}
	if resp == nil || resp.Body == nil {
		return resp, "", nil
	}
	body, readErr := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if readErr != nil {
		t.Fatalf("read body: %v", readErr)
	}
	if closeErr != nil {
		t.Fatalf("close body: %v", closeErr)
	}
	return resp, string(body), nil
}

func pd06aCacheGET(t *testing.T, eng *Engine, req *http.Request, origin Origin, wantBody string) {
	t.Helper()
	resp, body, err := pd06aRTT(t, eng, req, origin)
	if err != nil {
		t.Fatalf("GET roundtrip: %v", err)
	}
	if resp.StatusCode != http.StatusOK || body != wantBody {
		t.Fatalf("GET status=%d body=%q, want 200 %q", resp.StatusCode, body, wantBody)
	}
	if got := resp.Header.Get("X-Cloudflared-Cache"); got != "MISS" {
		t.Fatalf("GET cache status = %q, want MISS", got)
	}
}

func pd06aCacheHit(t *testing.T, eng *Engine, req *http.Request, origin Origin, wantBody string) {
	t.Helper()
	resp, body, err := pd06aRTT(t, eng, req, origin)
	if err != nil {
		t.Fatalf("GET roundtrip: %v", err)
	}
	if resp.StatusCode != http.StatusOK || body != wantBody {
		t.Fatalf("GET status=%d body=%q, want 200 %q", resp.StatusCode, body, wantBody)
	}
	if got := resp.Header.Get("X-Cloudflared-Cache"); got != "HIT" {
		t.Fatalf("GET cache status = %q, want HIT", got)
	}
}

func TestPD06AUnsafeMethodsInvalidateTargetURI(t *testing.T) {
	cases := []struct {
		name   string
		method string
		status int
		body   string
		ae     string
	}{
		{name: "post 2xx", method: http.MethodPost, status: http.StatusOK, body: "POSTed", ae: "gzip"},
		{name: "post without accept-encoding", method: http.MethodPost, status: http.StatusOK, body: "POSTed", ae: ""},
		{name: "post 204", method: http.MethodPost, status: http.StatusNoContent, body: "", ae: "gzip"},
		{name: "put 201", method: http.MethodPut, status: http.StatusCreated, body: "created", ae: "gzip"},
		{name: "delete 200", method: http.MethodDelete, status: http.StatusOK, body: "deleted", ae: "gzip"},
		{name: "patch 200", method: http.MethodPatch, status: http.StatusOK, body: "patched", ae: "gzip"},
		{name: "unknown lowercase is unsafe", method: "post", status: http.StatusOK, body: "posted", ae: "gzip"},
		{name: "302 redirect", method: http.MethodPost, status: http.StatusFound, body: "found", ae: "gzip"},
		{name: "307 redirect", method: http.MethodPut, status: http.StatusTemporaryRedirect, body: "redirect", ae: "gzip"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, _ := t5NewStore(t, newStoreFS(), t5Limits())
			now := t4cNow
			eng := t6Engine(t, st, &now)

			getOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
				return pd06aResp(http.StatusOK, "v1", nil), nil
			}}
			pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), getOrigin, "v1")
			pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), getOrigin, "v1")
			if got := getOrigin.count(); got != 1 {
				t.Fatalf("origin calls before unsafe request = %d, want 1", got)
			}

			unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
				return pd06aResp(tc.status, tc.body, nil), nil
			}}
			resp, body, err := pd06aRTT(t, eng, pd06aReq(t, tc.method, "example.com", "/assets/app.css", tc.ae), unsafeOrigin)
			if err != nil {
				t.Fatalf("unsafe roundtrip: %v", err)
			}
			if resp.StatusCode != tc.status || body != tc.body {
				t.Fatalf("unsafe response status=%d body=%q, want %d %q", resp.StatusCode, body, tc.status, tc.body)
			}
			if got := resp.Header.Get("X-Cloudflared-Cache"); got != "BYPASS" {
				t.Fatalf("unsafe cache status = %q, want BYPASS", got)
			}
			if got := st.objectCount(); got != 0 {
				t.Fatalf("object count after successful unsafe method = %d, want 0", got)
			}
			if got := unsafeOrigin.count(); got != 1 {
				t.Fatalf("unsafe origin calls = %d, want 1", got)
			}

			afterOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
				return pd06aResp(http.StatusOK, "v2", nil), nil
			}}
			resp2, body2, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), afterOrigin)
			if err != nil {
				t.Fatalf("post-invalidation GET: %v", err)
			}
			if resp2.StatusCode != http.StatusOK || body2 != "v2" {
				t.Fatalf("post-invalidation GET status=%d body=%q, want 200 v2", resp2.StatusCode, body2)
			}
			if got := resp2.Header.Get("X-Cloudflared-Cache"); got != "MISS" {
				t.Fatalf("post-invalidation GET cache status = %q, want MISS", got)
			}
			if got := afterOrigin.count(); got != 1 {
				t.Fatalf("post-invalidation origin calls = %d, want 1", got)
			}
			if got := st.objectCount(); got != 1 {
				t.Fatalf("object count after post-invalidation GET = %d, want 1", got)
			}
		})
	}
}

func TestPD06AInvalidatesAllVariants(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	bodies := map[string]string{
		"gzip":     "gzip-body",
		"br":       "br-body",
		"identity": "identity-body",
	}
	variants := []string{"gzip", "br", "identity"}
	origin := &t6AEBodyOrigin{bodies: bodies}

	for _, ae := range variants {
		pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", ae), origin, bodies[ae])
	}
	for _, ae := range variants {
		pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", ae), origin, bodies[ae])
	}
	if got := st.objectCount(); got != len(variants) {
		t.Fatalf("object count before invalidation = %d, want %d", got, len(variants))
	}
	if got := origin.count(); got != len(variants) {
		t.Fatalf("origin calls before invalidation = %d, want %d", got, len(variants))
	}

	postOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "ok", nil), nil
	}}
	if _, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), postOrigin); err != nil {
		t.Fatalf("POST: %v", err)
	}
	if got := st.objectCount(); got != 0 {
		t.Fatalf("object count after POST = %d, want 0 (all variants must be invalidated)", got)
	}

	afterOrigin := &t6AEBodyOrigin{bodies: bodies}
	for _, ae := range variants {
		pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", ae), afterOrigin, bodies[ae])
	}
	if got := afterOrigin.count(); got != len(variants) {
		t.Fatalf("origin calls after invalidation = %d, want %d", got, len(variants))
	}
}

func TestPD06AUnsafeErrorResponsesDoNotInvalidate(t *testing.T) {
	statuses := []int{
		http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusConflict,
		http.StatusGone,
		http.StatusUnprocessableEntity,
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
	}
	for _, status := range statuses {
		status := status
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			st, _ := t5NewStore(t, newStoreFS(), t5Limits())
			now := t4cNow
			eng := t6Engine(t, st, &now)

			getOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
				return pd06aResp(http.StatusOK, "v1", nil), nil
			}}
			pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), getOrigin, "v1")

			unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
				return pd06aResp(status, "error", nil), nil
			}}
			resp, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin)
			if err != nil {
				t.Fatalf("POST roundtrip: %v", err)
			}
			if resp.StatusCode != status {
				t.Fatalf("status = %d, want %d", resp.StatusCode, status)
			}
			if got := st.objectCount(); got != 1 {
				t.Fatalf("object count after %d = %d, want 1", status, got)
			}
			pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), getOrigin, "v1")
			if got := getOrigin.count(); got != 1 {
				t.Fatalf("origin calls after %d = %d, want 1 (object must stay HIT)", status, got)
			}
		})
	}

	t.Run("network error", func(t *testing.T) {
		st, _ := t5NewStore(t, newStoreFS(), t5Limits())
		now := t4cNow
		eng := t6Engine(t, st, &now)

		getOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
			return pd06aResp(http.StatusOK, "v1", nil), nil
		}}
		pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), getOrigin, "v1")

		unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
			return nil, errors.New("origin unavailable")
		}}
		if _, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin); err == nil {
			t.Fatal("expected origin error")
		}
		if got := st.objectCount(); got != 1 {
			t.Fatalf("object count after network error = %d, want 1", got)
		}
		pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), getOrigin, "v1")
	})
}

func TestPD06ASafeMethodsDoNotInvalidate(t *testing.T) {
	methods := []string{http.MethodHead, http.MethodOptions, http.MethodTrace}
	for _, method := range methods {
		method := method
		t.Run(method, func(t *testing.T) {
			st, _ := t5NewStore(t, newStoreFS(), t5Limits())
			now := t4cNow
			eng := t6Engine(t, st, &now)

			getOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
				return pd06aResp(http.StatusOK, "v1", nil), nil
			}}
			pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), getOrigin, "v1")

			safeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
				return pd06aResp(http.StatusOK, "", nil), nil
			}}
			resp, _, err := pd06aRTT(t, eng, pd06aReq(t, method, "example.com", "/assets/app.css", "gzip"), safeOrigin)
			if err != nil {
				t.Fatalf("%s roundtrip: %v", method, err)
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s status = %d", method, resp.StatusCode)
			}
			if got := st.objectCount(); got != 1 {
				t.Fatalf("object count after %s = %d, want 1", method, got)
			}
			pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), getOrigin, "v1")
			if got := getOrigin.count(); got != 1 {
				t.Fatalf("origin calls after %s = %d, want 1", method, got)
			}
		})
	}

	t.Run("GET request no-store is read bypass only", func(t *testing.T) {
		st, _ := t5NewStore(t, newStoreFS(), t5Limits())
		now := t4cNow
		eng := t6Engine(t, st, &now)

		getOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
			return pd06aResp(http.StatusOK, "v1", nil), nil
		}}
		pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), getOrigin, "v1")

		bypassOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
			return pd06aResp(http.StatusOK, "bypass", nil), nil
		}}
		req := pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip")
		req.Header.Set("Cache-Control", "no-store")
		resp, body, err := pd06aRTT(t, eng, req, bypassOrigin)
		if err != nil {
			t.Fatalf("no-store GET: %v", err)
		}
		if resp.StatusCode != http.StatusOK || body != "bypass" {
			t.Fatalf("no-store GET status=%d body=%q", resp.StatusCode, body)
		}
		if got := st.objectCount(); got != 1 {
			t.Fatalf("object count after no-store GET = %d, want 1", got)
		}
		pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), getOrigin, "v1")
	})
}

func TestPD06AInvalidationScopedToTargetURI(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	bodyFor := func(req *http.Request) string {
		return req.Host + req.URL.RequestURI()
	}
	origin := &pd06aOrigin{fn: func(req *http.Request, _ int) (*http.Response, error) {
		if req.Method != http.MethodGet {
			headers := map[string]string{
				"Location":         "https://other.example/assets/a.css?v=1",
				"Content-Location": "/assets/a.css?v=2",
			}
			return pd06aResp(http.StatusFound, "redirect", headers), nil
		}
		return pd06aResp(http.StatusOK, bodyFor(req), nil), nil
	}}

	type target struct {
		host   string
		target string
	}
	targets := []target{
		{"example.com", "/assets/a.css?v=1"},
		{"example.com", "/assets/a.css?v=2"},
		{"other.example", "/assets/a.css?v=1"},
		{"example.com", "/assets/b.css"},
	}
	for _, tg := range targets {
		req := pd06aReq(t, http.MethodGet, tg.host, tg.target, "gzip")
		pd06aCacheGET(t, eng, req, origin, bodyFor(req))
	}
	if got := st.objectCount(); got != len(targets) {
		t.Fatalf("object count = %d, want %d", got, len(targets))
	}

	postReq := pd06aReq(t, http.MethodPost, "example.com", "/assets/a.css?v=1", "gzip")
	resp, _, err := pd06aRTT(t, eng, postReq, origin)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("POST status = %d, want 302", resp.StatusCode)
	}
	if got := resp.Header.Get("X-Cloudflared-Cache"); got != "BYPASS" {
		t.Fatalf("POST cache status = %q, want BYPASS", got)
	}
	if got := st.objectCount(); got != len(targets)-1 {
		t.Fatalf("object count after POST = %d, want %d", got, len(targets)-1)
	}

	before := origin.count()
	for _, tg := range targets[1:] {
		req := pd06aReq(t, http.MethodGet, tg.host, tg.target, "gzip")
		pd06aCacheHit(t, eng, req, origin, bodyFor(req))
	}
	if got := origin.count(); got != before {
		t.Fatalf("origin calls after untouched targets = %d, want %d", got, before)
	}

	req := pd06aReq(t, http.MethodGet, "example.com", "/assets/a.css?v=1", "gzip")
	pd06aCacheGET(t, eng, req, origin, bodyFor(req))
	if got := origin.count(); got != before+1 {
		t.Fatalf("origin calls after invalidated target = %d, want %d", got, before+1)
	}
}

func TestPD06AInvalidationFencesInFlightMISS(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	origin := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
		if req.Method == http.MethodPost {
			return pd06aResp(http.StatusOK, "accepted", nil), nil
		}
		if call == 1 {
			return pd06aResp(http.StatusOK, "old-body", nil), nil
		}
		return pd06aResp(http.StatusOK, "new-body", nil), nil
	}}

	resp1, err := eng.RoundTrip(pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("initial GET: %v", err)
	}
	if got := st.objectCount(); got != 0 {
		t.Fatalf("in-flight MISS must not be committed yet, object count = %d", got)
	}

	postResp, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST status = %d", postResp.StatusCode)
	}

	body1, err := io.ReadAll(resp1.Body)
	if err != nil {
		t.Fatalf("read first GET body: %v", err)
	}
	if err := resp1.Body.Close(); err != nil {
		t.Fatalf("close first GET body: %v", err)
	}
	if string(body1) != "old-body" {
		t.Fatalf("first GET body = %q, want old-body", body1)
	}
	if got := st.objectCount(); got != 0 {
		t.Fatalf("invalidated in-flight MISS must not resurrect, object count = %d", got)
	}
	t5RequireTmpEmpty(t, layout)

	resp2, body2, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("second GET: %v", err)
	}
	if resp2.StatusCode != http.StatusOK || body2 != "new-body" {
		t.Fatalf("second GET status=%d body=%q, want 200 new-body", resp2.StatusCode, body2)
	}
	if got := resp2.Header.Get("X-Cloudflared-Cache"); got != "MISS" {
		t.Fatalf("second GET cache status = %q, want MISS", got)
	}
	if got := st.objectCount(); got != 1 {
		t.Fatalf("object count after second GET = %d, want 1", got)
	}
}

func TestPD06AInvalidationFencesInFlightRevalidation(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	origin := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
		if req.Method == http.MethodPost {
			return pd06aResp(http.StatusOK, "accepted", nil), nil
		}
		if req.Header.Get("If-None-Match") == `"v1"` {
			return pd06aResp(http.StatusOK, "revalidated", map[string]string{
				"Cache-Control": "max-age=60",
				"ETag":          `"v1"`,
			}), nil
		}
		if call == 1 {
			return pd06aResp(http.StatusOK, "old-body", map[string]string{
				"Cache-Control": "max-age=60",
				"ETag":          `"v1"`,
			}), nil
		}
		return pd06aResp(http.StatusOK, "fresh-body", map[string]string{
			"Cache-Control": "max-age=60",
			"ETag":          `"v1"`,
		}), nil
	}}

	req := pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip")
	resp0, body0, err := pd06aRTT(t, eng, req, origin)
	if err != nil || resp0.StatusCode != http.StatusOK || body0 != "old-body" {
		t.Fatalf("initial GET err=%v status=%v body=%q", err, resp0, body0)
	}
	if got := st.objectCount(); got != 1 {
		t.Fatalf("object count after initial GET = %d, want 1", got)
	}

	now = t4cNow.Add(2 * time.Minute)

	revalResp, err := eng.RoundTrip(pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("revalidation GET: %v", err)
	}
	if revalResp.StatusCode != http.StatusOK {
		t.Fatalf("revalidation status = %d, want 200", revalResp.StatusCode)
	}

	postResp, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST status = %d", postResp.StatusCode)
	}

	revalBody, err := io.ReadAll(revalResp.Body)
	if err != nil {
		t.Fatalf("read revalidation body: %v", err)
	}
	if err := revalResp.Body.Close(); err != nil {
		t.Fatalf("close revalidation body: %v", err)
	}
	if string(revalBody) != "revalidated" {
		t.Fatalf("revalidation body = %q, want revalidated", revalBody)
	}
	if got := st.objectCount(); got != 0 {
		t.Fatalf("invalidated revalidation must not commit, object count = %d", got)
	}
	t5RequireTmpEmpty(t, layout)

	afterResp, afterBody, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("post-invalidation GET: %v", err)
	}
	if afterResp.StatusCode != http.StatusOK || afterBody != "fresh-body" {
		t.Fatalf("post-invalidation GET status=%d body=%q, want 200 fresh-body", afterResp.StatusCode, afterBody)
	}
	if got := afterResp.Header.Get("X-Cloudflared-Cache"); got != "MISS" {
		t.Fatalf("post-invalidation GET cache status = %q, want MISS", got)
	}
	if got := st.objectCount(); got != 1 {
		t.Fatalf("object count after fresh GET = %d, want 1", got)
	}
}
