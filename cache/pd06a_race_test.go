package cache

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPD06AInvalidationFencesMISSBeforeWriteLease(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	pipelineStarted := make(chan struct{})
	releasePipeline := make(chan struct{})
	var startedOnce sync.Once
	eng.pipeline = func(req *http.Request, decision requestDecision, resp *http.Response, in freshnessInput, admissionCfg responseAdmissionConfig, freshnessCfg freshnessConfig) responsePipeline {
		startedOnce.Do(func() { close(pipelineStarted) })
		<-releasePipeline
		return evaluateResponsePipeline(req, decision, resp, in, admissionCfg, freshnessCfg)
	}

	var getCalls int32
	origin := &pd06aOrigin{fn: func(req *http.Request, _ int) (*http.Response, error) {
		if req.Method == http.MethodPost {
			return pd06aResp(http.StatusOK, "accepted", nil), nil
		}
		if atomic.AddInt32(&getCalls, 1) == 1 {
			return pd06aResp(http.StatusOK, "old-body", nil), nil
		}
		return pd06aResp(http.StatusOK, "new-body", nil), nil
	}}

	type getResult struct {
		status string
		body   string
		err    error
	}
	done := make(chan getResult, 1)
	go func() {
		resp, err := eng.RoundTrip(pd06aReq(t, http.MethodGet, "example.com", "/assets/race.css", "gzip"), origin)
		if err != nil {
			done <- getResult{err: err}
			return
		}
		body, readErr := io.ReadAll(resp.Body)
		closeErr := resp.Body.Close()
		if readErr != nil {
			done <- getResult{err: readErr}
			return
		}
		if closeErr != nil {
			done <- getResult{err: closeErr}
			return
		}
		done <- getResult{status: resp.Header.Get("X-Cloudflared-Cache"), body: string(body)}
	}()

	<-pipelineStarted
	postResp, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/race.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST status = %d", postResp.StatusCode)
	}
	close(releasePipeline)
	res := <-done
	if res.err != nil {
		t.Fatalf("GET err: %v", res.err)
	}
	if res.body != "old-body" {
		t.Fatalf("GET body = %q, want old-body", res.body)
	}
	if got := st.objectCount(); got != 0 {
		t.Fatalf("invalidation before write-lease acquisition must fence the MISS, object count = %d", got)
	}
	t5RequireTmpEmpty(t, layout)

	eng.pipeline = nil
	resp2, body2, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/race.css", "gzip"), origin)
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

type pd06aGateReadFile struct {
	storeReadFile
	gateOnce *sync.Once
	started  chan struct{}
	release  chan struct{}
}

func (f *pd06aGateReadFile) Read(p []byte) (int, error) {
	f.gateOnce.Do(func() {
		close(f.started)
		<-f.release
	})
	return f.storeReadFile.Read(p)
}

func TestPD06AInvalidationIsScopedToTargetBaseForInFlightMISS(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	pipelineStarted := make(chan struct{})
	releasePipeline := make(chan struct{})
	var startedOnce sync.Once
	eng.pipeline = func(req *http.Request, decision requestDecision, resp *http.Response, in freshnessInput, admissionCfg responseAdmissionConfig, freshnessCfg freshnessConfig) responsePipeline {
		startedOnce.Do(func() { close(pipelineStarted) })
		<-releasePipeline
		return evaluateResponsePipeline(req, decision, resp, in, admissionCfg, freshnessCfg)
	}

	var getCalls int32
	origin := &pd06aOrigin{fn: func(req *http.Request, _ int) (*http.Response, error) {
		if req.Method == http.MethodPost {
			return pd06aResp(http.StatusOK, "accepted", nil), nil
		}
		if atomic.AddInt32(&getCalls, 1) == 1 {
			return pd06aResp(http.StatusOK, "a-body", nil), nil
		}
		return pd06aResp(http.StatusOK, "unexpected", nil), nil
	}}

	type result struct {
		body string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := eng.RoundTrip(pd06aReq(t, http.MethodGet, "example.com", "/assets/a.css", "gzip"), origin)
		if err != nil {
			done <- result{err: err}
			return
		}
		body, readErr := io.ReadAll(resp.Body)
		closeErr := resp.Body.Close()
		if readErr != nil {
			done <- result{err: readErr}
			return
		}
		if closeErr != nil {
			done <- result{err: closeErr}
			return
		}
		done <- result{body: string(body)}
	}()

	<-pipelineStarted
	postResp, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/other.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST status = %d", postResp.StatusCode)
	}
	close(releasePipeline)
	res := <-done
	if res.err != nil {
		t.Fatalf("GET err: %v", res.err)
	}
	if res.body != "a-body" {
		t.Fatalf("GET body = %q, want a-body", res.body)
	}
	if got := st.objectCount(); got != 1 {
		t.Fatalf("unrelated target invalidation must not fence this MISS, object count = %d", got)
	}

	eng.pipeline = nil
	resp2, body2, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/a.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("second GET: %v", err)
	}
	if resp2.StatusCode != http.StatusOK || body2 != "a-body" {
		t.Fatalf("second GET status=%d body=%q, want 200 a-body", resp2.StatusCode, body2)
	}
	if got := resp2.Header.Get("X-Cloudflared-Cache"); got != "HIT" {
		t.Fatalf("second GET cache status = %q, want HIT", got)
	}
	if got := atomic.LoadInt32(&getCalls); got != 1 {
		t.Fatalf("origin GET calls = %d, want 1", got)
	}
}

