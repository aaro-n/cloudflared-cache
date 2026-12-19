package cache

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

type t7CtxKey string

type t7Origin struct {
	calls    int
	requests []*http.Request
	respond  func(call int, r *http.Request) (*http.Response, error)
}

func (o *t7Origin) RoundTrip(r *http.Request) (*http.Response, error) {
	o.calls++
	o.requests = append(o.requests, r)
	return o.respond(o.calls, r)
}

func t7EngineConfig() Config {
	cfg := DefaultConfig()
	cfg.Enabled = true
	ttl := time.Minute
	cfg.Rules = []Rule{{
		Name:         "t7",
		Hosts:        []string{"*"},
		PathPrefixes: []string{"/assets/"},
		Methods:      []string{http.MethodGet, http.MethodHead},
		Enabled:      true,
		TTL:          &ttl,
	}}
	return cfg
}

func t7EngineStore(t *testing.T, engineNow time.Time) (*Engine, *store, objectLayout) {
	t.Helper()
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	cfg := t7EngineConfig()
	cfg.DiskPath = layout.root
	eng := newTestEngine(t, cfg)
	eng.now = func() time.Time { return engineNow }
	eng.attachStore(st)
	return eng, st, layout
}

func t7Request(t *testing.T, method, path string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, "https://example.com"+path, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Host = "example.com"
	req.Header.Set("Accept-Encoding", "gzip")
	return req
}

func t7Identity(t *testing.T, eng *Engine, req *http.Request) objectIdentity {
	t.Helper()
	decision := eng.evaluateRequest(req)
	id, ok := eng.lookupIdentity(req, decision)
	if !ok {
		t.Fatalf("request must be cacheable: reason=%s", decision.reason)
	}
	return id
}

func t7CommitOldObject(t *testing.T, st *store, id objectIdentity, body string, status int, mutate func(*storedMetadata)) publishedObject {
	t.Helper()
	meta := t4dMetadata(t, id, body)
	meta.Status = status
	if meta.ETag != "" {
		meta.Header.Set("Etag", meta.ETag)
	}
	if meta.LastModified != "" {
		meta.Header.Set("Last-Modified", meta.LastModified)
	}
	if mutate != nil {
		mutate(&meta)
	}
	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire write: %v", err)
	}
	defer lease.release()
	pub, err := st.commitObject(context.Background(), lease, meta, strings.NewReader(body), 1024, durabilityNone)
	if err != nil {
		t.Fatalf("commit old object: %v", err)
	}
	return pub
}

func t7Response(status int, header http.Header, body string) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Status:        http.StatusText(status),
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        header,
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func t7NotModifiedHeader(cacheControl string) http.Header {
	h := http.Header{
		"Cache-Control": {cacheControl},
		"Etag":          {`"abc"`},
	}
	return h
}

func t7NotModifiedResponse() *http.Response {
	return &http.Response{
		StatusCode: http.StatusNotModified,
		Status:     "304 Not Modified",
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     t7NotModifiedHeader("max-age=60"),
		Body:       io.NopCloser(strings.NewReader("")),
	}
}

func t7ReadBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	if resp == nil || resp.Body == nil {
		return ""
	}
	data, err := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if closeErr != nil {
		t.Fatalf("close body: %v", closeErr)
	}
	return string(data)
}

func t7CacheableHeader() http.Header {
	return http.Header{
		"Cache-Control": {"max-age=60"},
		"Content-Type":  {"text/plain"},
	}
}

