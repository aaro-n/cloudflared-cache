package cache

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// t6Engine builds an enabled engine with a mutable clock. The store shares the
// same clock as the engine so freshness decisions are deterministic.
func t6Engine(t *testing.T, st *store, now *time.Time) *Engine {
	t.Helper()
	eng := t5Engine(t, st, DurabilityNone)
	eng.now = func() time.Time { return *now }
	return eng
}

// t6NewStore builds a recovered store over a caller-supplied layout so a test
// can simulate a restart against the same directory.
func t6NewStore(t *testing.T, layout objectLayout) *store {
	t.Helper()
	st := newStoreWithLimits(layout, newStoreFS(), func() time.Time { return t4cNow }, t5Limits())
	if err := st.recover(t.Context()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	return st
}

func t6Req(method, path, ae string) *http.Request {
	req, _ := http.NewRequest(method, "https://example.com"+path, nil)
	req.Host = "example.com"
	if ae != "" {
		req.Header.Set("Accept-Encoding", ae)
	}
	return req
}

type t6Origin struct {
	build func() *http.Response
	calls int32
}

func (o *t6Origin) RoundTrip(*http.Request) (*http.Response, error) {
	atomic.AddInt32(&o.calls, 1)
	return o.build(), nil
}

func (o *t6Origin) count() int { return int(atomic.LoadInt32(&o.calls)) }

type t6AEBodyOrigin struct {
	bodies map[string]string
	calls  int32
}

func (o *t6AEBodyOrigin) RoundTrip(r *http.Request) (*http.Response, error) {
	atomic.AddInt32(&o.calls, 1)
	ae := r.Header.Get("Accept-Encoding")
	body := o.bodies[ae]
	if body == "" {
		body = "unexpected-" + ae
	}
	return t5Response(body, nil), nil
}

func (o *t6AEBodyOrigin) count() int { return int(atomic.LoadInt32(&o.calls)) }

func t6RoundTrip(t *testing.T, eng *Engine, req *http.Request, origin Origin) (*http.Response, string) {
	t.Helper()
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close body: %v", err)
	}
	return resp, string(body)
}

func TestT6SecondRequestHitsWithoutOrigin(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	_, body1 := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body1 != "hello" {
		t.Fatalf("first body = %q", body1)
	}
	_, body2 := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body2 != "hello" {
		t.Fatalf("second body = %q", body2)
	}
	if got := origin.count(); got != 1 {
		t.Fatalf("origin calls = %d, want 1 (second request must HIT)", got)
	}
}

func TestT6HitSynthesizesHeadersAndAge(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	now = t4cNow.Add(10 * time.Minute)
	resp, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body != "hello" {
		t.Fatalf("hit body = %q", body)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Length"); got != "5" {
		t.Fatalf("Content-Length header = %q", got)
	}
	if resp.ContentLength != 5 {
		t.Fatalf("ContentLength = %d", resp.ContentLength)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/css" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := resp.Header.Get("Age"); got != "600" {
		t.Fatalf("Age = %q, want 600", got)
	}
	if origin.count() != 1 {
		t.Fatalf("origin calls = %d, want 1", origin.count())
	}
}

func TestT6ExpiredObjectMisses(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	now = t4cNow.Add(2 * time.Hour) // TTL is one hour.
	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if got := origin.count(); got != 2 {
		t.Fatalf("origin calls = %d, want 2 (expired object must MISS)", got)
	}
}

func TestT6NoCacheObjectIsNotServedWithoutValidation(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response {
		return t5Response("hello", func(r *http.Response) { r.Header.Set("Cache-Control", "no-cache") })
	}}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if st.index.len() != 1 {
		t.Fatalf("no-cache response should still be stored, index len = %d", st.index.len())
	}
	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if got := origin.count(); got != 2 {
		t.Fatalf("origin calls = %d, want 2 (no-cache must not be served unvalidated)", got)
	}
}

func TestT6ClientConditionalBypassesHit(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	req := t6Req(http.MethodGet, "/assets/app.css", "gzip")
	req.Header.Set("If-None-Match", `"v1"`)
	t6RoundTrip(t, eng, req, origin)
	if got := origin.count(); got != 2 {
		t.Fatalf("origin calls = %d, want 2 (conditional request must bypass HIT)", got)
	}
}

func TestT6HeadIsNotServedFromCache(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response {
		return t5Response("hello", func(r *http.Response) { r.Body = io.NopCloser(strings.NewReader("")) })
	}}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	t6RoundTrip(t, eng, t6Req(http.MethodHead, "/assets/app.css", "gzip"), origin)
	if got := origin.count(); got != 2 {
		t.Fatalf("origin calls = %d, want 2 (HEAD must not read cache)", got)
	}
}