func TestPD06AInvalidationFencesInFlight304Refresh(t *testing.T) {
	baseFS := newStoreFS()
	origOpen := baseFS.open
	gateOnce := &sync.Once{}
	readStarted := make(chan struct{})
	releaseRead := make(chan struct{})
	fs := baseFS
	fs.open = func(path string) (storeReadFile, error) {
		f, err := origOpen(path)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(path, ".body") {
			return &pd06aGateReadFile{storeReadFile: f, gateOnce: gateOnce, started: readStarted, release: releaseRead}, nil
		}
		return f, nil
	}

	st, layout := t5NewStore(t, fs, t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	var getCalls int32
	origin := &pd06aOrigin{fn: func(req *http.Request, _ int) (*http.Response, error) {
		if req.Method == http.MethodPost {
			return pd06aResp(http.StatusOK, "accepted", nil), nil
		}
		cur := now.UTC().Format(http.TimeFormat)
		etag := "\"v1\""
		if req.Header.Get("If-None-Match") == etag {
			return pd06aResp(http.StatusNotModified, "", map[string]string{
				"Cache-Control": "max-age=60",
				"ETag":          etag,
				"Date":          cur,
			}), nil
		}
		if atomic.AddInt32(&getCalls, 1) == 1 {
			return pd06aResp(http.StatusOK, "old-body", map[string]string{
				"Cache-Control": "max-age=60",
				"ETag":          etag,
				"Date":          cur,
			}), nil
		}
		return pd06aResp(http.StatusOK, "fresh-body", map[string]string{
			"Cache-Control": "max-age=60",
			"ETag":          etag,
			"Date":          cur,
		}), nil
	}}

	req := pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip")
	resp0, body0, err := pd06aRTT(t, eng, req, origin)
	if err != nil || resp0.StatusCode != http.StatusOK || body0 != "old-body" {
		t.Fatalf("initial GET err=%v status=%v body=%q", err, resp0, body0)
	}
	now = t4cNow.Add(2 * time.Minute)

	type result struct {
		body string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := eng.RoundTrip(pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin)
		if err != nil {
			done <- result{err: err}
			return
		}
		b, readErr := io.ReadAll(resp.Body)
		closeErr := resp.Body.Close()
		if readErr != nil {
			done <- result{err: readErr}
			return
		}
		if closeErr != nil {
			done <- result{err: closeErr}
			return
		}
		done <- result{body: string(b)}
	}()
	<-readStarted

	postResp, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST status = %d", postResp.StatusCode)
	}
	close(releaseRead)
	res := <-done
	if res.err != nil {
		t.Fatalf("revalidation GET err: %v", res.err)
	}
	if res.body != "fresh-body" {
		t.Fatalf("revalidation fallback body = %q, want fresh-body", res.body)
	}
	t5RequireTmpEmpty(t, layout)

	before := origin.count()
	resp1, body1, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("post-invalidation GET: %v", err)
	}
	if resp1.StatusCode != http.StatusOK || body1 != "fresh-body" {
		t.Fatalf("post-invalidation GET status=%d body=%q, want 200 fresh-body", resp1.StatusCode, body1)
	}
	if got := resp1.Header.Get("X-Cloudflared-Cache"); got != "HIT" {
		t.Fatalf("post-invalidation GET cache status = %q, want HIT", got)
	}
	if got := origin.count(); got != before {
		t.Fatalf("origin calls after post-invalidation HIT = %d, want %d", got, before)
	}
}

func TestPD06AInvalidationWithActiveHitReader(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	origin := &pd06aOrigin{fn: func(req *http.Request, _ int) (*http.Response, error) {
		if req.Method == http.MethodPost {
			return pd06aResp(http.StatusOK, "accepted", nil), nil
		}
		return pd06aResp(http.StatusOK, "hello", nil), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin, "hello")

	hitResp, err := eng.RoundTrip(pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("HIT RoundTrip: %v", err)
	}
	if got := hitResp.Header.Get("X-Cloudflared-Cache"); got != "HIT" {
		t.Fatalf("cache status = %q, want HIT", got)
	}
	first := make([]byte, 1)
	if _, err := io.ReadFull(hitResp.Body, first); err != nil {
		t.Fatalf("read first HIT byte: %v", err)
	}
	if string(first) != "h" {
		t.Fatalf("first byte = %q", first)
	}

	postResp, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST status = %d", postResp.StatusCode)
	}
	if got := st.objectCount(); got != 0 {
		t.Fatalf("object count after invalidation with active reader = %d, want 0", got)
	}

	rest, err := io.ReadAll(hitResp.Body)
	if err != nil {
		t.Fatalf("read rest of HIT body: %v", err)
	}
	if err := hitResp.Body.Close(); err != nil {
		t.Fatalf("close HIT body: %v", err)
	}
	if string(rest) != "ello" {
		t.Fatalf("remaining body = %q, want ello", rest)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		st.mu.RLock()
		refs := len(st.readRefs)
		pending := len(st.pendingBodies)
		st.mu.RUnlock()
		if refs == 0 && pending == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("read/pending state leaked: refs=%d pending=%d", refs, pending)
		}
		time.Sleep(time.Millisecond)
	}
	t5RequireTmpEmpty(t, layout)
}
