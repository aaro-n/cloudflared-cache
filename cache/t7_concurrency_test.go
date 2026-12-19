package cache

import (
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

type t7ConcurrentOrigin struct {
	workers     int
	allArrived  chan struct{}
	release     chan struct{}
	mu          sync.Mutex
	conditional int
	calls       int
	arrivedOnce sync.Once
}

func (o *t7ConcurrentOrigin) RoundTrip(r *http.Request) (*http.Response, error) {
	conditional := headerHasKey(r.Header, "If-None-Match") || headerHasKey(r.Header, "If-Modified-Since")
	o.mu.Lock()
	o.calls++
	if conditional {
		o.conditional++
		if o.conditional >= o.workers {
			o.arrivedOnce.Do(func() { close(o.allArrived) })
		}
	}
	o.mu.Unlock()
	if conditional {
		<-o.release
		return t7NotModifiedResponse(), nil
	}
	return t7Response(http.StatusOK, t7CacheableHeader(), "fresh"), nil
}

type t7ConcurrentResult struct {
	status int
	body   string
	err    error
}

func t7RunConcurrentStaleRequests(t *testing.T, eng *Engine, origin *t7ConcurrentOrigin, workers int, onAllArrived func()) []t7ConcurrentResult {
	t.Helper()
	reqs := make([]*http.Request, workers)
	for i := range reqs {
		reqs[i] = t7Request(t, http.MethodGet, "/assets/a.css")
	}
	results := make([]t7ConcurrentResult, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			resp, err := eng.RoundTrip(reqs[i], origin)
			if err != nil {
				results[i].err = err
				return
			}
			if resp == nil {
				results[i].err = errors.New("nil response")
				return
			}
			results[i].status = resp.StatusCode
			b, readErr := io.ReadAll(resp.Body)
			closeErr := resp.Body.Close()
			if readErr != nil {
				results[i].err = readErr
				return
			}
			if closeErr != nil {
				results[i].err = closeErr
				return
			}
			results[i].body = string(b)
		}(i)
	}
	close(start)
	select {
	case <-origin.allArrived:
	case <-time.After(2 * time.Second):
		close(origin.release)
		t.Fatal("concurrent stale revalidation did not reach the origin barrier")
	}
	if onAllArrived != nil {
		onAllArrived()
	}
	close(origin.release)
	wg.Wait()
	return results
}

func t7RequireStoreIdle(t *testing.T, st *store) {
	t.Helper()
	st.mu.RLock()
	writers := len(st.writers)
	reserved := st.reserved
	ledger := len(st.retiredLedger)
	activeRemovals := st.activeRemovals
	st.mu.RUnlock()
	if writers != 0 || reserved != 0 || ledger != 0 || activeRemovals != 0 {
		t.Fatalf("store state leaked: writers=%d reserved=%d ledger=%d activeRemovals=%d",
			writers, reserved, ledger, activeRemovals)
	}
}