func TestT6VariantIsolation(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	bodies := map[string]string{"gzip": "gzip-body", "br": "br-body"}
	origin := &t6AEBodyOrigin{bodies: bodies}

	var ids []objectIdentity
	for _, ae := range []string{"gzip", "br"} {
		ids = append(ids, t6RequestIdentity(t, eng, t6Req(http.MethodGet, "/assets/app.css", ae)))
	}
	if ids[0] == ids[1] {
		t.Fatal("different AE variants must have distinct object identities")
	}

	for _, ae := range []string{"gzip", "br"} {
		resp, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", ae), origin)
		if body != bodies[ae] {
			t.Fatalf("ae=%s first body = %q, want %q", ae, body, bodies[ae])
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ae=%s first status = %d", ae, resp.StatusCode)
		}
		if got := resp.Header.Get("X-Cloudflared-Cache"); got != "MISS" {
			t.Fatalf("ae=%s first status header = %q, want MISS", ae, got)
		}
		if got := resp.Header.Get("Content-Type"); got != "text/css" {
			t.Fatalf("ae=%s first Content-Type = %q", ae, got)
		}
	}
	if got := origin.count(); got != 2 {
		t.Fatalf("origin calls = %d, want 2 (different AE variants must not share)", got)
	}
	if got := st.objectCount(); got != 2 {
		t.Fatalf("object count = %d, want 2", got)
	}

	for _, ae := range []string{"gzip", "br"} {
		resp, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", ae), origin)
		if body != bodies[ae] {
			t.Fatalf("ae=%s second body = %q, want %q", ae, body, bodies[ae])
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ae=%s second status = %d", ae, resp.StatusCode)
		}
		if got := resp.Header.Get("X-Cloudflared-Cache"); got != "HIT" {
			t.Fatalf("ae=%s second status header = %q, want HIT", ae, got)
		}
		if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len(bodies[ae])) {
			t.Fatalf("ae=%s second Content-Length = %q, want %d", ae, got, len(bodies[ae]))
		}
		if resp.ContentLength != int64(len(bodies[ae])) {
			t.Fatalf("ae=%s second ContentLength = %d, want %d", ae, resp.ContentLength, len(bodies[ae]))
		}
		if got := resp.Header.Get("Content-Type"); got != "text/css" {
			t.Fatalf("ae=%s second Content-Type = %q", ae, got)
		}
		if !headerHasKey(resp.Header, "Age") {
			t.Fatalf("ae=%s second response must include Age", ae)
		}
	}
	if got := origin.count(); got != 2 {
		t.Fatalf("origin calls after HIT = %d, want 2", got)
	}
	if got := st.objectCount(); got != 2 {
		t.Fatalf("object count after HIT = %d, want 2", got)
	}
}

func TestT6ConcurrentMissSingleOrigin(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	const n = 100
	start := make(chan struct{})
	var wg sync.WaitGroup
	bodies := make([]string, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := t6Req(http.MethodGet, "/assets/app.css", "gzip")
			<-start
			resp, err := eng.RoundTrip(req, origin)
			if err != nil {
				errs[i] = err
				return
			}
			b, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if err != nil {
				errs[i] = err
				return
			}
			bodies[i] = string(b)
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
	}
	if got := origin.count(); got != 1 {
		t.Fatalf("origin calls = %d, want 1 for %d concurrent same-key misses", got, n)
	}
	for i, b := range bodies {
		if b != "hello" {
			t.Fatalf("goroutine %d body = %q", i, b)
		}
	}
}

func TestT6HitCloseReleasesReadRef(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	st.mu.RLock()
	refs := len(st.readRefs)
	st.mu.RUnlock()
	if refs != 0 {
		t.Fatalf("read references leaked after HIT close: %d entries", refs)
	}
}

func TestT6RestartStillHits(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st1 := t6NewStore(t, layout)
	now := t4cNow
	eng1 := t6Engine(t, st1, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	t6RoundTrip(t, eng1, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	st2 := t6NewStore(t, layout)
	eng2 := t6Engine(t, st2, &now)
	_, body := t6RoundTrip(t, eng2, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body != "hello" {
		t.Fatalf("hit-after-restart body = %q", body)
	}
	if got := origin.count(); got != 1 {
		t.Fatalf("origin calls = %d, want 1 (restored object must HIT)", got)
	}
}
