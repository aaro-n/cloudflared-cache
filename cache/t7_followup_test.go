package cache

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"
)

func t7ReadStoredBody(t *testing.T, st *store, id objectIdentity) string {
	t.Helper()
	reader, _, err := st.openObjectEntry(context.Background(), id)
	if err != nil {
		t.Fatalf("open stored object: %v", err)
	}
	data, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil {
		t.Fatalf("read stored body: readErr=%v closeErr=%v", readErr, closeErr)
	}
	return string(data)
}

func TestT7Revalidate503ThenSuccessful304Refreshes(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)

	origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		return t7Response(http.StatusServiceUnavailable, http.Header{"Content-Type": {"text/plain"}}, "err"), nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("first roundtrip: %v", err)
	}
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("first status = %d, want 503", resp.StatusCode)
	}
	if body := t7ReadBody(t, resp); body != "err" {
		t.Fatalf("first body = %q", body)
	}
	if origin.calls != 1 {
		t.Fatalf("first origin calls = %d, want 1", origin.calls)
	}
	if entry, ok := st.entry(id); !ok || entry.Generation != oldPub.Generation {
		t.Fatalf("old entry changed after 503: %+v ok=%v", entry, ok)
	}
	if body := t7ReadStoredBody(t, st, id); body != "old" {
		t.Fatalf("old body after 503 = %q, want old", body)
	}

	origin2 := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		resp := t7NotModifiedResponse()
		resp.Header = t7NotModifiedHeader("max-age=120")
		return resp, nil
	}}
	resp2, err := eng.RoundTrip(t7Request(t, http.MethodGet, "/assets/a.css"), origin2)
	if err != nil {
		t.Fatalf("second roundtrip: %v", err)
	}
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("second status = %d, want 200", resp2.StatusCode)
	}
	if body := t7ReadBody(t, resp2); body != "old" {
		t.Fatalf("second body = %q, want old", body)
	}
	if origin2.calls != 1 {
		t.Fatalf("second origin calls = %d, want 1", origin2.calls)
	}
	if got := origin2.requests[0].Header.Get("If-None-Match"); got != `"abc"` {
		t.Fatalf("second revalidation If-None-Match = %q", got)
	}
	entry, ok := st.entry(id)
	if !ok || entry.Generation != oldPub.Generation+1 {
		t.Fatalf("entry after 304 refresh = %+v ok=%v, want generation %d", entry, ok, oldPub.Generation+1)
	}
	meta, err := st.readMetadata(id)
	if err != nil {
		t.Fatalf("read refreshed metadata: %v", err)
	}
	if meta.Generation != oldPub.Generation+1 || meta.BodyLength != int64(len("old")) {
		t.Fatalf("refreshed metadata = %+v", meta)
	}
	if !meta.Freshness.FreshUntil.After(engineNow) {
		t.Fatalf("refreshed FreshUntil = %s, want after %s", meta.Freshness.FreshUntil, engineNow)
	}
	if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("old body after 304 refresh must be cleaned: %v", err)
	}

	origin3 := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		t.Fatal("refreshed object must HIT without origin")
		return nil, nil
	}}
	resp3, err := eng.RoundTrip(t7Request(t, http.MethodGet, "/assets/a.css"), origin3)
	if err != nil {
		t.Fatalf("third roundtrip: %v", err)
	}
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("third status = %d", resp3.StatusCode)
	}
	if got := resp3.Header.Get("X-Cloudflared-Cache"); got != "HIT" {
		t.Fatalf("third status header = %q, want HIT", got)
	}
	if body := t7ReadBody(t, resp3); body != "old" {
		t.Fatalf("third body = %q, want old", body)
	}
	if origin3.calls != 0 {
		t.Fatalf("third origin calls = %d, want 0", origin3.calls)
	}
}

func TestT7RevalidateOriginDeadlineExceededKeepsOldObject(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	baseReq := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, baseReq)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	req := t7Request(t, http.MethodGet, "/assets/a.css").WithContext(ctx)
	origin := &t7Origin{respond: func(_ int, r *http.Request) (*http.Response, error) {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		return nil, context.DeadlineExceeded
	}}
	resp, err := eng.RoundTrip(req, origin)
	if !errors.Is(err, context.DeadlineExceeded) || resp != nil {
		t.Fatalf("resp=%v err=%v, want DeadlineExceeded", resp, err)
	}
	if origin.calls != 1 {
		t.Fatalf("origin calls = %d, want 1", origin.calls)
	}
	if entry, ok := st.entry(id); !ok || entry.Generation != oldPub.Generation {
		t.Fatalf("old entry changed after timeout: %+v ok=%v", entry, ok)
	}
	if _, err := os.Stat(oldPub.MetadataPath); err != nil {
		t.Fatalf("old metadata must remain: %v", err)
	}
	if _, err := os.Stat(oldPub.BodyPath); err != nil {
		t.Fatalf("old body must remain: %v", err)
	}
	if body := t7ReadStoredBody(t, st, id); body != "old" {
		t.Fatalf("old body after timeout = %q, want old", body)
	}
}