func TestT7ClientConditionalRequestsFullyBypass(t *testing.T) {
	for _, name := range []string{"If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since"} {
		t.Run(name, func(t *testing.T) {
			engineNow := t4cNow
			eng, st, _ := t7EngineStore(t, engineNow)
			baseReq := t7Request(t, http.MethodGet, "/assets/a.css")
			id := t7Identity(t, eng, baseReq)
			oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, func(meta *storedMetadata) {
				meta.Freshness.FreshUntil = engineNow.Add(time.Minute)
			})

			req := t7Request(t, http.MethodGet, "/assets/a.css")
			req.Header.Set(name, `"cond"`)
			origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
				return t7Response(http.StatusOK, t7CacheableHeader(), "new"), nil
			}}
			resp, err := eng.RoundTrip(req, origin)
			if err != nil {
				t.Fatalf("roundtrip: %v", err)
			}
			if body := t7ReadBody(t, resp); body != "new" {
				t.Fatalf("body = %q, want origin new", body)
			}
			if origin.calls != 1 {
				t.Fatalf("origin calls = %d, want 1", origin.calls)
			}
			if origin.requests[0].Header.Get(name) == "" {
				t.Fatalf("origin must receive client conditional header %s", name)
			}
			entry, ok := st.entry(id)
			if !ok || entry.Generation != oldPub.Generation {
				t.Fatalf("conditional request must not write cache: entry=%+v ok=%v, old gen=%d", entry, ok, oldPub.Generation)
			}
			meta, err := st.readMetadata(id)
			if err != nil || meta.BodySHA256 == "" {
				t.Fatalf("old metadata changed: %+v err=%v", meta, err)
			}

			origin2 := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
				t.Fatal("fresh old object should HIT without origin")
				return nil, nil
			}}
			req2 := t7Request(t, http.MethodGet, "/assets/a.css")
			resp2, err := eng.RoundTrip(req2, origin2)
			if err != nil {
				t.Fatalf("second roundtrip: %v", err)
			}
			if body := t7ReadBody(t, resp2); body != "old" {
				t.Fatalf("second body = %q, want old", body)
			}
			if origin2.calls != 0 {
				t.Fatalf("second origin calls = %d, want 0", origin2.calls)
			}
		})
	}
}

func TestT7ValidatorSelection(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(*storedMetadata)
		wantETag string
		wantLM   string
		reval    bool
	}{
		{
			name:     "etag",
			wantETag: `"abc"`,
			reval:    true,
		},
		{
			name: "last-modified",
			mutate: func(meta *storedMetadata) {
				meta.Header.Del("Etag")
				meta.ETag = ""
				meta.LastModified = "Wed, 21 Oct 2015 07:28:00 GMT"
				meta.Header.Set("Last-Modified", meta.LastModified)
			},
			wantLM: "Wed, 21 Oct 2015 07:28:00 GMT",
			reval:  true,
		},
		{
			name: "none",
			mutate: func(meta *storedMetadata) {
				meta.Header.Del("Etag")
				meta.ETag = ""
				meta.LastModified = ""
				meta.Header.Del("Last-Modified")
			},
			reval: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engineNow := t4cNow.Add(time.Hour)
			eng, st, _ := t7EngineStore(t, engineNow)
			req := t7Request(t, http.MethodGet, "/assets/a.css")
			id := t7Identity(t, eng, req)
			t7CommitOldObject(t, st, id, "old", http.StatusOK, tc.mutate)
			origin := &t7Origin{respond: func(call int, r *http.Request) (*http.Response, error) {
				if !tc.reval {
					return t7Response(http.StatusOK, t7CacheableHeader(), "fresh"), nil
				}
				if got := r.Header.Get("If-None-Match"); got != tc.wantETag {
					t.Fatalf("If-None-Match = %q, want %q", got, tc.wantETag)
				}
				if got := r.Header.Get("If-Modified-Since"); got != tc.wantLM {
					t.Fatalf("If-Modified-Since = %q, want %q", got, tc.wantLM)
				}
				return t7NotModifiedResponse(), nil
			}}
			resp, err := eng.RoundTrip(req, origin)
			if err != nil {
				t.Fatalf("roundtrip: %v", err)
			}
			body := t7ReadBody(t, resp)
			if tc.reval {
				if body != "old" {
					t.Fatalf("body = %q, want old", body)
				}
				if origin.calls != 1 {
					t.Fatalf("origin calls = %d, want 1", origin.calls)
				}
			} else {
				if body != "fresh" {
					t.Fatalf("body = %q, want fresh MISS", body)
				}
				if origin.calls != 1 {
					t.Fatalf("origin calls = %d, want 1", origin.calls)
				}
				if headerHasKey(origin.requests[0].Header, "If-None-Match") || headerHasKey(origin.requests[0].Header, "If-Modified-Since") {
					t.Fatalf("no-validator request must not be conditional: %v", origin.requests[0].Header)
				}
			}
		})
	}
}

