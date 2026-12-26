package cache

// PD-06A fault injection (RFC 9111 section 4.4). When target-URI invalidation
// cannot complete, a stored response that the origin already invalidated must
// not remain serviceable as an ordinary fresh object, and restart recovery
// must not resurrect it. Section 4.4 allows "delete" or "mark invalid (cannot
// be reused without successful revalidation)"; the assertions below accept
// either family and reject only the fresh-HIT-resurrection outcome. These
// tests define the contract before any production change (Phase B, TDD).

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"testing"
)

// pd06aFailRemoveOnce makes the next fs.remove of one exact path fail once,
// then restores normal behavior. The first remove of a stored metadata path
// after a fill is the PD-06A invalidation delete; later removes (retirement
// retries after a re-fill, recovery cleanup) must keep working.
func pd06aFailRemoveOnce(st *store, target string) {
	orig := st.fs.remove
	fired := false
	st.fs.remove = func(path string) error {
		if !fired && path == target {
			fired = true
			return errT4DInjected
		}
		return orig(path)
	}
}

// INV-04: a metadata delete failure during PD-06A invalidation must not leave
// the invalidated object serving as an ordinary fresh HIT.
func TestPD06AInvalidationMetadataFailureNoStaleHIT(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	seed := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v1", map[string]string{"Cache-Control": "max-age=3600"}), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")
	pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")

	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	pd06aFailRemoveOnce(st, paths.Metadata)

	// The unsafe request itself must stay unaffected by the invalidation
	// failure (D55 Best-Effort): BYPASS, response delivered, no error.
	unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "posted", nil), nil
	}}
	postResp, postBody, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin)
	if err != nil {
		t.Fatalf("POST roundtrip: %v", err)
	}
	if postResp.StatusCode != http.StatusOK || postBody != "posted" {
		t.Fatalf("POST status=%d body=%q, want 200 posted", postResp.StatusCode, postBody)
	}
	if got := postResp.Header.Get("X-Cloudflared-Cache"); got != "BYPASS" {
		t.Fatalf("POST cache status = %q, want BYPASS", got)
	}

	// The invalidated object must not serve as an ordinary fresh HIT. Both
	// RFC-permitted fix families satisfy this with an unconditional origin:
	// delete -> plain MISS; mark-invalid -> conditional revalidation that the
	// origin answers with 200 -> replacement MISS.
	after := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v2", map[string]string{"Cache-Control": "max-age=3600"}), nil
	}}
	resp, body, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), after)
	if err != nil {
		t.Fatalf("GET after failed invalidation: %v", err)
	}
	if got := resp.Header.Get("X-Cloudflared-Cache"); got == "HIT" && body == "v1" {
		t.Fatalf("invalidated object served as ordinary fresh HIT after invalidation failure (RFC 9111 4.4): status=HIT body=%q", body)
	}
	if body != "v2" {
		t.Fatalf("GET after failed invalidation body=%q, want fresh origin value %q", body, "v2")
	}
	if got := after.count(); got != 1 {
		t.Fatalf("origin calls = %d, want 1 (origin must be consulted)", got)
	}
}

// INV-04, partial variant failure: when only some variants of the target URI
// fail to delete, the failed variant must not keep serving stale either.
func TestPD06AInvalidationMetadataFailurePartialVariant(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	bodies := map[string]string{"gzip": "gzip-v1", "br": "br-v1"}
	seed := &pd06aOrigin{fn: func(req *http.Request, _ int) (*http.Response, error) {
		body := bodies[req.Header.Get("Accept-Encoding")]
		return pd06aResp(http.StatusOK, body, map[string]string{"Cache-Control": "max-age=3600"}), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "gzip-v1")
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "br"), seed, "br-v1")
	pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "br"), seed, "br-v1")

	idBr := t6RequestIdentity(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "br"))
	metaBr, err := layout.metadataPath(idBr)
	if err != nil {
		t.Fatalf("metadata path: %v", err)
	}
	pd06aFailRemoveOnce(st, metaBr)

	unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "posted", nil), nil
	}}
	if _, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin); err != nil {
		t.Fatalf("POST roundtrip: %v", err)
	}

	// The variant whose metadata delete failed must not serve its stale body.
	afterBodies := map[string]string{"gzip": "gzip-v2", "br": "br-v2"}
	after := &pd06aOrigin{fn: func(req *http.Request, _ int) (*http.Response, error) {
		body := afterBodies[req.Header.Get("Accept-Encoding")]
		return pd06aResp(http.StatusOK, body, map[string]string{"Cache-Control": "max-age=3600"}), nil
	}}
	resp, body, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "br"), after)
	if err != nil {
		t.Fatalf("GET br after failed invalidation: %v", err)
	}
	if got := resp.Header.Get("X-Cloudflared-Cache"); got == "HIT" && body == "br-v1" {
		t.Fatalf("variant with failed metadata delete served as ordinary fresh HIT (RFC 9111 4.4): status=HIT body=%q", body)
	}
	if body != "br-v2" {
		t.Fatalf("GET br after failed invalidation body=%q, want fresh origin value %q", body, "br-v2")
	}
}

