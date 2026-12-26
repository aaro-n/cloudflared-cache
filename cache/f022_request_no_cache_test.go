package cache

// F-022 / RFC 9111 section 5.2.1.4: a request carrying
// "Cache-Control: no-cache" asks that a stored response not be used to
// satisfy the request without successful validation on the origin. The
// directive is advisory at the RFC level (section 5.2.1: "caches MAY
// implement them"), and v1 chooses to implement its semantics via forced
// revalidation: the request stays eligible, skips the fresh HIT path, and
// the stored validator drives one synchronous conditional origin request
// (the existing T7 link). If the maintainers ever switch to the documented
// fail-closed bypass alternative, RN-01's origin script and assertions must
// be adjusted together; silently serving a fresh HIT is not an acceptable
// outcome under either choice.

import (
	"net/http"
	"testing"
	"time"
)

// RN-01: a fresh stored object plus a request "Cache-Control: no-cache"
// must trigger conditional revalidation, not a direct HIT.
func TestF022RequestNoCacheForcesRevalidation(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	origin := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
		switch call {
		case 1:
			return pd06aResp(http.StatusOK, "v1", map[string]string{
				"Cache-Control": "max-age=3600",
				"ETag":          "v1-etag",
			}), nil
		case 2:
			if got := req.Header.Get("If-None-Match"); got != "v1-etag" {
				t.Errorf("revalidation If-None-Match = %q, want the stored validator", got)
			}
			return pd06aResp(http.StatusNotModified, "", map[string]string{"ETag": "v1-etag"}), nil
		default:
			t.Errorf("unexpected origin call %d", call)
			return pd06aResp(http.StatusInternalServerError, "boom", nil), nil
		}
	}}

	// Seed and confirm the object is an ordinary fresh HIT without the directive.
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin, "v1")
	pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin, "v1")
	if got := origin.count(); got != 1 {
		t.Fatalf("origin calls before no-cache request = %d, want 1", got)
	}

	req := pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip")
	req.Header.Set("Cache-Control", "no-cache")
	resp, body, err := pd06aRTT(t, eng, req, origin)
	if err != nil {
		t.Fatalf("no-cache GET: %v", err)
	}
	if got := origin.count(); got != 2 {
		t.Fatalf("request no-cache must revalidate with the origin: origin calls = %d, want 2 (RFC 9111 5.2.1.4)", got)
	}
	if resp.StatusCode != http.StatusOK || body != "v1" {
		t.Fatalf("no-cache GET status=%d body=%q, want 200 v1 (stored body after successful 304 validation)", resp.StatusCode, body)
	}
	if got := resp.Header.Get("X-Cloudflared-Cache"); got != "HIT" {
		t.Fatalf("no-cache GET cache status = %q, want HIT (validated stored response)", got)
	}
}

