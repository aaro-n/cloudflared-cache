package cache

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// T6-051: the flight waiter limit and timeout stay internal constants.
func TestT6ConfigSurfaceHasNoFlightFields(t *testing.T) {
	if defaultMaxFlightWaiters != 256 {
		t.Fatalf("defaultMaxFlightWaiters = %d, want 256", defaultMaxFlightWaiters)
	}
	if flightWaitCap != 30*time.Second {
		t.Fatalf("flightWaitCap = %v, want 30s", flightWaitCap)
	}
	typ := reflect.TypeOf(Config{})
	for i := 0; i < typ.NumField(); i++ {
		name := strings.ToLower(typ.Field(i).Name)
		if strings.Contains(name, "flight") || strings.Contains(name, "waiter") || strings.Contains(name, "waitcap") {
			t.Fatalf("Config must not expose singleflight tuning field %q", typ.Field(i).Name)
		}
	}
}

type t6PanicOrigin struct {
	mu           sync.Mutex
	calls        int
	firstStarted chan struct{}
	releaseFirst chan struct{}
}

func (o *t6PanicOrigin) RoundTrip(*http.Request) (*http.Response, error) {
	o.mu.Lock()
	o.calls++
	call := o.calls
	o.mu.Unlock()
	if call == 1 {
		close(o.firstStarted)
		<-o.releaseFirst
		panic("injected leader panic")
	}
	return t5Response("waiter", nil), nil
}

func (o *t6PanicOrigin) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls
}

// T6 panic injection: a panicking leader must release the flight so waiters
// wake and fetch their own origin response instead of waiting for flightWaitCap.
func TestT6LeaderPanicReleasesFlightAndWakesWaiter(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6PanicOrigin{
		firstStarted: make(chan struct{}),
		releaseFirst: make(chan struct{}),
	}
	req := t6Req(http.MethodGet, "/assets/app.css", "gzip")
	id := t6RequestIdentity(t, eng, req)

	var recovered any
	leaderDone := make(chan struct{})
	go func() {
		defer close(leaderDone)
		defer func() { recovered = recover() }()
		_, _ = eng.RoundTrip(req, origin)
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
		t.Fatal("panicking leader did not return")
	}
	if recovered == nil {
		t.Fatal("expected injected panic to propagate")
	}
	select {
	case <-waiterDone:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter stuck after leader panic")
	}
	if waiterErr != nil || waiterBody != "waiter" {
		t.Fatalf("waiter = %q err=%v, want own origin response", waiterBody, waiterErr)
	}
	if origin.count() != 2 {
		t.Fatalf("origin calls = %d, want 2", origin.count())
	}
	eng.flight.mu.Lock()
	remaining := len(eng.flight.flights)
	eng.flight.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("flight entries leaked after panic: %d", remaining)
	}
}
