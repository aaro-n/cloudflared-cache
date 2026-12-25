package cache

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

type t6ErrOrigin struct{ err error }

func (o *t6ErrOrigin) RoundTrip(*http.Request) (*http.Response, error) { return nil, o.err }

func TestT6HitEarlyCloseReleasesReadRef(t *testing.T) {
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
		t.Fatalf("read one byte: %v", err)
	}
	// Close before EOF must release the read reference so Evict can proceed.
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	st.mu.RLock()
	refs := len(st.readRefs)
	st.mu.RUnlock()
	if refs != 0 {
		t.Fatalf("read references leaked after early close: %d entries", refs)
	}
	if origin.count() != 1 {
		t.Fatalf("origin calls = %d, want 1 (second request was a HIT)", origin.count())
	}
}

func TestT6NonGetBypassesCache(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	t6RoundTrip(t, eng, t6Req(http.MethodPost, "/assets/app.css", "gzip"), origin)
	if origin.count() != 2 {
		t.Fatalf("origin calls = %d, want 2 (POST must bypass the cache)", origin.count())
	}
	// PD-06A: a successful unsafe method invalidates the target URI, so the
	// existing GET object is gone and the POST adds no object of its own.
	if st.index.len() != 0 {
		t.Fatalf("POST must not add an object and must invalidate the target, index len = %d", st.index.len())
	}
}

func TestT6LeaderOriginErrorReleasesFlight(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	if _, err := eng.RoundTrip(t6Req(http.MethodGet, "/assets/app.css", "gzip"), &t6ErrOrigin{err: errors.New("boom")}); err == nil {
		t.Fatal("expected origin error")
	}

	// A failed leader must release its flight so the next request is not stuck.
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	_, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body != "hello" {
		t.Fatalf("recovery body = %q", body)
	}
	if origin.count() != 1 {
		t.Fatalf("origin calls = %d, want 1", origin.count())
	}
}

func TestT6WaiterBypassStillServes(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	eng.flight.limit = 1

	probe := t6Req(http.MethodGet, "/assets/app.css", "gzip")
	decision := eng.evaluateRequest(probe)
	id, ok := eng.lookupIdentity(probe, decision)
	if !ok {
		t.Fatal("expected cacheable identity")
	}
	// Occupy the only flight with a leader plus one waiter slot (limit 1).
	eng.flight.enter(id)
	eng.flight.enter(id)
	defer eng.flight.leaderDone(id)

	// The next request exceeds the waiter limit, bypasses the flight, and must
	// still serve the origin response without a 503.
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	resp, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if resp.StatusCode != http.StatusOK || body != "hello" {
		t.Fatalf("bypass response = %d %q", resp.StatusCode, body)
	}
	if origin.count() != 1 {
		t.Fatalf("origin calls = %d, want 1", origin.count())
	}
}

func TestT6InvalidatedObjectMisses(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	probe := t6Req(http.MethodGet, "/assets/app.css", "gzip")
	decision := eng.evaluateRequest(probe)
	id, ok := eng.lookupIdentity(probe, decision)
	if !ok {
		t.Fatal("expected cacheable identity")
	}
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate: %v", err)
	}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if origin.count() != 2 {
		t.Fatalf("origin calls = %d, want 2 (invalidated object must MISS)", origin.count())
	}
}

// t6BarrierOrigin blocks the first (leader) call on a barrier and lets later
// calls through immediately, so a waiter's own fetch never blocks.
type t6BarrierOrigin struct {
	started chan struct{}
	release chan struct{}
	build   func() *http.Response

	mu    sync.Mutex
	calls int
}

func (o *t6BarrierOrigin) RoundTrip(*http.Request) (*http.Response, error) {
	o.mu.Lock()
	o.calls++
	first := o.calls == 1
	o.mu.Unlock()
	if first {
		close(o.started)
		<-o.release
	}
	return o.build(), nil
}

func (o *t6BarrierOrigin) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls
}

// TestT6WaiterCancelDoesNotCancelLeader proves D54 boundary 3 with channel
// barriers instead of sleeps: a cancelled waiter returns while the leader is
// still blocked, and the leader then completes its commit so a later request
// HITs.
func TestT6WaiterCancelDoesNotCancelLeader(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	origin := &t6BarrierOrigin{
		started: make(chan struct{}),
		release: make(chan struct{}),
		build:   func() *http.Response { return t5Response("hello", nil) },
	}

	var leaderBody string
	var leaderErr error
	leaderDone := make(chan struct{})
	go func() {
		defer close(leaderDone)
		resp, err := eng.RoundTrip(t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
		if err != nil {
			leaderErr = err
			return
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		leaderErr = err
		leaderBody = string(body)
	}()

	// The leader is now inside the origin with its flight open.
	<-origin.started

	waiterCtx, cancelWaiter := context.WithCancel(context.Background())
	waiterDone := make(chan struct{})
	go func() {
		defer close(waiterDone)
		req := t6Req(http.MethodGet, "/assets/app.css", "gzip").WithContext(waiterCtx)
		resp, err := eng.RoundTrip(req, origin)
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	// Cancel the waiter and require it to exit while the leader is still blocked.
	cancelWaiter()
	select {
	case <-waiterDone:
	case <-time.After(5 * time.Second):
		close(origin.release)
		t.Fatal("waiter did not exit after cancellation")
	}

	// Only now release the leader; it must finish normally and commit.
	close(origin.release)
	select {
	case <-leaderDone:
	case <-time.After(5 * time.Second):
		t.Fatal("leader did not finish after waiter cancellation")
	}

	if leaderErr != nil {
		t.Fatalf("leader roundtrip error: %v", leaderErr)
	}
	if leaderBody != "hello" {
		t.Fatalf("leader body = %q, want hello", leaderBody)
	}

	// A later request must HIT the committed object without another origin call.
	before := origin.count()
	_, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body != "hello" {
		t.Fatalf("post-cancel HIT body = %q", body)
	}
	if after := origin.count(); after != before {
		t.Fatalf("origin calls grew from %d to %d; expected a HIT", before, after)
	}
}