// INV-05: a body delete failure happens after the index entry is gone, so the
// object must never return to a serviceable state; the leaked body is a disk
// retry concern, not a correctness one. This pins current behavior (expected
// to pass).
func TestPD06AInvalidationBodyDeleteFailureNoReservice(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	seed := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v1", map[string]string{"Cache-Control": "max-age=3600"}), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")
	pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")

	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	pd06aFailRemoveOnce(st, paths.Body)

	unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "posted", nil), nil
	}}
	if _, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin); err != nil {
		t.Fatalf("POST roundtrip: %v", err)
	}
	if got := st.objectCount(); got != 0 {
		t.Fatalf("object count after invalidation = %d, want 0 (index must be gone even when the body delete fails)", got)
	}

	after := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v2", map[string]string{"Cache-Control": "max-age=3600"}), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), after, "v2")

	// Restart: the old object's metadata is gone, so recovery registers only
	// the replacement fill; the invalidated generation must not come back as an
	// extra entry or as stale content.
	st2 := t6NewStore(t, layout)
	if got := st2.objectCount(); got != 1 {
		t.Fatalf("recovered object count = %d, want 1 (only the replacement fill)", got)
	}
	eng2 := t6Engine(t, st2, &now)
	pd06aCacheHit(t, eng2, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), after, "v2")
	if got := after.count(); got != 1 {
		t.Fatalf("origin calls = %d, want 1 (recovered replacement must HIT without origin)", got)
	}
}

// INV-04 (mark-write failure): when the disk refuses both the persisted
// mark rewrite and the metadata delete, the in-memory index mark must still
// keep the invalidated variant from serving as an ordinary fresh HIT in
// this process. Restart after such a total write failure is a documented
// residual window (see docs/review/findings.md F-022 / PD-06A notes): it
// requires the disk to reject every operation, including the deletes.
func TestPD06AInvalidationMarkWriteFailureStillBlocksFreshHIT(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	seed := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v1", map[string]string{"Cache-Control": "max-age=3600", "ETag": "v1-etag"}), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")
	pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")

	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	origCreateTemp := st.fs.createTemp
	origRemove := st.fs.remove
	failMarkWrite := true
	failMetaRemove := true
	st.fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if failMarkWrite && pattern == "meta-*.meta" {
			return nil, errT4DInjected
		}
		return origCreateTemp(dir, pattern)
	}
	st.fs.remove = func(path string) error {
		if failMetaRemove && path == paths.Metadata {
			return errT4DInjected
		}
		return origRemove(path)
	}

	unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "posted", nil), nil
	}}
	if _, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin); err != nil {
		t.Fatalf("POST roundtrip: %v", err)
	}

	after := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
		if call == 1 && req.Header.Get("If-None-Match") == "" && req.Header.Get("If-Modified-Since") == "" {
			t.Errorf("marked variant must revalidate conditionally, got an unconditional request")
		}
		return pd06aResp(http.StatusOK, "v2", map[string]string{"Cache-Control": "max-age=3600", "ETag": "v2-etag"}), nil
	}}
	resp, body, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), after)
	if err != nil {
		t.Fatalf("GET after double invalidation failure: %v", err)
	}
	if got := resp.Header.Get("X-Cloudflared-Cache"); got == "HIT" && body == "v1" {
		t.Fatalf("invalidated object served as ordinary fresh HIT despite the in-memory mark (RFC 9111 4.4): status=HIT body=%q", body)
	}
	if body != "v2" {
		t.Fatalf("GET after double invalidation failure body=%q, want fresh origin value %q", body, "v2")
	}
}