func TestT7Revalidate304SuccessServesStoredStatusAndRefreshes(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNonAuthoritativeInfo} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			engineNow := t4cNow.Add(time.Hour)
			eng, st, _ := t7EngineStore(t, engineNow)
			req := t7Request(t, http.MethodGet, "/assets/a.css")
			id := t7Identity(t, eng, req)
			oldPub := t7CommitOldObject(t, st, id, "old", status, nil)
			origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
				h := t7NotModifiedHeader("max-age=60")
				h.Set("Content-Language", "fr")
				h.Add("Set-Cookie", "s=1")
				resp := t7NotModifiedResponse()
				resp.Header = h
				return resp, nil
			}}
			resp, err := eng.RoundTrip(req, origin)
			if err != nil {
				t.Fatalf("roundtrip: %v", err)
			}
			if resp.StatusCode != status {
				t.Fatalf("final status = %d, want %d", resp.StatusCode, status)
			}
			if resp.Header.Get("Cache-Control") != "max-age=60" || resp.Header.Get("Content-Language") != "fr" {
				t.Fatalf("final headers = %v", resp.Header)
			}
			if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len("old")) {
				t.Fatalf("final Content-Length = %q", got)
			}
			if headerHasKey(resp.Header, "Age") != true {
				t.Fatal("final response must include recomputed Age")
			}
			if got := resp.Header.Get("Set-Cookie"); got != "s=1" {
				t.Fatalf("current response Set-Cookie = %q", got)
			}
			if body := t7ReadBody(t, resp); body != "old" {
				t.Fatalf("body = %q, want old", body)
			}
			if origin.calls != 1 {
				t.Fatalf("origin calls = %d, want 1", origin.calls)
			}
			if got := origin.requests[0].Header.Get("If-None-Match"); got != `"abc"` {
				t.Fatalf("revalidation If-None-Match = %q", got)
			}
			entry, ok := st.entry(id)
			if !ok || entry.Generation != oldPub.Generation+1 || entry.Status != status {
				t.Fatalf("entry after refresh = %+v ok=%v", entry, ok)
			}
			meta, err := st.readMetadata(id)
			if err != nil {
				t.Fatalf("read refreshed metadata: %v", err)
			}
			if meta.Generation != oldPub.Generation+1 || meta.BodyLength != int64(len("old")) {
				t.Fatalf("refreshed metadata = %+v", meta)
			}
			if headerHasKey(meta.Header, "Set-Cookie") {
				t.Fatal("refreshed metadata must not contain Set-Cookie")
			}
			if meta.Header.Get("Content-Language") != "fr" {
				t.Fatalf("refreshed Content-Language = %q", meta.Header.Get("Content-Language"))
			}
			if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
				t.Fatalf("old body must be cleaned after response close: %v", err)
			}

			origin2 := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
				t.Fatal("refreshed fresh object must HIT")
				return nil, nil
			}}
			req2 := t7Request(t, http.MethodGet, "/assets/a.css")
			resp2, err := eng.RoundTrip(req2, origin2)
			if err != nil {
				t.Fatalf("second roundtrip: %v", err)
			}
			if resp2.StatusCode != status {
				t.Fatalf("second status = %d, want %d", resp2.StatusCode, status)
			}
			if headerHasKey(resp2.Header, "Set-Cookie") {
				t.Fatalf("subsequent HIT must not replay Set-Cookie: %v", resp2.Header.Values("Set-Cookie"))
			}
			if body := t7ReadBody(t, resp2); body != "old" {
				t.Fatalf("second body = %q, want old", body)
			}
			if origin2.calls != 0 {
				t.Fatalf("second origin calls = %d, want 0", origin2.calls)
			}
		})
	}
}

type t7ErrorBody struct {
	data []byte
	err  error
	sent bool
}

func (b *t7ErrorBody) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		n := copy(p, b.data)
		return n, b.err
	}
	return 0, b.err
}

func (b *t7ErrorBody) Close() error { return nil }