// RN-02: combinations that must revalidate regardless of the request
// directive. These pin already-correct behavior and stay valid after RN-01
// is implemented.
func TestF022RequestNoCacheCombinations(t *testing.T) {
	t.Run("response no-cache object", func(t *testing.T) {
		st, _ := t5NewStore(t, newStoreFS(), t5Limits())
		now := t4cNow
		eng := t6Engine(t, st, &now)

		origin := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
			if call == 1 {
				return pd06aResp(http.StatusOK, "v1", map[string]string{
					"Cache-Control": "no-cache",
					"ETag":          "nc-etag",
				}), nil
			}
			if got := req.Header.Get("If-None-Match"); got != "nc-etag" {
				t.Errorf("revalidation If-None-Match = %q, want the stored validator", got)
			}
			return pd06aResp(http.StatusNotModified, "", map[string]string{"ETag": "nc-etag"}), nil
		}}

		pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin, "v1")
		// Without the request directive the stored no-cache object already
		// requires revalidation (D24 default).
		resp, body, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin)
		if err != nil {
			t.Fatalf("second GET: %v", err)
		}
		if body != "v1" || resp.Header.Get("X-Cloudflared-Cache") != "HIT" {
			t.Fatalf("second GET body=%q status=%q, want v1 HIT via 304", body, resp.Header.Get("X-Cloudflared-Cache"))
		}
		// With the request directive the same revalidation must still happen.
		req := pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip")
		req.Header.Set("Cache-Control", "no-cache")
		resp, body, err = pd06aRTT(t, eng, req, origin)
		if err != nil {
			t.Fatalf("no-cache GET: %v", err)
		}
		if got := origin.count(); got != 3 {
			t.Fatalf("origin calls = %d, want 3 (request no-cache must still revalidate a no-cache object)", got)
		}
		if body != "v1" || resp.Header.Get("X-Cloudflared-Cache") != "HIT" {
			t.Fatalf("no-cache GET body=%q status=%q, want v1 HIT via 304", body, resp.Header.Get("X-Cloudflared-Cache"))
		}
	})

	t.Run("stale object", func(t *testing.T) {
		st, _ := t5NewStore(t, newStoreFS(), t5Limits())
		now := t4cNow
		eng := t6Engine(t, st, &now)

		origin := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
			if call == 1 {
				return pd06aResp(http.StatusOK, "v1", map[string]string{
					"Cache-Control": "max-age=60",
					"ETag":          "st-etag",
				}), nil
			}
			if got := req.Header.Get("If-None-Match"); got != "st-etag" {
				t.Errorf("revalidation If-None-Match = %q, want the stored validator", got)
			}
			return pd06aResp(http.StatusNotModified, "", map[string]string{"ETag": "st-etag"}), nil
		}}

		pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin, "v1")
		now = t4cNow.Add(2 * time.Hour)

		req := pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip")
		req.Header.Set("Cache-Control", "no-cache")
		resp, body, err := pd06aRTT(t, eng, req, origin)
		if err != nil {
			t.Fatalf("no-cache GET on stale object: %v", err)
		}
		if got := origin.count(); got != 2 {
			t.Fatalf("origin calls = %d, want 2 (stale object must revalidate regardless of the request directive)", got)
		}
		if body != "v1" || resp.Header.Get("X-Cloudflared-Cache") != "HIT" {
			t.Fatalf("no-cache stale GET body=%q status=%q, want v1 HIT via 304", body, resp.Header.Get("X-Cloudflared-Cache"))
		}
	})
}