// P1a reader-barrier proof: while a multi-variant invalidation is stalled
// mid-pass (per-variant metadata I/O), a concurrent GET on a variant whose
// pass has not run yet must not be served the old fresh body. The barrier
// marks every indexed variant non-serviceable in the same critical section
// that advances the fence, so the window cannot exist.
func TestPD06AInvalidationBarrierBlocksUnmarkedVariants(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	bodies := map[string]string{"gzip": "gzip-v1", "br": "br-v1"}
	seed := &pd06aOrigin{fn: func(req *http.Request, _ int) (*http.Response, error) {
		body := bodies[req.Header.Get("Accept-Encoding")]
		return pd06aResp(http.StatusOK, body, map[string]string{"Cache-Control": "max-age=3600"}), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "gzip-v1")
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "br"), seed, "br-v1")

	// Stall the first metadata mark rewrite so the per-variant pass is blocked
	// while the fence (and, with the barrier, the index marks) are already in
	// place. Only the first meta temp creation is gated; later publishes pass
	// (a sync.Once would serialize every later caller behind the stall).
	entered := make(chan struct{})
	release := make(chan struct{})
	var gateMu sync.Mutex
	gated := false
	origCreateTemp := st.fs.createTemp
	st.fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if pattern == "meta-*.meta" {
			gateMu.Lock()
			if gated {
				gateMu.Unlock()
			} else {
				gated = true
				gateMu.Unlock()
				close(entered)
				<-release
			}
		}
		return origCreateTemp(dir, pattern)
	}

	postDone := make(chan error, 1)
	go func() {
		unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
			return pd06aResp(http.StatusOK, "posted", nil), nil
		}}
		resp, err := eng.RoundTrip(pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin)
		if err == nil {
			_, err = io.ReadAll(resp.Body)
			if err == nil {
				err = resp.Body.Close()
			}
		}
		postDone <- err
	}()
	<-entered

	// The invalidation is stalled inside its first variant's mark rewrite.
	// Neither variant may be served fresh from cache right now.
	afterBodies := map[string]string{"gzip": "gzip-v2", "br": "br-v2"}
	probe := &pd06aOrigin{fn: func(req *http.Request, _ int) (*http.Response, error) {
		body := afterBodies[req.Header.Get("Accept-Encoding")]
		return pd06aResp(http.StatusOK, body, map[string]string{"Cache-Control": "max-age=3600"}), nil
	}}
	for _, ae := range []string{"gzip", "br"} {
		resp, body, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", ae), probe)
		if err != nil {
			t.Fatalf("probe GET %s while invalidation stalled: %v", ae, err)
		}
		if got := resp.Header.Get("X-Cloudflared-Cache"); got == "HIT" && body == bodies[ae] {
			t.Fatalf("variant %s served old fresh body while its invalidation was in progress (reader barrier missing)", ae)
		}
		if body != afterBodies[ae] {
			t.Fatalf("probe GET %s body=%q, want fresh origin value %q", ae, body, afterBodies[ae])
		}
	}

	close(release)
	if err := <-postDone; err != nil {
		t.Fatalf("background POST: %v", err)
	}
	// Post-release state is order-dependent (the stalled variant was removed,
	// the other was replaced by its probe): the first GET must never serve a
	// stale body; only the second GET must HIT both fresh replacements.
	for _, ae := range []string{"gzip", "br"} {
		_, body, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", ae), probe)
		if err != nil {
			t.Fatalf("post-release GET %s: %v", ae, err)
		}
		if body != afterBodies[ae] {
			t.Fatalf("post-release GET %s body=%q, want %q", ae, body, afterBodies[ae])
		}
	}
	for _, ae := range []string{"gzip", "br"} {
		pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", ae), probe, afterBodies[ae])
	}
	if got := st.objectCount(); got != 2 {
		t.Fatalf("object count after stalled invalidation and replacements = %d, want 2", got)
	}
	t5RequireTmpEmpty(t, layout)
}