func TestT7Revalidate200ReplacesOrRetires(t *testing.T) {
	t.Run("cacheable complete 200 replaces", func(t *testing.T) {
		engineNow := t4cNow.Add(time.Hour)
		eng, st, _ := t7EngineStore(t, engineNow)
		req := t7Request(t, http.MethodGet, "/assets/a.css")
		id := t7Identity(t, eng, req)
		oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
		origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
			return t7Response(http.StatusOK, http.Header{
				"Cache-Control": {"max-age=120"},
				"Content-Type":  {"text/plain"},
			}, "newbody"), nil
		}}
		resp, err := eng.RoundTrip(req, origin)
		if err != nil {
			t.Fatalf("roundtrip: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		if body := t7ReadBody(t, resp); body != "newbody" {
			t.Fatalf("body = %q", body)
		}
		if origin.calls != 1 || origin.requests[0].Header.Get("If-None-Match") != `"abc"` {
			t.Fatalf("origin calls=%d request=%v", origin.calls, origin.requests)
		}
		entry, ok := st.entry(id)
		if !ok || entry.Generation != oldPub.Generation+1 {
			t.Fatalf("entry after 200 replacement = %+v ok=%v", entry, ok)
		}
		if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
			t.Fatalf("old body must be replaced: %v", err)
		}
		origin2 := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
			t.Fatal("new fresh object must HIT")
			return nil, nil
		}}
		resp2, err := eng.RoundTrip(t7Request(t, http.MethodGet, "/assets/a.css"), origin2)
		if err != nil {
			t.Fatalf("second roundtrip: %v", err)
		}
		if body := t7ReadBody(t, resp2); body != "newbody" {
			t.Fatalf("second body = %q", body)
		}
		if origin2.calls != 0 {
			t.Fatalf("second origin calls = %d", origin2.calls)
		}
	})

	t.Run("non-cacheable 200 retires old", func(t *testing.T) {
		engineNow := t4cNow.Add(time.Hour)
		eng, st, _ := t7EngineStore(t, engineNow)
		req := t7Request(t, http.MethodGet, "/assets/a.css")
		id := t7Identity(t, eng, req)
		oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
		origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
			return t7Response(http.StatusOK, http.Header{
				"Cache-Control": {"no-store"},
				"Content-Type":  {"text/plain"},
			}, "nope"), nil
		}}
		resp, err := eng.RoundTrip(req, origin)
		if err != nil {
			t.Fatalf("roundtrip: %v", err)
		}
		if body := t7ReadBody(t, resp); body != "nope" {
			t.Fatalf("body = %q", body)
		}
		if origin.calls != 1 {
			t.Fatalf("origin calls = %d, want 1", origin.calls)
		}
		if _, ok := st.entry(id); ok {
			t.Fatal("non-cacheable 200 must retire old object")
		}
		if _, err := os.Stat(oldPub.MetadataPath); !os.IsNotExist(err) {
			t.Fatalf("old metadata must be removed: %v", err)
		}
		if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
			t.Fatalf("retired old body must be cleaned synchronously: %v", err)
		}
	})

	t.Run("incomplete 200 retires old", func(t *testing.T) {
		engineNow := t4cNow.Add(time.Hour)
		eng, st, _ := t7EngineStore(t, engineNow)
		req := t7Request(t, http.MethodGet, "/assets/a.css")
		id := t7Identity(t, eng, req)
		oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
		origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				Status:        "200 OK",
				Proto:         "HTTP/1.1",
				ProtoMajor:    1,
				ProtoMinor:    1,
				Header:        http.Header{"Cache-Control": {"max-age=120"}, "Content-Type": {"text/plain"}},
				Body:          &t7ErrorBody{data: []byte("short"), err: errT4DInjected},
				ContentLength: 10,
			}, nil
		}}
		resp, err := eng.RoundTrip(req, origin)
		if err != nil {
			t.Fatalf("roundtrip: %v", err)
		}
		_, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if !errors.Is(readErr, errT4DInjected) {
			t.Fatalf("body read error = %v, want injected", readErr)
		}
		if origin.calls != 1 {
			t.Fatalf("origin calls = %d, want 1", origin.calls)
		}
		if _, ok := st.entry(id); ok {
			t.Fatal("incomplete 200 must retire old object")
		}
		if _, err := os.Stat(oldPub.MetadataPath); !os.IsNotExist(err) {
			t.Fatalf("old metadata must be removed: %v", err)
		}
		if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
			t.Fatalf("retired old body must be cleaned synchronously: %v", err)
		}
	})
}

