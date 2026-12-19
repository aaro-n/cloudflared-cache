package cache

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

	"github.com/rs/zerolog"
)

func t5Limits() storeLimits {
	return storeLimits{MaxSize: 1 << 20, MaxObjectSize: 64 << 10}
}

func t5NewStore(t *testing.T, fs storeFS, limits storeLimits) (*store, objectLayout) {
	t.Helper()
	layout := newObjectLayout(t.TempDir())
	st := newStoreWithLimits(layout, fs, func() time.Time { return t4cNow }, limits)
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	return st, layout
}

func t5Engine(t *testing.T, st *store, durability Durability) *Engine {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Durability = durability
	cfg.MaxSize = 1 << 20
	cfg.MaxObjectSize = 1 << 20
	ttl := time.Hour
	cfg.Rules = []Rule{{
		Name:         "t5",
		Hosts:        []string{"*"},
		PathPrefixes: []string{"/assets/"},
		Methods:      []string{"GET", "HEAD"},
		Enabled:      true,
		TTL:          &ttl,
	}}
	eng, err := New(cfg, zerolog.Nop())
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	eng.now = func() time.Time { return t4cNow }
	if st != nil {
		eng.attachStore(st)
	}
	return eng
}

func t5Request(t *testing.T, method, path, ae string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, "https://example.com"+path, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Host = "example.com"
	if ae != "" {
		req.Header.Set("Accept-Encoding", ae)
	}
	return req
}

func t5Response(body string, mutate func(*http.Response)) *http.Response {
	resp := &http.Response{
		StatusCode:    http.StatusOK,
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        http.Header{"Content-Type": {"text/css"}},
		ContentLength: int64(len(body)),
		Body:          io.NopCloser(strings.NewReader(body)),
	}
	if mutate != nil {
		mutate(resp)
	}
	return resp
}

type t5Origin struct {
	build func() *http.Response
	calls int
}

func (o *t5Origin) RoundTrip(*http.Request) (*http.Response, error) {
	o.calls++
	return o.build(), nil
}

func t5RoundTrip(t *testing.T, eng *Engine, req *http.Request, build func() *http.Response) (*http.Response, string) {
	t.Helper()
	origin := &t5Origin{build: build}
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

func t5RequireTmpEmpty(t *testing.T, layout objectLayout) {
	t.Helper()
	t4fRequireDirEmpty(t, layout.tmpDir())
}

func TestT5GetMissCommitsAndRecovers(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)

	resp, body := t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello world", nil)
	})
	if body != "hello world" || resp.StatusCode != http.StatusOK {
		t.Fatalf("body=%q status=%d", body, resp.StatusCode)
	}
	if st.objectCount() != 1 {
		t.Fatalf("object count = %d", st.objectCount())
	}
	entries := st.index.snapshot()
	if len(entries) != 1 || entries[0].BodyLength != int64(len("hello world")) {
		t.Fatalf("entries = %+v", entries)
	}
	t5RequireTmpEmpty(t, layout)

	st2 := newStoreWithLimits(layout, newStoreFS(), func() time.Time { return t4cNow }, t5Limits())
	if err := st2.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if st2.objectCount() != 1 {
		t.Fatalf("recovered count = %d", st2.objectCount())
	}
	reader, err := st2.openObject(context.Background(), entries[0].Identity)
	if err != nil {
		t.Fatalf("open recovered: %v", err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read recovered: %v", err)
	}
	_ = reader.Close()
	if string(got) != "hello world" {
		t.Fatalf("recovered body = %q", got)
	}
}

func TestT5EmptyBody200Commits(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)
	_, body := t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/empty", "gzip"), func() *http.Response {
		return t5Response("", nil)
	})
	if body != "" {
		t.Fatalf("body = %q", body)
	}
	if st.objectCount() != 1 {
		t.Fatalf("object count = %d", st.objectCount())
	}
	if e := st.index.snapshot()[0]; e.BodyLength != 0 {
		t.Fatalf("body length = %d", e.BodyLength)
	}
}

func TestT5ClientCloseBeforeEOFDrops(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)

	resp, err := eng.RoundTrip(t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), &t5Origin{
		build: func() *http.Response { return t5Response("hello world", nil) },
	})
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	buf := make([]byte, 2)
	if _, err := resp.Body.Read(buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if st.objectCount() != 0 {
		t.Fatalf("aborted stream must not commit, count=%d", st.objectCount())
	}
	t5RequireTmpEmpty(t, layout)
}

type t5ErrReader struct {
	data []byte
	once bool
}

func (r *t5ErrReader) Read(p []byte) (int, error) {
	if !r.once {
		r.once = true
		return copy(p, r.data), nil
	}
	return 0, errT4BInjected
}

