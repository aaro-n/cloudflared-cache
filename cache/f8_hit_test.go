package cache

// F8: HIT corruption handling at the production entry. A corrupt object must
// fall back to the origin before headers are committed, must invalidate only the
// pinned generation, and must never be served again as a complete HIT. Logs use
// static reasons and never contain local paths.

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
)

// f8ShortReadFile reports the real size through Stat (so the open-time length
// check passes) but stops after limit bytes, simulating a file truncated after
// the fstat and before the body is written.
type f8ShortReadFile struct {
	storeReadFile
	limit int64
	read  int64
}

func (f *f8ShortReadFile) Read(p []byte) (int, error) {
	if f.read >= f.limit {
		return 0, io.EOF
	}
	if int64(len(p)) > f.limit-f.read {
		p = p[:f.limit-f.read]
	}
	n, err := f.storeReadFile.Read(p)
	f.read += int64(n)
	return n, err
}

func f8SingleEntry(t *testing.T, st *store) indexEntry {
	t.Helper()
	entries := st.index.snapshot()
	if len(entries) != 1 {
		t.Fatalf("index entries = %d, want 1", len(entries))
	}
	return entries[0]
}

func f8HitRequest(t *testing.T, eng *Engine) (*http.Request, requestDecision, objectIdentity) {
	t.Helper()
	req := t6Req(http.MethodGet, "/assets/app.css", "gzip")
	decision := eng.evaluateRequest(req)
	id, ok := eng.lookupIdentity(req, decision)
	if !ok {
		t.Fatal("lookupIdentity rejected the test request")
	}
	return req, decision, id
}

func TestF8ServeHitSizeMismatchFallsBackAndInvalidates(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if err := os.Truncate(paths.Body, 2); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	req, decision, id := f8HitRequest(t, eng)
	resp, ok := eng.serveHit(req, decision, id)
	if ok || resp != nil {
		t.Fatalf("serveHit = (%v, %v), want fallback", resp, ok)
	}
	if _, found := st.entry(entry.Identity); found {
		t.Fatal("size mismatch must invalidate the pinned generation")
	}
	t4dRequireMissing(t, paths.Body)
	t4dRequireMissing(t, paths.Metadata)
	if got := origin.count(); got != 1 {
		t.Fatalf("origin calls = %d, want 1 (serveHit must not fetch)", got)
	}
}

func TestF8ServeHitStatFailureFallsBackWithoutInvalidation(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}

	origOpen := st.fs.open
	st.fs.open = func(path string) (storeReadFile, error) {
		f, err := origOpen(path)
		if err != nil {
			return nil, err
		}
		if path != paths.Body {
			return f, nil
		}
		return f8StatReadFile{storeReadFile: f, err: fs.ErrPermission}, nil
	}
	defer func() { st.fs.open = origOpen }()

	req, decision, id := f8HitRequest(t, eng)
	resp, ok := eng.serveHit(req, decision, id)
	if ok || resp != nil {
		t.Fatalf("serveHit = (%v, %v), want fallback", resp, ok)
	}
	if _, found := st.entry(entry.Identity); !found {
		t.Fatal("stat failure must not invalidate the object")
	}
	if _, err := os.Stat(paths.Body); err != nil {
		t.Fatalf("body must survive a stat failure: %v", err)
	}
}

func TestF8ServeHitShortBodyFailsAndInvalidates(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}

	origOpen := st.fs.open
	st.fs.open = func(path string) (storeReadFile, error) {
		f, err := origOpen(path)
		if err != nil {
			return nil, err
		}
		if path != paths.Body {
			return f, nil
		}
		return &f8ShortReadFile{storeReadFile: f, limit: 2}, nil
	}
	defer func() { st.fs.open = origOpen }()

	req, decision, id := f8HitRequest(t, eng)
	resp, ok := eng.serveHit(req, decision, id)
	if !ok || resp == nil {
		t.Fatal("open-time length check passes, so serveHit must synthesize a HIT")
	}
	got, err := io.ReadAll(resp.Body)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("read err = %v, want io.ErrUnexpectedEOF", err)
	}
	if string(got) != "he" {
		t.Fatalf("body = %q, want the bytes read before EOF", got)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close body: %v", err)
	}
	if _, found := st.entry(entry.Identity); found {
		t.Fatal("short read must invalidate the pinned generation on Close")
	}
	t4dRequireMissing(t, paths.Body)

	// The next request must not be served the corrupt object again.
	resp2, ok2 := eng.serveHit(req, decision, id)
	if ok2 || resp2 != nil {
		t.Fatalf("serveHit after invalidation = (%v, %v), want fallback", resp2, ok2)
	}
}

func TestF8ServeHitInvalidationFailureStillFallsBack(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if err := os.Truncate(paths.Body, 2); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	origRemove := st.fs.remove
	st.fs.remove = func(path string) error {
		if path == paths.Metadata {
			return errT4DInjected
		}
		return origRemove(path)
	}
	defer func() { st.fs.remove = origRemove }()

	req, decision, id := f8HitRequest(t, eng)
	resp, ok := eng.serveHit(req, decision, id)
	if ok || resp != nil {
		t.Fatalf("serveHit = (%v, %v), want fallback despite invalidation failure", resp, ok)
	}
	// The failed invalidation may leave the entry indexed; the contract is only
	// that the request falls back and no error escapes.
	if _, found := st.entry(entry.Identity); !found {
		t.Fatal("test setup expected the failed invalidation to leave the entry")
	}
}

func TestF8ConcurrentCorruptHitInvalidatesOnce(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if err := os.Truncate(paths.Body, 2); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	req, decision, id := f8HitRequest(t, eng)
	const n = 8
	var wg sync.WaitGroup
	oks := make([]bool, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, oks[i] = eng.serveHit(req, decision, id)
		}(i)
	}
	wg.Wait()
	for i, ok := range oks {
		if ok {
			t.Fatalf("goroutine %d served a corrupt HIT", i)
		}
	}
	if _, found := st.entry(entry.Identity); found {
		t.Fatal("concurrent corruption detection must remove the object")
	}
	t4dRequireMissing(t, paths.Body)
}

func TestF8RoundTripCorruptObjectFallsBackToOrigin(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if err := os.Truncate(paths.Body, 2); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	// Headers are not committed yet, so the corrupt HIT falls back to origin.
	_, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body != "hello" {
		t.Fatalf("fallback body = %q", body)
	}
	if got := origin.count(); got != 2 {
		t.Fatalf("origin calls = %d, want 2", got)
	}

	// The fallback stored a fresh generation; the next request HITs it.
	_, body = t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body != "hello" {
		t.Fatalf("fresh HIT body = %q", body)
	}
	if got := origin.count(); got != 2 {
		t.Fatalf("origin calls = %d, want 2 (fresh object must HIT)", got)
	}
}

func TestF8CorruptLogHasStaticReasonAndNoPath(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	var buf bytes.Buffer
	eng.log = zerolog.New(&buf).With().Str("component", "cache").Logger()
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if err := os.Truncate(paths.Body, 2); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	req, decision, id := f8HitRequest(t, eng)
	if _, ok := eng.serveHit(req, decision, id); ok {
		t.Fatal("corrupt object must not be served")
	}
	out := buf.String()
	if !strings.Contains(out, "cache_object_corrupt") {
		t.Fatalf("log missing static reason: %s", out)
	}
	if strings.Contains(out, layout.root) {
		t.Fatalf("log leaked the cache root: %s", out)
	}
	if strings.Contains(out, paths.Body) || strings.Contains(out, paths.Metadata) {
		t.Fatalf("log leaked an object path: %s", out)
	}
}