func TestT7Revalidate404And410DeregisterOld(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			engineNow := t4cNow.Add(time.Hour)
			eng, st, _ := t7EngineStore(t, engineNow)
			req := t7Request(t, http.MethodGet, "/assets/a.css")
			id := t7Identity(t, eng, req)
			oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
			origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
				return t7Response(status, http.Header{"Content-Type": {"text/plain"}}, "gone"), nil
			}}
			resp, err := eng.RoundTrip(req, origin)
			if err != nil {
				t.Fatalf("roundtrip: %v", err)
			}
			if resp.StatusCode != status {
				t.Fatalf("status = %d, want %d", resp.StatusCode, status)
			}
			if body := t7ReadBody(t, resp); body != "gone" {
				t.Fatalf("body = %q", body)
			}
			if origin.calls != 1 {
				t.Fatalf("origin calls = %d, want 1", origin.calls)
			}
			if _, ok := st.entry(id); ok {
				t.Fatal("404/410 must logically deregister old object")
			}
			if _, err := os.Stat(oldPub.MetadataPath); !os.IsNotExist(err) {
				t.Fatalf("old metadata must be removed: %v", err)
			}
			if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
				t.Fatalf("retired old body must be cleaned synchronously: %v", err)
			}

			origin2 := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
				return t7Response(http.StatusOK, t7CacheableHeader(), "recovered"), nil
			}}
			resp2, err := eng.RoundTrip(t7Request(t, http.MethodGet, "/assets/a.css"), origin2)
			if err != nil {
				t.Fatalf("second roundtrip: %v", err)
			}
			if body := t7ReadBody(t, resp2); body != "recovered" {
				t.Fatalf("second body = %q", body)
			}
			if origin2.calls != 1 {
				t.Fatalf("no negative cache: second origin calls = %d, want 1", origin2.calls)
			}
		})
	}
}

func TestT7Revalidate5xxAndNetworkErrorKeepOld(t *testing.T) {
	for _, status := range []int{500, 502, 503, 504, 599} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			engineNow := t4cNow.Add(time.Hour)
			eng, st, _ := t7EngineStore(t, engineNow)
			req := t7Request(t, http.MethodGet, "/assets/a.css")
			id := t7Identity(t, eng, req)
			oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
			origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
				return t7Response(status, http.Header{"Content-Type": {"text/plain"}}, "err"), nil
			}}
			resp, err := eng.RoundTrip(req, origin)
			if err != nil {
				t.Fatalf("roundtrip: %v", err)
			}
			if resp.StatusCode != status {
				t.Fatalf("status = %d, want %d", resp.StatusCode, status)
			}
			if body := t7ReadBody(t, resp); body != "err" {
				t.Fatalf("body = %q", body)
			}
			if origin.calls != 1 {
				t.Fatalf("origin calls = %d, want 1", origin.calls)
			}
			if entry, ok := st.entry(id); !ok || entry.Generation != oldPub.Generation {
				t.Fatalf("old entry changed: %+v ok=%v", entry, ok)
			}
			if _, err := os.Stat(oldPub.MetadataPath); err != nil {
				t.Fatalf("old metadata must remain: %v", err)
			}
			if _, err := os.Stat(oldPub.BodyPath); err != nil {
				t.Fatalf("old body must remain: %v", err)
			}
			if body := t7ReadStoredBody(t, st, id); body != "old" {
				t.Fatalf("retained old body = %q, want old", body)
			}
		})
	}

	t.Run("network error", func(t *testing.T) {
		engineNow := t4cNow.Add(time.Hour)
		eng, st, _ := t7EngineStore(t, engineNow)
		req := t7Request(t, http.MethodGet, "/assets/a.css")
		id := t7Identity(t, eng, req)
		oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
		origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
			return nil, errT4DInjected
		}}
		resp, err := eng.RoundTrip(req, origin)
		if !errors.Is(err, errT4DInjected) || resp != nil {
			t.Fatalf("resp=%v err=%v, want injected error", resp, err)
		}
		if origin.calls != 1 {
			t.Fatalf("origin calls = %d, want 1", origin.calls)
		}
		if entry, ok := st.entry(id); !ok || entry.Generation != oldPub.Generation {
			t.Fatalf("old entry changed: %+v ok=%v", entry, ok)
		}
		if _, err := os.Stat(oldPub.MetadataPath); err != nil {
			t.Fatalf("old metadata must remain: %v", err)
		}
		if _, err := os.Stat(oldPub.BodyPath); err != nil {
			t.Fatalf("old body must remain: %v", err)
		}
		if body := t7ReadStoredBody(t, st, id); body != "old" {
			t.Fatalf("retained old body = %q, want old", body)
		}
	})
}