// P1b double-failure salvage proof: when the disk refuses both the persisted
// mark rewrite and the metadata delete, the pinned generation's body is
// removed so the object stays physically incomplete. In-process the index
// mark already blocks reuse; after a restart the leftover metadata
// re-registers an entry whose body is missing, and the first use invalidates
// it instead of serving the old body.
func TestPD06AInvalidationDoubleFailureSalvagesBody(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	seed := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v1", map[string]string{"Cache-Control": "max-age=3600", "ETag": "v1-etag"}), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")
	pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")

	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	origCreateTemp := st.fs.createTemp
	origRemove := st.fs.remove
	st.fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if pattern == "meta-*.meta" {
			return nil, errT4DInjected
		}
		return origCreateTemp(dir, pattern)
	}
	st.fs.remove = func(path string) error {
		if path == paths.Metadata {
			return errT4DInjected
		}
		return origRemove(path)
	}

	unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "posted", nil), nil
	}}
	postResp, postBody, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin)
	if err != nil {
		t.Fatalf("POST roundtrip: %v", err)
	}
	if postResp.StatusCode != http.StatusOK || postBody != "posted" || postResp.Header.Get("X-Cloudflared-Cache") != "BYPASS" {
		t.Fatalf("POST status=%d body=%q cache=%q, want 200 posted BYPASS", postResp.StatusCode, postBody, postResp.Header.Get("X-Cloudflared-Cache"))
	}

	// Salvage: the invalidated generation's body must be gone; the metadata
	// file is the leftover that cannot be marked or deleted.
	if _, err := os.Stat(paths.Body); !os.IsNotExist(err) {
		t.Fatalf("body must be salvaged after double I/O failure (stat err=%v)", err)
	}
	if _, err := os.Stat(paths.Metadata); err != nil {
		t.Fatalf("precondition: metadata must still exist after the double failure: %v", err)
	}

	// In-process: the old body must not be served even though the disk kept
	// an unmarked metadata file.
	after := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v2", map[string]string{"Cache-Control": "max-age=3600", "ETag": "v2-etag"}), nil
	}}
	resp, body, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), after)
	if err != nil {
		t.Fatalf("GET after double failure: %v", err)
	}
	if resp.Header.Get("X-Cloudflared-Cache") == "HIT" && body == "v1" {
		t.Fatalf("invalidated object served as fresh HIT after double I/O failure")
	}
	if body != "v2" {
		t.Fatalf("GET after double failure body=%q, want v2", body)
	}

	// Restart with a healthy filesystem: the leftover metadata re-registers a
	// fresh-looking entry, but its body is gone, so the first use must
	// invalidate it and serve from the origin, never the old body.
	st2 := t6NewStore(t, layout)
	eng2 := t6Engine(t, st2, &now)
	after2 := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v3", map[string]string{"Cache-Control": "max-age=3600", "ETag": "v3-etag"}), nil
	}}
	resp2, body2, err := pd06aRTT(t, eng2, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), after2)
	if err != nil {
		t.Fatalf("GET after restart: %v", err)
	}
	if body2 != "v3" {
		t.Fatalf("GET after restart body=%q, want v3 (salvaged object must never resurrect)", body2)
	}
	if resp2.Header.Get("X-Cloudflared-Cache") == "HIT" && body2 == "v1" {
		t.Fatalf("restart served the salvaged old body as fresh HIT")
	}
}

