package cache

// RFC 9111 section 4.3.5: a cache SHOULD update or invalidate each of its
// stored GET responses when it receives a 200 response to an inbound HEAD
// request. The v1 scope intentionally does neither (a SHOULD-level
// simplification, documented as Intentionally Unsupported): HEAD never reads
// or writes the store and never mutates a stored GET object. This test pins
// that simplification so a future implementation of the SHOULD does not
// silently change behavior without a decision.

import (
	"net/http"
	"testing"
)

func TestHeadDoesNotAlterStoredGETMetadata(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	origin := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
		switch call {
		case 1:
			if req.Method != http.MethodGet {
				t.Errorf("call 1 method = %q, want GET", req.Method)
			}
			return pd06aResp(http.StatusOK, "v1", map[string]string{
				"Cache-Control": "max-age=3600",
				"ETag":          "e1",
			}), nil
		case 2:
			if req.Method != http.MethodHead {
				t.Errorf("call 2 method = %q, want HEAD", req.Method)
			}
			// A HEAD response whose headers differ from the stored object.
			// The v1 simplification must not merge any of this into the store.
			return pd06aResp(http.StatusOK, "", map[string]string{
				"Cache-Control": "max-age=1",
				"ETag":          "e2",
			}), nil
		default:
			t.Errorf("stored GET must still HIT after HEAD, origin call %d must not happen", call)
			return pd06aResp(http.StatusInternalServerError, "boom", nil), nil
		}
	}}

	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin, "v1")
	before := f8SingleEntry(t, st)
	metaBefore, err := st.readMetadata(before.Identity)
	if err != nil {
		t.Fatalf("read metadata before HEAD: %v", err)
	}

	// HEAD bypasses the store: forwarded, answered, never cached.
	headResp, headBody, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodHead, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("HEAD roundtrip: %v", err)
	}
	if headResp.StatusCode != http.StatusOK || headBody != "" {
		t.Fatalf("HEAD status=%d body=%q, want 200 empty", headResp.StatusCode, headBody)
	}
	if got := headResp.Header.Get("X-Cloudflared-Cache"); got != "BYPASS" {
		t.Fatalf("HEAD cache status = %q, want BYPASS", got)
	}

	// The stored GET object is untouched, byte for byte.
	after := f8SingleEntry(t, st)
	if after.Identity != before.Identity || after.Generation != before.Generation {
		t.Fatalf("entry changed across HEAD: %+v -> %+v", before, after)
	}
	metaAfter, err := st.readMetadata(after.Identity)
	if err != nil {
		t.Fatalf("read metadata after HEAD: %v", err)
	}
	if metaAfter.ETag != "e1" {
		t.Fatalf("stored ETag = %q, want e1 (HEAD must not update stored headers)", metaAfter.ETag)
	}
	if metaAfter.BodyLength != metaBefore.BodyLength || metaAfter.Freshness != metaBefore.Freshness {
		t.Fatalf("stored metadata changed across HEAD: %+v -> %+v", metaBefore, metaAfter)
	}

	// The stored object still HITs with its pre-HEAD headers, without origin.
	resp, body, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("GET after HEAD: %v", err)
	}
	if body != "v1" || resp.Header.Get("X-Cloudflared-Cache") != "HIT" {
		t.Fatalf("GET after HEAD body=%q status=%q, want v1 HIT", body, resp.Header.Get("X-Cloudflared-Cache"))
	}
	if got := resp.Header.Get("ETag"); got != "e1" {
		t.Fatalf("HIT ETag = %q, want e1", got)
	}
	if got := origin.count(); got != 2 {
		t.Fatalf("origin calls = %d, want 2 (GET fill + HEAD only)", got)
	}
}