func TestT7Revalidate304FailureFallsBackOnceUnconditionally(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	origin := &t7Origin{respond: func(call int, r *http.Request) (*http.Response, error) {
		if call == 1 {
			if r.Header.Get("If-None-Match") != `"abc"` {
				t.Fatalf("first call missing conditional header: %v", r.Header)
			}
			r.URL.Path = "/mutated"
			r.Host = "mutated.example"
			r.Method = http.MethodHead
			r.Header.Set("X-Mutated", "1")
			resp := t7NotModifiedResponse()
			resp.Header = http.Header{"Cache-Control": {"max-age=60"}, "Etag": {`"wrong"`}}
			return resp, nil
		}
		if r.Method != http.MethodGet || r.URL.Path != "/assets/a.css" || r.Host != "example.com" {
			t.Fatalf("fallback request was mutated: method=%s path=%s host=%s", r.Method, r.URL.Path, r.Host)
		}
		if headerHasKey(r.Header, "X-Mutated") {
			t.Fatalf("fallback leaked mutated header: %v", r.Header)
		}
		for _, name := range []string{"If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since", "If-Range"} {
			if headerHasKey(r.Header, name) {
				t.Fatalf("fallback must be unconditional, found %s", name)
			}
		}
		return t7Response(http.StatusOK, t7CacheableHeader(), "fresh"), nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if body := t7ReadBody(t, resp); body != "fresh" {
		t.Fatalf("body = %q", body)
	}
	if origin.calls != 2 {
		t.Fatalf("origin calls = %d, want 2 (one conditional, one fallback)", origin.calls)
	}
	if _, ok := st.entry(id); !ok {
		t.Fatal("fallback 200 should be cached as normal MISS")
	}
	if _, err := os.Stat(oldPub.MetadataPath); err != nil {
		// Metadata may now describe the fallback generation; it must exist.
		t.Fatalf("metadata missing after fallback: %v", err)
	}

	origin2 := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		t.Fatal("fallback object should HIT without another origin call")
		return nil, nil
	}}
	resp2, err := eng.RoundTrip(t7Request(t, http.MethodGet, "/assets/a.css"), origin2)
	if err != nil {
		t.Fatalf("second roundtrip: %v", err)
	}
	if body := t7ReadBody(t, resp2); body != "fresh" {
		t.Fatalf("second body = %q", body)
	}
	if origin2.calls != 0 {
		t.Fatalf("second origin calls = %d, want 0", origin2.calls)
	}
}

func TestT7RequestSnapshotIsolationAndUnconditionalRebuild(t *testing.T) {
	ctx := context.WithValue(context.Background(), t7CtxKey("k"), "v")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.com/assets/a.css?x=1", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Host = "example.com"
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("X-Test", "orig")
	for _, name := range []string{"If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since", "If-Range"} {
		req.Header.Set(name, "orig-"+name)
	}
	snap := snapshotIngressRequest(req)

	req.URL.Path = "/changed"
	req.Host = "changed.example"
	req.Method = http.MethodPost
	req.Header.Set("X-Test", "changed")
	req.Header.Set("X-New", "1")

	cond := snap.conditionalRequest(ctx, true, `"abc"`)
	if cond.Method != http.MethodGet || cond.URL.Path != "/assets/a.css" || cond.URL.RawQuery != "x=1" || cond.Host != "example.com" {
		t.Fatalf("conditional request not rebuilt: method=%s path=%s query=%s host=%s", cond.Method, cond.URL.Path, cond.URL.RawQuery, cond.Host)
	}
	if cond.Header.Get("X-Test") != "orig" || headerHasKey(cond.Header, "X-New") {
		t.Fatalf("conditional headers not isolated: %v", cond.Header)
	}
	if cond.Header.Get("If-None-Match") != `"abc"` {
		t.Fatalf("conditional validator = %q", cond.Header.Get("If-None-Match"))
	}
	for _, name := range []string{"If-Modified-Since", "If-Match", "If-Unmodified-Since", "If-Range"} {
		if headerHasKey(cond.Header, name) {
			t.Fatalf("conditional request kept stale %s", name)
		}
	}
	if cond.Context().Value(t7CtxKey("k")) != "v" {
		t.Fatal("conditional request must preserve original context values")
	}
	cond.URL.Path = "/cond-mutated"
	cond.Header.Set("X-Test", "cond")
	cond.Header.Set("If-None-Match", "changed")

	uncond := snap.unconditionalRequest(ctx)
	if uncond.Method != http.MethodGet || uncond.URL.Path != "/assets/a.css" || uncond.URL.RawQuery != "x=1" || uncond.Host != "example.com" {
		t.Fatalf("unconditional request not rebuilt: method=%s path=%s query=%s host=%s", uncond.Method, uncond.URL.Path, uncond.URL.RawQuery, uncond.Host)
	}
	if uncond.Header.Get("X-Test") != "orig" {
		t.Fatalf("unconditional headers mutated: %v", uncond.Header)
	}
	for _, name := range []string{"If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since", "If-Range"} {
		if headerHasKey(uncond.Header, name) {
			t.Fatalf("unconditional request kept %s", name)
		}
	}
	if uncond.Context().Value(t7CtxKey("k")) != "v" {
		t.Fatal("unconditional request must preserve original context values")
	}
	uncond.Header.Set("X-Test", "uncond")
	again := snap.newRequest(ctx)
	if again.Header.Get("X-Test") != "orig" {
		t.Fatalf("snapshot header was mutated through built request: %v", again.Header)
	}
	if again.URL.Path != "/assets/a.css" {
		t.Fatalf("snapshot URL was mutated: %s", again.URL.Path)
	}
	if !snap.headerHasOriginalConditionals() {
		t.Fatal("snapshot itself should remain independent")
	}
}

