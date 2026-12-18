package cache

// T6 matrix coverage tests that were previously missing or indirect:
// HIT header filtering, stale+grace, 203, lookup/open invalidation race,
// store state, leader error/uncacheable wakeups, variant concurrency,
// storage immutability, concurrent HIT/MISS/invalidate and panic release.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type t6ScriptedOrigin struct {
	mu           sync.Mutex
	calls        int
	firstStarted chan struct{}
	releaseFirst chan struct{}
	first        func() (*http.Response, error)
	later        func() *http.Response
}

func (o *t6ScriptedOrigin) RoundTrip(*http.Request) (*http.Response, error) {
	o.mu.Lock()
	o.calls++
	call := o.calls
	o.mu.Unlock()
	if call == 1 {
		if o.firstStarted != nil {
			close(o.firstStarted)
		}
		if o.releaseFirst != nil {
			<-o.releaseFirst
		}
		return o.first()
	}
	return o.later(), nil
}

func (o *t6ScriptedOrigin) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls
}

func t6RequestIdentity(t *testing.T, eng *Engine, req *http.Request) objectIdentity {
	t.Helper()
	decision := eng.evaluateRequest(req)
	id, ok := eng.lookupIdentity(req, decision)
	if !ok {
		t.Fatal("request must be cacheable")
	}
	return id
}

func t6WaitForFlightWaiter(t *testing.T, eng *Engine, id objectIdentity, min int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		eng.flight.mu.Lock()
		f := eng.flight.flights[id]
		ok := f != nil && f.waiters >= min
		eng.flight.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("waiter did not join the flight")
		}
		time.Sleep(time.Millisecond)
	}
}

// T6-003: HIT replays only allowlisted headers and never hop-by-hop/proxy or
// origin-internal fields.
func TestT6HitHeaderFilteringEndToEnd(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response {
		return t5Response("hello", func(r *http.Response) {
			r.Header.Set("Cache-Control", "max-age=60")
			r.Header.Set("Connection", "X-Hop")
			r.Header.Set("X-Hop", "secret")
			r.Header.Set("Proxy-Authenticate", "Basic")
			r.Header.Set("X-Origin-Internal", "secret")
		})
	}}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	resp, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body != "hello" {
		t.Fatalf("hit body = %q", body)
	}
	if origin.count() != 1 {
		t.Fatalf("origin calls = %d, want 1", origin.count())
	}
	for _, banned := range []string{"X-Hop", "Proxy-Authenticate", "X-Origin-Internal", "Connection"} {
		if headerHasKey(resp.Header, banned) {
			t.Fatalf("HIT response leaked header %s: %v", banned, resp.Header)
		}
	}
	if got := resp.Header.Get("Content-Type"); got != "text/css" {
		t.Fatalf("Content-Type = %q, want text/css", got)
	}
}

// T6-008: an object inside stale/grace/keep windows is never served by T6.
func TestT6StaleGraceObjectIsNotServed(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	req := t6Req(http.MethodGet, "/assets/app.css", "gzip")
	id := t6RequestIdentity(t, eng, req)

	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire write: %v", err)
	}
	meta := t4dMetadata(t, id, "old")
	meta.Freshness.FreshUntil = now.Add(-time.Minute)
	meta.Freshness.GraceUntil = now.Add(time.Hour)
	meta.Freshness.KeepUntil = now.Add(2 * time.Hour)
	if _, err := st.commitObject(context.Background(), lease, meta, strings.NewReader("old"), 1024, durabilityNone); err != nil {
		lease.release()
		t.Fatalf("commit old: %v", err)
	}
	lease.release()

	origin := &t6Origin{build: func() *http.Response { return t5Response("fresh", nil) }}
	resp, body := t6RoundTrip(t, eng, req, origin)
	if resp.StatusCode != http.StatusOK || body != "fresh" {
		t.Fatalf("resp=%d body=%q, want fresh origin response", resp.StatusCode, body)
	}
	if origin.count() != 1 {
		t.Fatalf("origin calls = %d, want 1 (stale/grace object must not HIT)", origin.count())
	}
}

// T6-009: 203 is served from cache with status and headers preserved.
func TestT6NonAuthoritativeHit(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response {
		return t5Response("hello", func(r *http.Response) {
			r.StatusCode = http.StatusNonAuthoritativeInfo
			r.Status = "203 Non-Authoritative Information"
			r.Header.Set("Cache-Control", "max-age=60")
		})
	}}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	resp, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if resp.StatusCode != http.StatusNonAuthoritativeInfo || body != "hello" {
		t.Fatalf("hit = %d %q, want 203 hello", resp.StatusCode, body)
	}
	if origin.count() != 1 {
		t.Fatalf("origin calls = %d, want 1", origin.count())
	}
}