func TestT7Revalidate304VaryChangeRetiresAndFallsBack(t *testing.T) {
	for _, tc := range []struct {
		name string
		vary string
	}{
		{name: "accept-language", vary: "Accept-Language"},
		{name: "star", vary: "*"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engineNow := t4cNow.Add(time.Hour)
			eng, st, _ := t7EngineStore(t, engineNow)
			req := t7Request(t, http.MethodGet, "/assets/a.css")
			id := t7Identity(t, eng, req)
			oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)

			origin := &t7Origin{respond: func(call int, r *http.Request) (*http.Response, error) {
				if call == 1 {
					if got := r.Header.Get("If-None-Match"); got != `"abc"` {
						t.Fatalf("conditional If-None-Match = %q", got)
					}
					h := t7NotModifiedHeader("max-age=60")
					h.Set("Vary", tc.vary)
					resp := t7NotModifiedResponse()
					resp.Header = h
					return resp, nil
				}
				if r.Method != http.MethodGet || r.URL.Path != "/assets/a.css" || r.Host != "example.com" {
					t.Fatalf("fallback request mutated: method=%s path=%s host=%s", r.Method, r.URL.Path, r.Host)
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
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}
			if body := t7ReadBody(t, resp); body != "fresh" {
				t.Fatalf("body = %q, want fresh", body)
			}
			if origin.calls != 2 {
				t.Fatalf("origin calls = %d, want 2 (one conditional, one fallback)", origin.calls)
			}
			entry, ok := st.entry(id)
			if !ok || entry.Generation <= oldPub.Generation {
				t.Fatalf("entry after Vary fallback = %+v ok=%v, old generation=%d", entry, ok, oldPub.Generation)
			}
			if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
				t.Fatalf("old body must be retired: %v", err)
			}
			if body := t7ReadStoredBody(t, st, id); body != "fresh" {
				t.Fatalf("stored body after fallback = %q, want fresh", body)
			}

			origin2 := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
				t.Fatal("fallback object must HIT without origin")
				return nil, nil
			}}
			resp2, err := eng.RoundTrip(t7Request(t, http.MethodGet, "/assets/a.css"), origin2)
			if err != nil {
				t.Fatalf("second roundtrip: %v", err)
			}
			if resp2.StatusCode != http.StatusOK {
				t.Fatalf("second status = %d", resp2.StatusCode)
			}
			if got := resp2.Header.Get("X-Cloudflared-Cache"); got != "HIT" {
				t.Fatalf("second status header = %q, want HIT", got)
			}
			if body := t7ReadBody(t, resp2); body != "fresh" {
				t.Fatalf("second body = %q, want fresh", body)
			}
			if origin2.calls != 0 {
				t.Fatalf("second origin calls = %d, want 0", origin2.calls)
			}
		})
	}
}

func TestT7Revalidate200And203NonAEVaryRetiresOld(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNonAuthoritativeInfo} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			engineNow := t4cNow.Add(time.Hour)
			eng, st, _ := t7EngineStore(t, engineNow)
			req := t7Request(t, http.MethodGet, "/assets/a.css")
			id := t7Identity(t, eng, req)
			oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)

			origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
				h := t7CacheableHeader()
				h.Set("Vary", "Accept-Language")
				return t7Response(status, h, "new"), nil
			}}
			resp, err := eng.RoundTrip(req, origin)
			if err != nil {
				t.Fatalf("roundtrip: %v", err)
			}
			if resp.StatusCode != status {
				t.Fatalf("status = %d, want %d", resp.StatusCode, status)
			}
			if body := t7ReadBody(t, resp); body != "new" {
				t.Fatalf("body = %q, want new", body)
			}
			if origin.calls != 1 {
				t.Fatalf("origin calls = %d, want 1", origin.calls)
			}
			if _, ok := st.entry(id); ok {
				t.Fatal("non-AE Vary response must retire old object")
			}
			if st.objectCount() != 0 {
				t.Fatalf("objectCount = %d, want 0 (no unacceptable object published)", st.objectCount())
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
				t.Fatalf("second body = %q, want recovered", body)
			}
			if origin2.calls != 1 {
				t.Fatalf("second origin calls = %d, want 1 (must not reuse retired object)", origin2.calls)
			}
		})
	}
}