func TestT5OriginReadErrorDrops(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)

	resp, err := eng.RoundTrip(t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), &t5Origin{
		build: func() *http.Response {
			return t5Response("hello", func(r *http.Response) {
				r.Body = io.NopCloser(&t5ErrReader{data: []byte("hello")})
			})
		},
	})
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if _, err := io.ReadAll(resp.Body); !errors.Is(err, errT4BInjected) {
		t.Fatalf("read error = %v", err)
	}
	_ = resp.Body.Close()
	if st.objectCount() != 0 {
		t.Fatalf("read error must not commit, count=%d", st.objectCount())
	}
	t5RequireTmpEmpty(t, layout)
}

func TestT5LengthMismatchDrops(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)

	_, body := t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello", func(r *http.Response) { r.ContentLength = 10 })
	})
	if body != "hello" {
		t.Fatalf("forwarded body = %q", body)
	}
	if st.objectCount() != 0 {
		t.Fatalf("length mismatch must not commit, count=%d", st.objectCount())
	}
	t5RequireTmpEmpty(t, layout)
}

func TestT5StoreWriteFailureStillForwards(t *testing.T) {
	fs := newStoreFS()
	origCreate := fs.createTemp
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		f, err := origCreate(dir, pattern)
		if err != nil {
			return nil, err
		}
		return &t4bFaultFile{storeFile: f, failAfter: 0}, nil
	}
	st, layout := t5NewStore(t, fs, t5Limits())
	eng := t5Engine(t, st, DurabilityNone)

	_, body := t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello world", nil)
	})
	if body != "hello world" {
		t.Fatalf("cache write failure must not truncate the client body: %q", body)
	}
	if st.objectCount() != 0 {
		t.Fatalf("failed write must not commit, count=%d", st.objectCount())
	}
	t5RequireTmpEmpty(t, layout)
}

func TestT5CapacityRejectionStillForwards(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), storeLimits{MaxSize: 1, MaxObjectSize: 1 << 20})
	eng := t5Engine(t, st, DurabilityNone)

	_, body := t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello world", nil)
	})
	if body != "hello world" {
		t.Fatalf("body = %q", body)
	}
	if st.objectCount() != 0 {
		t.Fatalf("capacity rejection must not commit, count=%d", st.objectCount())
	}
}

func TestT5StreamTooLargeIsSwallowed(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	id := t4cIdentityN(1)
	sw, err := st.beginStream(context.Background(), id, t4dMetadata(t, id, "0123456789"), 4, durabilityNone)
	if err != nil {
		t.Fatalf("beginStream: %v", err)
	}
	n, err := sw.Write([]byte("0123456789"))
	if n != 10 || err != nil {
		t.Fatalf("Write = %d, %v (must swallow)", n, err)
	}
	if err := sw.finish(context.Background(), 10, true); !errors.Is(err, errStreamTooLarge) {
		t.Fatalf("finish error = %v", err)
	}
	if st.objectCount() != 0 {
		t.Fatalf("oversized stream must not commit")
	}
	t5RequireTmpEmpty(t, layout)
}

func TestT5TrailerAtEOFAborts(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)

	resp, err := eng.RoundTrip(t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), &t5Origin{
		build: func() *http.Response {
			return t5Response("hello", func(r *http.Response) { r.ProtoMajor = 2; r.ProtoMinor = 0 })
		},
	})
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	resp.Trailer = http.Header{"X-Checksum": {"abc"}}
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatalf("read: %v", err)
	}
	_ = resp.Body.Close()
	if st.objectCount() != 0 {
		t.Fatalf("trailer must abort commit, count=%d", st.objectCount())
	}
	t5RequireTmpEmpty(t, layout)
}

func TestT5HTTP2NoTrailerCommits(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)
	_, body := t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello", func(r *http.Response) { r.ProtoMajor = 2; r.ProtoMinor = 0 })
	})
	if body != "hello" || st.objectCount() != 1 {
		t.Fatalf("body=%q count=%d", body, st.objectCount())
	}
}

func TestT5HeadAnd204NotWritten(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)

	_, _ = t5RoundTrip(t, eng, t5Request(t, http.MethodHead, "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("", nil)
	})
	if st.objectCount() != 0 {
		t.Fatalf("HEAD must not be written")
	}

	_, _ = t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("", func(r *http.Response) { r.StatusCode = http.StatusNoContent })
	})
	if st.objectCount() != 0 {
		t.Fatalf("204 must not be written")
	}
}

func TestT5ImplicitAEAndNonAEVaryNotWritten(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)

	// Missing Accept-Encoding is a request bypass (PD-01).
	_, _ = t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", ""), func() *http.Response {
		return t5Response("hello", nil)
	})
	if st.objectCount() != 0 {
		t.Fatalf("implicit AE must not be written")
	}

	// Non-AE Vary is never stored.
	_, _ = t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello", func(r *http.Response) { r.Header.Set("Vary", "Accept-Language") })
	})
	if st.objectCount() != 0 {
		t.Fatalf("non-AE Vary must not be written")
	}
}