// T6-010: double Close on a HIT body releases the read reference once.
func TestT6HitDoubleCloseReleasesReadRef(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	resp, err := eng.RoundTrip(t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	buf := make([]byte, 1)
	if _, err := io.ReadFull(resp.Body, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	st.mu.RLock()
	refs := len(st.readRefs)
	st.mu.RUnlock()
	if refs != 0 {
		t.Fatalf("read refs leaked after double close: %d", refs)
	}
}

// T6-012: invalidation between lookup/peek and open must fall back to origin.
func TestT6RequestInvalidatedBetweenPeekAndOpenFallsBackToOrigin(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("old", nil) }}
	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	req := t6Req(http.MethodGet, "/assets/app.css", "gzip")
	id := t6RequestIdentity(t, eng, req)
	hooks := 0
	eng.hitPeekHook = func(got objectIdentity) {
		if got != id {
			return
		}
		hooks++
		if err := st.invalidate(context.Background(), id); err != nil {
			t.Errorf("invalidate in hook: %v", err)
		}
	}
	origin2 := &t6Origin{build: func() *http.Response { return t5Response("fresh", nil) }}
	_, body := t6RoundTrip(t, eng, req, origin2)
	if body != "fresh" {
		t.Fatalf("body = %q, want fresh fallback", body)
	}
	if hooks == 0 {
		t.Fatal("peek/open race hook was not exercised")
	}
	if origin2.count() != 1 {
		t.Fatalf("origin calls = %d, want 1", origin2.count())
	}
}

// T6-013: a store that is not ready or is closed never serves HITs.
func TestT6StoreNotReadyOrClosedBypassesHit(t *testing.T) {
	t.Run("not ready", func(t *testing.T) {
		layout := newObjectLayout(t.TempDir())
		st := newStoreWithLimits(layout, newStoreFS(), func() time.Time { return t4cNow }, t5Limits())
		now := t4cNow
		eng := t6Engine(t, st, &now)
		origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
		_, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
		if body != "hello" || origin.count() != 1 {
			t.Fatalf("body=%q origin=%d, want passthrough", body, origin.count())
		}
		if st.index.len() != 0 {
			t.Fatalf("not-ready store must not write objects: %d", st.index.len())
		}
	})

	t.Run("closed", func(t *testing.T) {
		st, _ := t5NewStore(t, newStoreFS(), t5Limits())
		now := t4cNow
		eng := t6Engine(t, st, &now)
		origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
		t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
		if err := st.shutdown(context.Background()); err != nil {
			t.Fatalf("shutdown: %v", err)
		}
		origin2 := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
		_, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin2)
		if body != "hello" || origin2.count() != 1 {
			t.Fatalf("closed store must passthrough: body=%q origin=%d", body, origin2.count())
		}
	})
}