// INV-06: a metadata delete failure leaves the file on disk, so restart
// recovery must not re-register the invalidated object as an ordinary fresh
// entry. Recovery-driven resurrection is a correctness defect; both fix
// families (delete-first, or persist a must-revalidate state) satisfy the
// assertion below with an unconditional origin.
func TestPD06AInvalidationFailureRestartDoesNotResurrect(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	seed := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v1", map[string]string{"Cache-Control": "max-age=3600"}), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")
	pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")

	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	pd06aFailRemoveOnce(st, paths.Metadata)

	unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "posted", nil), nil
	}}
	if _, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin); err != nil {
		t.Fatalf("POST roundtrip: %v", err)
	}
	if _, err := os.Stat(paths.Metadata); err != nil {
		t.Fatalf("precondition: metadata must still exist after the failed delete: %v", err)
	}

	st2 := t6NewStore(t, layout)
	eng2 := t6Engine(t, st2, &now)
	after := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v2", map[string]string{"Cache-Control": "max-age=3600"}), nil
	}}
	resp, body, err := pd06aRTT(t, eng2, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), after)
	if err != nil {
		t.Fatalf("GET after restart: %v", err)
	}
	if got := resp.Header.Get("X-Cloudflared-Cache"); got == "HIT" && body == "v1" {
		t.Fatalf("restart recovery resurrected an invalidated object as ordinary fresh HIT (RFC 9111 4.4): status=HIT body=%q", body)
	}
	if body != "v2" {
		t.Fatalf("GET after restart body=%q, want fresh origin value %q", body, "v2")
	}
	if got := after.count(); got != 1 {
		t.Fatalf("origin calls = %d, want 1 (origin must be consulted)", got)
	}
}

// INV-09: when the per-base invalidation token map overflows its 1024-entry
// budget, fencing falls back to the global sequence. The fallback is allowed to
// reject unrelated in-flight fills (conservative), but must keep rejecting
// invalidated state and must not wedge future writes. This pins the designed
// fallback and is expected to pass.
func TestPD06ABaseInvalidationOverflowGlobalFallback(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	origin := &pd06aOrigin{fn: func(req *http.Request, _ int) (*http.Response, error) {
		switch req.URL.Path {
		case "/assets/a.css":
			return pd06aResp(http.StatusOK, "a-body", map[string]string{"Cache-Control": "max-age=3600"}), nil
		case "/assets/b.css":
			return pd06aResp(http.StatusOK, "b-body", map[string]string{"Cache-Control": "max-age=3600"}), nil
		default:
			t.Errorf("unexpected origin path %q", req.URL.Path)
			return pd06aResp(http.StatusInternalServerError, "boom", nil), nil
		}
	}}
	ctx := context.Background()

	// Phase 1: an in-flight MISS on base A survives unrelated per-base
	// invalidations while the token map is still active.
	respA, err := eng.RoundTrip(pd06aReq(t, http.MethodGet, "example.com", "/assets/a.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("in-flight GET a: %v", err)
	}
	for i := 1; i <= baseInvalidationLimit; i++ {
		if err := st.invalidateBaseKey(ctx, fmt.Sprintf("%064x", i)); err != nil {
			t.Fatalf("fill invalidation %d: %v", i, err)
		}
	}
	bodyA := pd06aReadInFlight(t, respA)
	if bodyA != "a-body" {
		t.Fatalf("in-flight a body = %q, want a-body", bodyA)
	}
	if got := st.objectCount(); got != 1 {
		t.Fatalf("object count after unrelated invalidations = %d, want 1 (per-base tokens must not reject unrelated fills)", got)
	}

	// Phase 2: the 1025th new base overflows the map; the global fallback
	// conservatively rejects an unrelated in-flight fill.
	respB, err := eng.RoundTrip(pd06aReq(t, http.MethodGet, "example.com", "/assets/b.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("in-flight GET b: %v", err)
	}
	if err := st.invalidateBaseKey(ctx, fmt.Sprintf("%064x", baseInvalidationLimit+1)); err != nil {
		t.Fatalf("overflow invalidation: %v", err)
	}
	bodyB := pd06aReadInFlight(t, respB)
	if bodyB != "b-body" {
		t.Fatalf("in-flight b body = %q, want b-body (client response is unaffected)", bodyB)
	}
	if got := st.objectCount(); got != 1 {
		t.Fatalf("object count after overflow fallback = %d, want 1 (in-flight fill must be conservatively rejected)", got)
	}
	t5RequireTmpEmpty(t, layout)

	// Phase 3: writes that start after the overflow still commit.
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/b.css", "gzip"), origin, "b-body")
	if got := st.objectCount(); got != 2 {
		t.Fatalf("object count after post-overflow fill = %d, want 2", got)
	}
}

func pd06aReadInFlight(t *testing.T, resp *http.Response) string {
	t.Helper()
	if resp == nil || resp.Body == nil {
		return ""
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read in-flight body: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close in-flight body: %v", err)
	}
	return string(body)
}