func (s *requestSnapshot) headerHasOriginalConditionals() bool {
	for _, name := range []string{"If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since", "If-Range"} {
		if !headerHasKey(s.header, name) {
			return false
		}
	}
	return true
}

func TestT7RevalidateGenerationStale(t *testing.T) {
	t.Run("current object serviceable is served as HIT", func(t *testing.T) {
		engineNow := t4cNow.Add(time.Hour)
		eng, st, _ := t7EngineStore(t, engineNow)
		req := t7Request(t, http.MethodGet, "/assets/a.css")
		id := t7Identity(t, eng, req)
		t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
		origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
			t7CommitOldObject(t, st, id, "newer", http.StatusOK, func(meta *storedMetadata) {
				meta.Freshness.FreshUntil = engineNow.Add(time.Minute)
			})
			return t7NotModifiedResponse(), nil
		}}
		resp, err := eng.RoundTrip(req, origin)
		if err != nil {
			t.Fatalf("roundtrip: %v", err)
		}
		if body := t7ReadBody(t, resp); body != "newer" {
			t.Fatalf("body = %q, want newer current object", body)
		}
		if origin.calls != 1 {
			t.Fatalf("origin calls = %d, want 1 (current object HIT, no fallback)", origin.calls)
		}
	})

	t.Run("current object missing falls back once unconditionally", func(t *testing.T) {
		engineNow := t4cNow.Add(time.Hour)
		eng, st, _ := t7EngineStore(t, engineNow)
		req := t7Request(t, http.MethodGet, "/assets/a.css")
		id := t7Identity(t, eng, req)
		t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
		origin := &t7Origin{respond: func(call int, r *http.Request) (*http.Response, error) {
			if call == 1 {
				if err := st.invalidate(context.Background(), id); err != nil {
					t.Fatalf("invalidate old: %v", err)
				}
				return t7NotModifiedResponse(), nil
			}
			for _, name := range []string{"If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since", "If-Range"} {
				if headerHasKey(r.Header, name) {
					t.Fatalf("fallback must be unconditional, found %s", name)
				}
			}
			return t7Response(http.StatusOK, t7CacheableHeader(), "fallback"), nil
		}}
		resp, err := eng.RoundTrip(req, origin)
		if err != nil {
			t.Fatalf("roundtrip: %v", err)
		}
		if body := t7ReadBody(t, resp); body != "fallback" {
			t.Fatalf("body = %q, want fallback", body)
		}
		if origin.calls != 2 {
			t.Fatalf("origin calls = %d, want 2", origin.calls)
		}
	})
}

func TestT7RevalidateClientCancelKeepsOldObject(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	baseReq := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, baseReq)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	ctx, cancel := context.WithCancel(context.Background())
	req := t7Request(t, http.MethodGet, "/assets/a.css").WithContext(ctx)
	origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		cancel()
		return t7NotModifiedResponse(), nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if !errors.Is(err, context.Canceled) || resp != nil {
		t.Fatalf("resp=%v err=%v, want context.Canceled", resp, err)
	}
	if origin.calls != 1 {
		t.Fatalf("origin calls = %d, want 1", origin.calls)
	}
	if entry, ok := st.entry(id); !ok || entry.Generation != oldPub.Generation {
		t.Fatalf("old entry changed on client cancel: %+v ok=%v", entry, ok)
	}
	if _, err := os.Stat(oldPub.MetadataPath); err != nil {
		t.Fatalf("old metadata must remain: %v", err)
	}
	if _, err := os.Stat(oldPub.BodyPath); err != nil {
		t.Fatalf("old body must remain: %v", err)
	}
}