// Edge matrix for the request no-cache directive: validator forms, origin
// outcomes, directive parsing, and precedence against no-store.
func TestF022RequestNoCacheEdgeMatrix(t *testing.T) {
	t.Run("last-modified only", func(t *testing.T) {
		st, _ := t5NewStore(t, newStoreFS(), t5Limits())
		now := t4cNow
		eng := t6Engine(t, st, &now)
		lm := "Mon, 07 Dec 2026 00:00:00 GMT"
		origin := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
			switch call {
			case 1:
				return pd06aResp(http.StatusOK, "v1", map[string]string{
					"Cache-Control": "max-age=3600",
					"Last-Modified": lm,
				}), nil
			case 2:
				if got := req.Header.Get("If-Modified-Since"); got != lm {
					t.Errorf("If-Modified-Since = %q, want the stored validator", got)
				}
				return pd06aResp(http.StatusNotModified, "", map[string]string{"Last-Modified": lm}), nil
			default:
				t.Errorf("unexpected origin call %d", call)
				return pd06aResp(http.StatusInternalServerError, "boom", nil), nil
			}
		}}
		pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin, "v1")
		req := pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip")
		req.Header.Set("Cache-Control", "no-cache")
		resp, body, err := pd06aRTT(t, eng, req, origin)
		if err != nil {
			t.Fatalf("no-cache GET: %v", err)
		}
		if resp.StatusCode != http.StatusOK || body != "v1" || resp.Header.Get("X-Cloudflared-Cache") != "HIT" {
			t.Fatalf("no-cache GET status=%d body=%q cache=%q, want 200 v1 HIT", resp.StatusCode, body, resp.Header.Get("X-Cloudflared-Cache"))
		}
		// The 304 refresh keeps the object fresh: ordinary requests still HIT.
		pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin, "v1")
		if got := origin.count(); got != 2 {
			t.Fatalf("origin calls = %d, want 2", got)
		}
	})

	t.Run("no validator falls back to unconditional miss", func(t *testing.T) {
		st, _ := t5NewStore(t, newStoreFS(), t5Limits())
		now := t4cNow
		eng := t6Engine(t, st, &now)
		origin := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
			switch call {
			case 1:
				return pd06aResp(http.StatusOK, "v1", map[string]string{"Cache-Control": "max-age=3600"}), nil
			case 2:
				if req.Header.Get("If-None-Match") != "" || req.Header.Get("If-Modified-Since") != "" {
					t.Errorf("unvalidated fallback must be unconditional, got If-None-Match=%q If-Modified-Since=%q", req.Header.Get("If-None-Match"), req.Header.Get("If-Modified-Since"))
				}
				return pd06aResp(http.StatusOK, "v2", map[string]string{"Cache-Control": "max-age=3600"}), nil
			default:
				t.Errorf("unexpected origin call %d", call)
				return pd06aResp(http.StatusInternalServerError, "boom", nil), nil
			}
		}}
		pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin, "v1")
		req := pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip")
		req.Header.Set("Cache-Control", "no-cache")
		resp, body, err := pd06aRTT(t, eng, req, origin)
		if err != nil {
			t.Fatalf("no-cache GET: %v", err)
		}
		if resp.StatusCode != http.StatusOK || body != "v2" || resp.Header.Get("X-Cloudflared-Cache") != "MISS" {
			t.Fatalf("no-validator no-cache GET status=%d body=%q cache=%q, want 200 v2 MISS (stored body must not be reused)", resp.StatusCode, body, resp.Header.Get("X-Cloudflared-Cache"))
		}
		if got := origin.count(); got != 2 {
			t.Fatalf("origin calls = %d, want 2", got)
		}
	})

	t.Run("origin 200 replaces the stored object", func(t *testing.T) {
		st, _ := t5NewStore(t, newStoreFS(), t5Limits())
		now := t4cNow
		eng := t6Engine(t, st, &now)
		origin := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
			switch call {
			case 1:
				return pd06aResp(http.StatusOK, "v1", map[string]string{"Cache-Control": "max-age=3600", "ETag": "e1"}), nil
			case 2:
				if got := req.Header.Get("If-None-Match"); got != "e1" {
					t.Errorf("If-None-Match = %q, want e1", got)
				}
				return pd06aResp(http.StatusOK, "v2", map[string]string{"Cache-Control": "max-age=3600", "ETag": "e2"}), nil
			default:
				t.Errorf("unexpected origin call %d", call)
				return pd06aResp(http.StatusInternalServerError, "boom", nil), nil
			}
		}}
		pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin, "v1")
		req := pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip")
		req.Header.Set("Cache-Control", "no-cache")
		resp, body, err := pd06aRTT(t, eng, req, origin)
		if err != nil {
			t.Fatalf("no-cache GET: %v", err)
		}
		if resp.StatusCode != http.StatusOK || body != "v2" || resp.Header.Get("X-Cloudflared-Cache") != "MISS" {
			t.Fatalf("no-cache 200 GET status=%d body=%q cache=%q, want 200 v2 MISS", resp.StatusCode, body, resp.Header.Get("X-Cloudflared-Cache"))
		}
		// The replacement is stored: a plain follow-up HITs the new object.
		resp2, body2, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin)
		if err != nil {
			t.Fatalf("follow-up GET: %v", err)
		}
		if body2 != "v2" || resp2.Header.Get("X-Cloudflared-Cache") != "HIT" || resp2.Header.Get("ETag") != "e2" {
			t.Fatalf("follow-up GET body=%q cache=%q etag=%q, want v2 HIT e2", body2, resp2.Header.Get("X-Cloudflared-Cache"), resp2.Header.Get("ETag"))
		}
		if got := origin.count(); got != 2 {
			t.Fatalf("origin calls = %d, want 2", got)
		}
	})

	t.Run("origin 5xx is passed through, old object not served", func(t *testing.T) {
		st, _ := t5NewStore(t, newStoreFS(), t5Limits())
		now := t4cNow
		eng := t6Engine(t, st, &now)
		origin := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
			switch call {
			case 1:
				return pd06aResp(http.StatusOK, "v1", map[string]string{"Cache-Control": "max-age=3600", "ETag": "e1"}), nil
			case 2:
				return pd06aResp(http.StatusInternalServerError, "server-error", nil), nil
			default:
				t.Errorf("unexpected origin call %d", call)
				return pd06aResp(http.StatusInternalServerError, "boom", nil), nil
			}
		}}
		pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin, "v1")
		req := pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip")
		req.Header.Set("Cache-Control", "no-cache")
		resp, body, err := pd06aRTT(t, eng, req, origin)
		if err != nil {
			t.Fatalf("no-cache GET: %v", err)
		}
		if resp.StatusCode != http.StatusInternalServerError || body != "server-error" {
			t.Fatalf("no-cache 5xx GET status=%d body=%q, want the origin error passed through, never the stored body", resp.StatusCode, body)
		}
		if got := resp.Header.Get("X-Cloudflared-Cache"); got != "MISS" {
			t.Fatalf("no-cache 5xx GET cache status = %q, want MISS", got)
		}
		if got := origin.count(); got != 2 {
			t.Fatalf("origin calls = %d, want 2", got)
		}
	})

	t.Run("case and whitespace and unknown directives", func(t *testing.T) {
		st, _ := t5NewStore(t, newStoreFS(), t5Limits())
		now := t4cNow
		eng := t6Engine(t, st, &now)
		origin := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
			switch call {
			case 1:
				return pd06aResp(http.StatusOK, "v1", map[string]string{"Cache-Control": "max-age=3600", "ETag": "e1"}), nil
			case 2:
				if got := req.Header.Get("If-None-Match"); got != "e1" {
					t.Errorf("If-None-Match = %q, want e1", got)
				}
				return pd06aResp(http.StatusNotModified, "", map[string]string{"ETag": "e1"}), nil
			default:
				t.Errorf("unexpected origin call %d", call)
				return pd06aResp(http.StatusInternalServerError, "boom", nil), nil
			}
		}}
		pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin, "v1")
		req := pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip")
		req.Header.Set("Cache-Control", "  NO-CACHE ,  x-unknown=1 ")
		resp, body, err := pd06aRTT(t, eng, req, origin)
		if err != nil {
			t.Fatalf("no-cache GET: %v", err)
		}
		if resp.StatusCode != http.StatusOK || body != "v1" || resp.Header.Get("X-Cloudflared-Cache") != "HIT" {
			t.Fatalf("normalized no-cache GET status=%d body=%q cache=%q, want 200 v1 HIT", resp.StatusCode, body, resp.Header.Get("X-Cloudflared-Cache"))
		}
	})

	t.Run("no-store takes precedence over no-cache", func(t *testing.T) {
		st, _ := t5NewStore(t, newStoreFS(), t5Limits())
		now := t4cNow
		eng := t6Engine(t, st, &now)
		origin := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
			switch call {
			case 1:
				return pd06aResp(http.StatusOK, "v1", map[string]string{"Cache-Control": "max-age=3600", "ETag": "e1"}), nil
			case 2:
				if req.Header.Get("If-None-Match") != "" {
					t.Errorf("no-store request must bypass without revalidation, got If-None-Match=%q", req.Header.Get("If-None-Match"))
				}
				return pd06aResp(http.StatusOK, "direct", nil), nil
			default:
				t.Errorf("unexpected origin call %d", call)
				return pd06aResp(http.StatusInternalServerError, "boom", nil), nil
			}
		}}
		pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin, "v1")
		req := pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip")
		req.Header.Set("Cache-Control", "no-cache, no-store")
		resp, body, err := pd06aRTT(t, eng, req, origin)
		if err != nil {
			t.Fatalf("no-store+no-cache GET: %v", err)
		}
		if resp.StatusCode != http.StatusOK || body != "direct" || resp.Header.Get("X-Cloudflared-Cache") != "BYPASS" {
			t.Fatalf("no-store+no-cache GET status=%d body=%q cache=%q, want 200 direct BYPASS (no-store semantics unchanged)", resp.StatusCode, body, resp.Header.Get("X-Cloudflared-Cache"))
		}
		if got := origin.count(); got != 2 {
			t.Fatalf("origin calls = %d, want 2", got)
		}
	})
}
