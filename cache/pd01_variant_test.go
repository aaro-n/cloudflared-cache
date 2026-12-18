package cache

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// PD-01 AE-only variant isolation (plan A).
//
// This test drives Engine.RoundTrip directly with a local test Origin. It never
// touches Cloudflare edge: the public path rewrites Accept-Encoding, so identity
// and gzip clients both reach the origin as "gzip, br" and cannot prove variant
// isolation. Here the origin observes the exact client Accept-Encoding.
//
// Response plan A (agreed before implementation):
//   - Cache-Control: public, max-age=3600  -> fresh, no revalidation
//   - Vary: Accept-Encoding                -> the implicit AE dimension
//   - Content-Type: text/css
//   - correct Content-Length
//   - NO Content-Encoding                  -> v1 identity-only storage (PD-02 out of scope)
//
// The rule deliberately sets neither TTL nor IgnoreOriginNoCache; freshness comes
// solely from max-age.

const (
	pd01Path         = "/pd01/base.css"
	pd01Host         = "example.com"
	pd01IdentityBody = "PD01-IDENTITY-BODY"
	pd01GzipBody     = "PD01-GZIP-BODY"
)

// pd01AEOrigin records the Accept-Encoding of every origin call and returns a
// per-encoding body, so a variant mix-up is visible in the body and not only in
// a counter.
type pd01AEOrigin struct {
	bodies map[string]string

	mu    sync.Mutex
	calls int
	seen  []string
}

func (o *pd01AEOrigin) RoundTrip(req *http.Request) (*http.Response, error) {
	ae := req.Header.Get("Accept-Encoding")
	o.mu.Lock()
	o.calls++
	o.seen = append(o.seen, ae)
	o.mu.Unlock()

	body := o.bodies[ae]
	return &http.Response{
		Status:     "200 OK",
		StatusCode: http.StatusOK,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header: http.Header{
			"Cache-Control": {"public, max-age=3600"},
			"Vary":          {"Accept-Encoding"},
			"Content-Type":  {"text/css"},
		},
		ContentLength: int64(len(body)),
		Body:          io.NopCloser(strings.NewReader(body)),
	}, nil
}

func (o *pd01AEOrigin) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls
}

func (o *pd01AEOrigin) sequence() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.seen...)
}

// pd01Engine builds an enabled engine over a recovered temp store with a fixed
// clock. The rule matches pd01Path and sets no TTL and no IgnoreOriginNoCache.
func pd01Engine(t *testing.T) (*Engine, *store) {
	t.Helper()
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())

	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.MaxSize = 1 << 20
	cfg.MaxObjectSize = 1 << 20
	cfg.Rules = []Rule{{
		Name:          "pd01",
		Hosts:         []string{pd01Host},
		PathPrefixes:  []string{"/pd01/"},
		Methods:       []string{http.MethodGet},
		Enabled:       true,
		AnonymousOnly: true,
	}}

	eng, err := New(cfg, zerolog.Nop())
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	eng.now = func() time.Time { return t4cNow }
	eng.attachStore(st)
	return eng, st
}

// pd01Identity resolves the storage identity the engine would use for an AE
// request, without touching the store.
func pd01Identity(t *testing.T, eng *Engine, ae string) objectIdentity {
	t.Helper()
	req := t5Request(t, http.MethodGet, pd01Path, ae)
	decision := eng.evaluateRequest(req)
	if !decision.eligible {
		t.Fatalf("ae=%q not eligible: reason=%s", ae, decision.reason)
	}
	id, ok := eng.lookupIdentity(req, decision)
	if !ok {
		t.Fatalf("ae=%q has no cacheable identity", ae)
	}
	return id
}

func pd01EqualStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// runPD01AEVariantIsolation exercises two rounds over the given AE order.
//
// Round 1 must MISS for both variants (two origin calls). Round 2 must HIT for
// both variants (origin call count unchanged) and return the per-variant body.
func runPD01AEVariantIsolation(t *testing.T, order []string) {
	t.Helper()

	eng, st := pd01Engine(t)
	// Ensure the engine is shut down even when an assertion fails partway
	// through. The explicit close below clears closed so the store is not
	// drained twice; Close is checked at the happy path end.
	closed := false
	defer func() {
		if !closed {
			_ = eng.Close(context.Background())
		}
	}()
	origin := &pd01AEOrigin{bodies: map[string]string{
		"identity": pd01IdentityBody,
		"gzip":     pd01GzipBody,
	}}

	// Primary evidence: the two AE variants must map to distinct object
	// identities. This is independent of request order and of any counter.
	idIdentity := pd01Identity(t, eng, "identity")
	idGzip := pd01Identity(t, eng, "gzip")
	if idIdentity == idGzip {
		t.Fatalf("AE variants share an objectIdentity: %+v", idIdentity)
	}

	// Round 1: both variants MISS and reach the origin.
	var clientSeen []string
	for _, ae := range order {
		req := t5Request(t, http.MethodGet, pd01Path, ae)
		clientSeen = append(clientSeen, req.Header.Get("Accept-Encoding"))
		_, body := t6RoundTrip(t, eng, req, origin)
		want := origin.bodies[ae]
		if body != want {
			t.Fatalf("round 1 ae=%q body = %q, want %q", ae, body, want)
		}
	}
	if got := origin.count(); got != 2 {
		t.Fatalf("origin calls after round 1 = %d, want 2", got)
	}
	if got := origin.sequence(); !pd01EqualStrings(got, order) {
		t.Fatalf("origin AE order after round 1 = %v, want %v", got, order)
	}
	if got := st.objectCount(); got != 2 {
		t.Fatalf("objectCount after round 1 = %d, want 2", got)
	}

	// Round 2: both variants HIT; the origin must not be called again.
	for _, ae := range order {
		req := t5Request(t, http.MethodGet, pd01Path, ae)
		clientSeen = append(clientSeen, req.Header.Get("Accept-Encoding"))
		_, body := t6RoundTrip(t, eng, req, origin)
		want := origin.bodies[ae]
		if body != want {
			t.Fatalf("round 2 ae=%q body = %q, want %q (HIT must return the matching variant)", ae, body, want)
		}
	}
	if got := origin.count(); got != 2 {
		t.Fatalf("origin calls after round 2 = %d, want still 2 (both HIT)", got)
	}
	if got := origin.sequence(); !pd01EqualStrings(got, order) {
		t.Fatalf("origin AE order after round 2 = %v, want %v (round 2 must not reach origin)", got, order)
	}
	if got := st.objectCount(); got != 2 {
		t.Fatalf("objectCount after round 2 = %d, want 2", got)
	}

	// The four client requests must carry exactly the intended AE values in
	// order: identity,gzip,identity,gzip (or the reverse). Round 2 reaching the
	// origin would already have failed above, so this proves the client-side AE
	// sequence without depending on Cloudflare.
	wantClient := append(append([]string(nil), order...), order...)
	if !pd01EqualStrings(clientSeen, wantClient) {
		t.Fatalf("client AE sequence = %v, want %v", clientSeen, wantClient)
	}

	closeErr := eng.Close(context.Background())
	closed = true
	if closeErr != nil {
		t.Fatalf("engine close: %v", closeErr)
	}
}

func TestPD01AEVariantIsolation(t *testing.T) {
	runPD01AEVariantIsolation(t, []string{"identity", "gzip"})
}

func TestPD01AEVariantIsolationReversed(t *testing.T) {
	runPD01AEVariantIsolation(t, []string{"gzip", "identity"})
}