func TestT5VariantIsolation(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)
	origin := &t5Origin{build: func() *http.Response { return t5Response("hello", nil) }}

	for _, ae := range []string{"gzip", "identity"} {
		resp, err := eng.RoundTrip(t5Request(t, http.MethodGet, "/assets/a.css", ae), origin)
		if err != nil {
			t.Fatalf("ae=%s roundtrip: %v", ae, err)
		}
		body, readErr := io.ReadAll(resp.Body)
		closeErr := resp.Body.Close()
		if readErr != nil || closeErr != nil {
			t.Fatalf("ae=%s body read=%v close=%v", ae, readErr, closeErr)
		}
		if string(body) != "hello" {
			t.Fatalf("ae=%s body=%q", ae, body)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ae=%s status = %d", ae, resp.StatusCode)
		}
		if got := resp.Header.Get("X-Cloudflared-Cache"); got != "MISS" {
			t.Fatalf("ae=%s status header = %q, want MISS", ae, got)
		}
		if got := resp.Header.Get("Content-Type"); got != "text/css" {
			t.Fatalf("ae=%s Content-Type = %q, want text/css", ae, got)
		}
	}
	if origin.calls != 2 {
		t.Fatalf("origin calls = %d, want 2", origin.calls)
	}
	if st.objectCount() != 2 {
		t.Fatalf("variant isolation count = %d, want 2", st.objectCount())
	}
}

func TestT5GenerationStaleRollsBack(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	id := t4cIdentityN(1)
	sw, err := st.beginStream(context.Background(), id, t4dMetadata(t, id, "hello"), 1024, durabilityNone)
	if err != nil {
		t.Fatalf("beginStream: %v", err)
	}
	if _, err := sw.Write([]byte("hello")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	if err := sw.finish(context.Background(), 5, true); !errors.Is(err, errGenerationStale) {
		t.Fatalf("finish error = %v, want stale", err)
	}
	if st.objectCount() != 0 {
		t.Fatalf("stale commit must not register")
	}
	paths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cRequireMissing(t, paths.Body)
	t4cRequireMissing(t, paths.Metadata)
}

func TestT5StoreClosedDoesNotWrite(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)
	if err := st.shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	_, body := t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello", nil)
	})
	if body != "hello" || st.objectCount() != 0 {
		t.Fatalf("body=%q count=%d", body, st.objectCount())
	}
}

func TestT5DurabilityMapping(t *testing.T) {
	cases := []struct {
		name     string
		mode     Durability
		wantSync int
	}{
		{"none", DurabilityNone, 0},
		{"meta", DurabilityMeta, 2},
		{"full", DurabilityFull, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := newStoreFS()
			syncs, dirSyncs := 0, 0
			origCreate := fs.createTemp
			fs.createTemp = func(dir, pattern string) (storeFile, error) {
				f, err := origCreate(dir, pattern)
				if err != nil {
					return nil, err
				}
				return &t4bCountingFile{storeFile: f, syncs: &syncs}, nil
			}
			origSync := fs.syncDir
			fs.syncDir = func(path string) error {
				dirSyncs++
				return origSync(path)
			}
			st, _ := t5NewStore(t, fs, t5Limits())
			eng := t5Engine(t, st, tc.mode)
			_, _ = t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), func() *http.Response {
				return t5Response("hello", nil)
			})
			if st.objectCount() != 1 {
				t.Fatalf("count = %d", st.objectCount())
			}
			if syncs != tc.wantSync {
				t.Fatalf("file syncs = %d, want %d", syncs, tc.wantSync)
			}
			wantDir := tc.wantSync
			if dirSyncs != wantDir {
				t.Fatalf("dir syncs = %d, want %d", dirSyncs, wantDir)
			}
		})
	}
}

func TestT5ConcurrentDistinctKeys(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)

	const workers = 4
	reqs := make([]*http.Request, workers)
	for i := 0; i < workers; i++ {
		reqs[i] = t5Request(t, http.MethodGet, "/assets/f"+string(rune('a'+i))+".css", "gzip")
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			origin := &t5Origin{build: func() *http.Response { return t5Response("hello", nil) }}
			resp, err := eng.RoundTrip(reqs[n], origin)
			if err != nil {
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}(i)
	}
	wg.Wait()
	if st.objectCount() != workers {
		t.Fatalf("committed = %d, want %d", st.objectCount(), workers)
	}
}

func TestT5MetadataHasNoSecrets(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)
	_, _ = t5RoundTrip(t, eng, t5Request(t, http.MethodGet, "/assets/a.css", "gzip"), func() *http.Response {
		return t5Response("hello", nil)
	})
	if st.objectCount() != 1 {
		t.Fatalf("count = %d", st.objectCount())
	}
	entry := st.index.snapshot()[0]
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	raw, err := os.ReadFile(paths.Metadata)
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	text := string(raw)
	for _, forbidden := range []string{"example.com", "/assets/a.css", "Authorization", "Cookie", "gzip"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("metadata leaks %q: %s", forbidden, text)
		}
	}
}