func TestT7ConcurrentStaleRevalidationSafety(t *testing.T) {
	t.Run("concurrent 304 refresh safety", func(t *testing.T) {
		engineNow := t4cNow.Add(time.Hour)
		eng, st, _ := t7EngineStore(t, engineNow)
		baseReq := t7Request(t, http.MethodGet, "/assets/a.css")
		id := t7Identity(t, eng, baseReq)
		oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)

		const workers = 8
		origin := &t7ConcurrentOrigin{
			workers:    workers,
			allArrived: make(chan struct{}),
			release:    make(chan struct{}),
		}
		results := t7RunConcurrentStaleRequests(t, eng, origin, workers, nil)
		for i, result := range results {
			if result.err != nil {
				t.Fatalf("worker %d error: %v", i, result.err)
			}
			if result.status != http.StatusOK {
				t.Fatalf("worker %d status = %d, want 200", i, result.status)
			}
			if result.body != "old" && result.body != "fresh" {
				t.Fatalf("worker %d body = %q, want old or fresh", i, result.body)
			}
		}

		entry, ok := st.entry(id)
		if !ok || entry.Generation <= oldPub.Generation {
			t.Fatalf("final entry = %+v ok=%v, old generation=%d", entry, ok, oldPub.Generation)
		}
		stored := t7ReadStoredBody(t, st, id)
		if stored != "old" && stored != "fresh" {
			t.Fatalf("final stored body = %q, want old or fresh", stored)
		}

		origin2 := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
			t.Fatal("final valid object must HIT without origin")
			return nil, nil
		}}
		resp2, err := eng.RoundTrip(t7Request(t, http.MethodGet, "/assets/a.css"), origin2)
		if err != nil {
			t.Fatalf("final roundtrip: %v", err)
		}
		if resp2.StatusCode != http.StatusOK || resp2.Header.Get("X-Cloudflared-Cache") != "HIT" {
			t.Fatalf("final response status=%d cacheStatus=%q", resp2.StatusCode, resp2.Header.Get("X-Cloudflared-Cache"))
		}
		if body := t7ReadBody(t, resp2); body != stored {
			t.Fatalf("final HIT body = %q, want stored %q", body, stored)
		}
		if origin2.calls != 0 {
			t.Fatalf("final origin calls = %d, want 0", origin2.calls)
		}
		t7RequireStoreIdle(t, st)
	})

	t.Run("newer generation committed while old revalidates", func(t *testing.T) {
		engineNow := t4cNow.Add(time.Hour)
		eng, st, _ := t7EngineStore(t, engineNow)
		baseReq := t7Request(t, http.MethodGet, "/assets/a.css")
		id := t7Identity(t, eng, baseReq)
		t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)

		const workers = 8
		origin := &t7ConcurrentOrigin{
			workers:    workers,
			allArrived: make(chan struct{}),
			release:    make(chan struct{}),
		}
		newerGeneration := uint64(0)
		results := t7RunConcurrentStaleRequests(t, eng, origin, workers, func() {
			newer := t7CommitOldObject(t, st, id, "newer", http.StatusOK, func(meta *storedMetadata) {
				meta.Freshness.FreshUntil = engineNow.Add(time.Minute)
				meta.Freshness.Revalidate = false
			})
			newerGeneration = newer.Generation
		})
		for i, result := range results {
			if result.err != nil {
				t.Fatalf("worker %d error: %v", i, result.err)
			}
			if result.status != http.StatusOK {
				t.Fatalf("worker %d status = %d, want 200", i, result.status)
			}
			if result.body == "old" {
				t.Fatalf("worker %d served stale old generation body", i)
			}
			if result.body != "newer" && result.body != "fresh" {
				t.Fatalf("worker %d body = %q, want newer or fresh", i, result.body)
			}
		}
		if newerGeneration == 0 {
			t.Fatal("newer generation was not committed")
		}

		entry, ok := st.entry(id)
		if !ok || entry.Generation < newerGeneration {
			t.Fatalf("final entry = %+v ok=%v, newer generation=%d", entry, ok, newerGeneration)
		}
		stored := t7ReadStoredBody(t, st, id)
		if stored == "old" {
			t.Fatal("final stored body is the invalidated old generation")
		}
		if entry.Generation == newerGeneration && stored != "newer" {
			t.Fatalf("unchanged newer generation stored unexpected body %q", stored)
		}

		origin2 := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
			t.Fatal("final valid object must HIT without origin")
			return nil, nil
		}}
		resp2, err := eng.RoundTrip(t7Request(t, http.MethodGet, "/assets/a.css"), origin2)
		if err != nil {
			t.Fatalf("final roundtrip: %v", err)
		}
		if resp2.StatusCode != http.StatusOK || resp2.Header.Get("X-Cloudflared-Cache") != "HIT" {
			t.Fatalf("final response status=%d cacheStatus=%q", resp2.StatusCode, resp2.Header.Get("X-Cloudflared-Cache"))
		}
		if body := t7ReadBody(t, resp2); body != stored {
			t.Fatalf("final HIT body = %q, want stored %q", body, stored)
		}
		if origin2.calls != 0 {
			t.Fatalf("final origin calls = %d, want 0", origin2.calls)
		}
		t7RequireStoreIdle(t, st)
	})
}