func TestT7RevalidateVerifiedCommitFailureServesOldBody(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origCreateTemp := fs.createTemp
	failMetaTemp := false
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if failMetaTemp && strings.HasPrefix(pattern, "meta-") {
			return nil, errT4DInjected
		}
		return origCreateTemp(dir, pattern)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	cfg := t7EngineConfig()
	cfg.DiskPath = layout.root
	eng := newTestEngine(t, cfg)
	engineNow := t4cNow.Add(time.Hour)
	eng.now = func() time.Time { return engineNow }
	eng.attachStore(st)

	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	failMetaTemp = true
	origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		resp := t7NotModifiedResponse()
		resp.Header = t7NotModifiedHeader("max-age=120")
		return resp, nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); got != "max-age=120" {
		t.Fatalf("merged header not served: %q", got)
	}
	if origin.calls != 1 {
		t.Fatalf("verified commit failure must not refetch: calls=%d", origin.calls)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("old object must be retired from service index")
	}
	if _, err := os.Stat(oldPub.MetadataPath); !os.IsNotExist(err) {
		t.Fatalf("old metadata must be removed by retirement: %v", err)
	}
	ledgerID := ledgerIDFor(id, oldPub.Generation)
	rec, ok := t7LedgerRecord(t, st, ledgerID)
	if !ok || rec.Phase != ledgerPhaseRetired {
		t.Fatalf("retired ledger record = %+v ok=%v", rec, ok)
	}
	if _, err := os.Stat(oldPub.BodyPath); err != nil {
		t.Fatalf("pinned old body must remain before response completes: %v", err)
	}
	data, readErr := io.ReadAll(resp.Body)
	if readErr != nil || string(data) != "old" {
		t.Fatalf("body = %q readErr=%v, want verified old body", data, readErr)
	}
	if _, err := os.Stat(oldPub.BodyPath); err != nil {
		t.Fatalf("pinned old body must remain until response closes: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close response body: %v", err)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerID); ok {
		t.Fatal("retired ledger must be removed after last reader releases")
	}
	if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("old body must be cleaned after last reader releases: %v", err)
	}
}

func TestT7Revalidate304OldBodyCorruptionRetiresAndFallsBack(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	if err := os.WriteFile(oldPub.BodyPath, []byte("OLD"), 0o600); err != nil {
		t.Fatalf("corrupt old body: %v", err)
	}
	origin := &t7Origin{respond: func(call int, r *http.Request) (*http.Response, error) {
		if call == 1 {
			return t7NotModifiedResponse(), nil
		}
		for _, name := range []string{"If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since", "If-Range"} {
			if headerHasKey(r.Header, name) {
				t.Fatalf("fallback must be unconditional, found %s", name)
			}
		}
		return t7Response(http.StatusOK, t7CacheableHeader(), "fresh"), nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if body := t7ReadBody(t, resp); body != "fresh" {
		t.Fatalf("body = %q, want fallback fresh", body)
	}
	if origin.calls != 2 {
		t.Fatalf("origin calls = %d, want 2", origin.calls)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerIDFor(id, oldPub.Generation)); ok {
		t.Fatal("corrupt old object retirement must be cleaned synchronously")
	}
	if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("retired corrupt body must be cleaned: %v", err)
	}
}

func TestT7RevalidatePreCopyCapacityFailureRetiresAndFallsBack(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	usage := t7Usage(t, st)
	st.mu.Lock()
	st.limits.MaxSize = usage
	st.mu.Unlock()

	origin := &t7Origin{respond: func(call int, r *http.Request) (*http.Response, error) {
		if call == 1 {
			return t7NotModifiedResponse(), nil
		}
		return t7Response(http.StatusOK, t7CacheableHeader(), "fallback"), nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if body := t7ReadBody(t, resp); body != "fallback" {
		t.Fatalf("body = %q, want fallback", body)
	}
	if origin.calls != 2 {
		t.Fatalf("origin calls = %d, want 2", origin.calls)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("old object must be retired after pre-copy refresh failure")
	}
}