// T6-032: a leader origin error wakes waiters, which fetch their own origin
// response instead of sharing the error.
func TestT6LeaderOriginErrorWakesWaiterToOwnOrigin(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	leaderErr := errors.New("leader boom")
	origin := &t6ScriptedOrigin{
		firstStarted: make(chan struct{}),
		releaseFirst: make(chan struct{}),
		first:        func() (*http.Response, error) { return nil, leaderErr },
		later:        func() *http.Response { return t5Response("second", nil) },
	}
	req := t6Req(http.MethodGet, "/assets/app.css", "gzip")
	id := t6RequestIdentity(t, eng, req)

	var gotLeaderErr error
	leaderDone := make(chan struct{})
	go func() {
		defer close(leaderDone)
		_, err := eng.RoundTrip(req, origin)
		gotLeaderErr = err
	}()
	<-origin.firstStarted

	var waiterBody string
	var waiterErr error
	waiterDone := make(chan struct{})
	go func() {
		defer close(waiterDone)
		resp, err := eng.RoundTrip(t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
		if err != nil {
			waiterErr = err
			return
		}
		b, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		waiterErr = err
		waiterBody = string(b)
	}()
	t6WaitForFlightWaiter(t, eng, id, 1)
	close(origin.releaseFirst)

	select {
	case <-leaderDone:
	case <-time.After(2 * time.Second):
		t.Fatal("leader did not return after origin error")
	}
	select {
	case <-waiterDone:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter stuck after leader origin error")
	}
	if !errors.Is(gotLeaderErr, leaderErr) {
		t.Fatalf("leader error = %v, want %v", gotLeaderErr, leaderErr)
	}
	if waiterErr != nil || waiterBody != "second" {
		t.Fatalf("waiter = %q err=%v, want own origin response", waiterBody, waiterErr)
	}
	if origin.count() != 2 {
		t.Fatalf("origin calls = %d, want 2", origin.count())
	}
}

// T6-033: a non-cacheable leader response is not shared with waiters.
func TestT6LeaderUncacheableResponseWakesWaiterToOwnOrigin(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6ScriptedOrigin{
		firstStarted: make(chan struct{}),
		releaseFirst: make(chan struct{}),
		first: func() (*http.Response, error) {
			return t7Response(http.StatusInternalServerError, http.Header{"Content-Type": {"text/plain"}}, "bad"), nil
		},
		later: func() *http.Response { return t5Response("second", nil) },
	}
	req := t6Req(http.MethodGet, "/assets/app.css", "gzip")
	id := t6RequestIdentity(t, eng, req)

	leaderDone := make(chan struct{})
	go func() {
		defer close(leaderDone)
		resp, err := eng.RoundTrip(req, origin)
		if err != nil || resp == nil {
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	<-origin.firstStarted

	var waiterBody string
	var waiterErr error
	waiterDone := make(chan struct{})
	go func() {
		defer close(waiterDone)
		resp, err := eng.RoundTrip(t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
		if err != nil {
			waiterErr = err
			return
		}
		b, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		waiterErr = err
		waiterBody = string(b)
	}()
	t6WaitForFlightWaiter(t, eng, id, 1)
	close(origin.releaseFirst)

	select {
	case <-leaderDone:
	case <-time.After(2 * time.Second):
		t.Fatal("leader did not return")
	}
	select {
	case <-waiterDone:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter stuck after uncacheable leader response")
	}
	if waiterErr != nil || waiterBody != "second" {
		t.Fatalf("waiter = %q err=%v, want 200 second", waiterBody, waiterErr)
	}
	if origin.count() != 2 {
		t.Fatalf("origin calls = %d, want 2", origin.count())
	}
}

type t6VariantOrigin struct {
	mu           sync.Mutex
	calls        int
	gzipStarted  chan struct{}
	releaseGzip  chan struct{}
	closeStarted sync.Once
}

func (o *t6VariantOrigin) RoundTrip(r *http.Request) (*http.Response, error) {
	o.mu.Lock()
	o.calls++
	o.mu.Unlock()
	if r.Header.Get("Accept-Encoding") == "gzip" {
		o.closeStarted.Do(func() { close(o.gzipStarted) })
		<-o.releaseGzip
		return t5Response("gz", nil), nil
	}
	return t5Response("br", nil), nil
}

func (o *t6VariantOrigin) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls
}

// T6-036: concurrent requests for different AE variants use independent
// flights and do not block each other.
func TestT6DifferentVariantsConcurrentFlights(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6VariantOrigin{
		gzipStarted: make(chan struct{}),
		releaseGzip: make(chan struct{}),
	}

	gzipDone := make(chan struct{})
	var gzipBody string
	var gzipErr error
	go func() {
		defer close(gzipDone)
		resp, err := eng.RoundTrip(t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
		if err != nil {
			gzipErr = err
			return
		}
		b, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		gzipErr = err
		gzipBody = string(b)
	}()
	select {
	case <-origin.gzipStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("gzip leader did not reach origin")
	}

	brDone := make(chan struct{})
	var brBody string
	var brErr error
	go func() {
		defer close(brDone)
		resp, err := eng.RoundTrip(t6Req(http.MethodGet, "/assets/app.css", "br"), origin)
		if err != nil {
			brErr = err
			return
		}
		b, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		brErr = err
		brBody = string(b)
	}()
	select {
	case <-brDone:
	case <-time.After(2 * time.Second):
		close(origin.releaseGzip)
		t.Fatal("br variant was blocked by gzip flight")
	}
	if brErr != nil || brBody != "br" {
		close(origin.releaseGzip)
		t.Fatalf("br = %q err=%v", brBody, brErr)
	}
	close(origin.releaseGzip)
	select {
	case <-gzipDone:
	case <-time.After(2 * time.Second):
		t.Fatal("gzip request did not finish")
	}
	if gzipErr != nil || gzipBody != "gz" {
		t.Fatalf("gzip = %q err=%v", gzipBody, gzipErr)
	}
	if origin.count() != 2 {
		t.Fatalf("origin calls = %d, want 2", origin.count())
	}
}

// T6-040: serving a HIT does not modify persisted metadata or body files.
func TestT6HitDoesNotModifyPersistedObject(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	items := st.index.snapshot()
	if len(items) != 1 {
		t.Fatalf("index entries = %d, want 1", len(items))
	}
	entry := items[0]
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	metaBefore, err := os.ReadFile(paths.Metadata)
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	bodyBefore, err := os.ReadFile(paths.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	_, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body != "hello" || origin.count() != 1 {
		t.Fatalf("hit body=%q calls=%d", body, origin.count())
	}
	metaAfter, err := os.ReadFile(paths.Metadata)
	if err != nil {
		t.Fatalf("read metadata after HIT: %v", err)
	}
	bodyAfter, err := os.ReadFile(paths.Body)
	if err != nil {
		t.Fatalf("read body after HIT: %v", err)
	}
	if string(metaAfter) != string(metaBefore) {
		t.Fatal("HIT modified persisted metadata")
	}
	if string(bodyAfter) != string(bodyBefore) {
		t.Fatal("HIT modified persisted body")
	}
}

// T6-042: concurrent HIT/MISS/invalidate must be race-free and deadlock-free.
func TestT6ConcurrentHitMissInvalidate(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	probe := t6Req(http.MethodGet, "/assets/app.css", "gzip")
	id := t6RequestIdentity(t, eng, probe)

	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				resp, err := eng.RoundTrip(t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
				if err != nil {
					errCh <- err
					return
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				if err := resp.Body.Close(); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 15; j++ {
				if err := st.invalidate(context.Background(), id); err != nil {
					errCh <- err
					return
				}
				time.Sleep(time.Millisecond)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent operation failed: %v", err)
	}
}
