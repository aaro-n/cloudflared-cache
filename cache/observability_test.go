package cache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func obsHasLogLine(out string, want ...string) bool {
	for _, line := range strings.Split(out, "\n") {
		ok := true
		for _, w := range want {
			if !strings.Contains(line, w) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func obsRequireLogLine(t *testing.T, out string, want ...string) {
	t.Helper()
	if !obsHasLogLine(out, want...) {
		t.Fatalf("log missing line containing %v: %s", want, out)
	}
}

func TestObsStatusHeaderConfigSourcesAndPriority(t *testing.T) {
	if !DefaultConfig().StatusHeader {
		t.Fatal("status_header must default to true")
	}
	if feature, ok := ExplicitUnsupported(DefaultConfig()); ok {
		t.Fatalf("default status_header must not be unsupported: %s", feature)
	}

	cfg, err := ParseYAMLConfig([]byte("cache:\n  observability:\n    status_header: false\n"))
	if err != nil {
		t.Fatalf("ParseYAMLConfig: %v", err)
	}
	if cfg.StatusHeader {
		t.Fatal("legacy YAML status_header=false was ignored")
	}
	if feature, ok := ExplicitUnsupported(cfg); ok {
		t.Fatalf("explicit status_header=false must not disable cache: %s", feature)
	}

	mainLayer, err := ParseYAMLNodeLayer(mainCacheNode(t, "cache:\n  observability:\n    status_header: false\n"))
	if err != nil {
		t.Fatalf("main layer: %v", err)
	}
	standaloneLayer, err := ParseYAMLLayer([]byte("cache:\n  observability:\n    status_header: true\n"))
	if err != nil {
		t.Fatalf("standalone layer: %v", err)
	}
	envLayer, _, err := FromEnvLayer(envMap(map[string]string{"TUNNEL_CACHE_STATUS_HEADER": "false"}))
	if err != nil {
		t.Fatalf("env layer: %v", err)
	}
	if !envLayer.Observability.StatusHeader.Set || envLayer.Observability.StatusHeader.Value {
		t.Fatalf("env status_header layer = %+v", envLayer.Observability.StatusHeader)
	}

	merged := DefaultConfig()
	if err := applyLayer(&merged, mainLayer); err != nil {
		t.Fatalf("apply main: %v", err)
	}
	if merged.StatusHeader {
		t.Fatal("main status_header=false did not apply")
	}
	if err := applyLayer(&merged, standaloneLayer); err != nil {
		t.Fatalf("apply standalone: %v", err)
	}
	if !merged.StatusHeader {
		t.Fatal("standalone status_header=true must override main")
	}
	if err := applyLayer(&merged, envLayer); err != nil {
		t.Fatalf("apply env: %v", err)
	}
	if merged.StatusHeader {
		t.Fatal("env status_header=false must override standalone")
	}

	_, _, err = FromEnvLayer(envMap(map[string]string{"TUNNEL_CACHE_STATUS_HEADER": "bad"}))
	if err == nil || !strings.HasPrefix(err.Error(), "CFG-005: TUNNEL_CACHE_STATUS_HEADER:") {
		t.Fatalf("invalid env status_header error = %v", err)
	}
	if got := configErrorField(err); got != "status_header" {
		t.Fatalf("configErrorField = %q, want status_header", got)
	}
}

func TestObsStatusHeaderHitMissBypassStripsOriginForged(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)
	origin := &t6Origin{build: func() *http.Response {
		return t5Response("hello", func(r *http.Response) {
			r.Header["x-cloudflared-cache"] = []string{"FORGED"}
		})
	}}

	resp1, body1 := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body1 != "hello" {
		t.Fatalf("miss body = %q", body1)
	}
	if got := resp1.Header.Values("X-Cloudflared-Cache"); len(got) != 1 || got[0] != "MISS" {
		t.Fatalf("MISS header values = %v", got)
	}

	resp2, body2 := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body2 != "hello" {
		t.Fatalf("hit body = %q", body2)
	}
	if got := resp2.Header.Values("X-Cloudflared-Cache"); len(got) != 1 || got[0] != "HIT" {
		t.Fatalf("HIT header values = %v", got)
	}
	if origin.count() != 1 {
		t.Fatalf("origin calls = %d, want 1", origin.count())
	}

	bypassOrigin := &t6Origin{build: func() *http.Response {
		return t5Response("bypass", func(r *http.Response) {
			r.Header.Set("X-Cloudflared-Cache", "HIT")
		})
	}}
	req := t6Req(http.MethodGet, "/assets/app.css", "gzip")
	req.Header.Set("Authorization", "Bearer secret")
	resp3, body3 := t6RoundTrip(t, eng, req, bypassOrigin)
	if body3 != "bypass" {
		t.Fatalf("bypass body = %q", body3)
	}
	if got := resp3.Header.Values("X-Cloudflared-Cache"); len(got) != 1 || got[0] != "BYPASS" {
		t.Fatalf("BYPASS header values = %v", got)
	}
	if bypassOrigin.count() != 1 {
		t.Fatalf("bypass origin calls = %d, want 1", bypassOrigin.count())
	}
}

func TestObsStatusHeaderDisabledStillCachesAndStripsForged(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)
	eng.cfg.StatusHeader = false
	origin := &t6Origin{build: func() *http.Response {
		return t5Response("hello", func(r *http.Response) {
			r.Header.Set("X-Cloudflared-Cache", "FORGED")
		})
	}}

	resp1, _ := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if got := resp1.Header.Values("X-Cloudflared-Cache"); len(got) != 0 {
		t.Fatalf("disabled status header must emit none and strip origin: %v", got)
	}
	resp2, body2 := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body2 != "hello" {
		t.Fatalf("hit body = %q", body2)
	}
	if got := resp2.Header.Values("X-Cloudflared-Cache"); len(got) != 0 {
		t.Fatalf("disabled status header on HIT = %v", got)
	}
	if origin.count() != 1 {
		t.Fatalf("origin calls = %d, want 1 (caching must still work)", origin.count())
	}
}

func TestObsStatusHeaderCacheDisabledIsStrictPassthrough(t *testing.T) {
	eng := newTestEngine(t, DefaultConfig())
	origin := &t6Origin{build: func() *http.Response {
		return t5Response("plain", func(r *http.Response) {
			r.Header.Set("X-Cloudflared-Cache", "ORIGIN")
		})
	}}
	resp, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if body != "plain" {
		t.Fatalf("body = %q", body)
	}
	if got := resp.Header.Values("X-Cloudflared-Cache"); len(got) != 1 || got[0] != "ORIGIN" {
		t.Fatalf("disabled engine must not rewrite headers: %v", got)
	}
}

func TestObsStatusHeaderRevalidate304HitAndLogs(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	var buf bytes.Buffer
	eng.log = zerolog.New(&buf).With().Str("component", "cache").Logger()
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusNotModified,
			Status:     "304 Not Modified",
			Proto:      "HTTP/1.1",
			ProtoMajor: 1,
			ProtoMinor: 1,
			Header:     t7NotModifiedHeader("max-age=60"),
			Body:       http.NoBody,
		}, nil
	}}

	resp, body := t6RoundTrip(t, eng, req, origin)
	if body != "old" {
		t.Fatalf("304 body = %q", body)
	}
	if got := resp.Header.Values("X-Cloudflared-Cache"); len(got) != 1 || got[0] != "HIT" {
		t.Fatalf("304 revalidated header = %v, want HIT", got)
	}
	out := buf.String()
	for _, want := range []string{
		`"event":"cache_revalidate"`, `"result":"304"`, `"reason":"revalidated"`,
		`"event":"cache_write"`, `"result":"committed"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("log missing %s: %s", want, out)
		}
	}
}

func TestObsStatusHeaderRevalidate200Miss(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		h := t7CacheableHeader()
		return t7Response(http.StatusOK, h, "new"), nil
	}}

	resp, body := t6RoundTrip(t, eng, req, origin)
	if body != "new" {
		t.Fatalf("200 body = %q", body)
	}
	if got := resp.Header.Values("X-Cloudflared-Cache"); len(got) != 1 || got[0] != "MISS" {
		t.Fatalf("200 replacement header = %v, want MISS", got)
	}
}

func TestObsLogsNotStoredAndWriteOutcomeWithoutLeaks(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	eng := t5Engine(t, st, DurabilityNone)
	var buf bytes.Buffer
	eng.log = zerolog.New(&buf).With().Str("component", "cache").Logger()
	eng.cfg.RedactHost = true
	origin := &t6Origin{build: func() *http.Response {
		return t5Response("x", func(r *http.Response) {
			r.Header.Set("Cache-Control", "no-store")
		})
	}}
	req := t6Req(http.MethodGet, "/assets/secret-file.css?token=sentinel", "gzip")
	resp, _ := t6RoundTrip(t, eng, req, origin)
	if got := resp.Header.Values("X-Cloudflared-Cache"); len(got) != 1 || got[0] != "MISS" {
		t.Fatalf("origin no-store is still a MISS response: %v", got)
	}
	out := buf.String()
	for _, want := range []string{
		`"event":"cache_response_not_stored"`, `"reason":"no_store"`,
		`"cache_key_hash"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("log missing %s: %s", want, out)
		}
	}
	for _, leak := range []string{"secret-file.css", "token=sentinel", "example.com"} {
		if strings.Contains(out, leak) {
			t.Fatalf("log leaked %q: %s", leak, out)
		}
	}
}

func TestObsStorageStateTransitionsLogStaticReasons(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	free := uint64(10)
	fs.freeBytes = func(string) (uint64, error) { return free, nil }
	st := newStoreWithLimits(layout, fs, func() time.Time { return t4cNow }, storeLimits{MinFreeBytes: 100})
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	eng := t5Engine(t, st, DurabilityNone)
	var buf bytes.Buffer
	eng.log = zerolog.New(&buf).With().Str("component", "cache").Logger()
	st.setStateLog(eng.logStorageState)

	st.recordPublishFailure(syscall.ENOSPC)
	free = 1000
	st.recoverWritable(context.Background())

	out := buf.String()
	for _, want := range []string{
		`"event":"cache_storage_state"`, `"state":"read_only"`, `"reason":"disk_space"`,
		`"state":"writable"`, `"reason":"space_recovered"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("log missing %s: %s", want, out)
		}
	}
	if strings.Contains(out, layout.root) {
		t.Fatalf("storage log leaked cache root: %s", out)
	}
}

func TestObsRevalidate304RefreshWriteFailureLogsCacheWrite(t *testing.T) {
	cases := []struct {
		name       string
		inject     func(t *testing.T, st *store) error
		wantResult string
		wantReason string
	}{
		{
			name: "capacity_rejected",
			inject: func(t *testing.T, st *store) error {
				st.mu.Lock()
				st.limits.MinFreeBytes = 100
				st.mu.Unlock()
				st.fs.freeBytes = func(string) (uint64, error) { return 0, nil }
				return nil
			},
			wantResult: "capacity_rejected",
			wantReason: "free_space_low",
		},
		{
			name: "write_failed",
			inject: func(t *testing.T, st *store) error {
				sentinel := errors.New("obs-sentinel-store-error-/secret/cache/path")
				st.fs.createTemp = func(string, string) (storeFile, error) {
					return nil, sentinel
				}
				return sentinel
			},
			wantResult: "write_failed",
			wantReason: "write_failed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engineNow := t4cNow.Add(time.Hour)
			eng, st, layout := t7EngineStore(t, engineNow)
			var buf bytes.Buffer
			eng.log = zerolog.New(&buf).With().Str("component", "cache").Logger()
			req := t7Request(t, http.MethodGet, "/assets/a.css")
			id := t7Identity(t, eng, req)
			t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
			sentinel := tc.inject(t, st)
			origin := &t7Origin{respond: func(call int, _ *http.Request) (*http.Response, error) {
				if call == 1 {
					return t7NotModifiedResponse(), nil
				}
				return t7Response(http.StatusOK, t7CacheableHeader(), "new"), nil
			}}

			resp, body := t6RoundTrip(t, eng, req, origin)
			if body != "new" {
				t.Fatalf("fallback body = %q, want new", body)
			}
			if got := resp.Header.Values("X-Cloudflared-Cache"); len(got) != 1 || got[0] != "MISS" {
				t.Fatalf("fallback header = %v, want MISS", got)
			}
			out := buf.String()
			obsRequireLogLine(t, out, `"event":"cache_write"`, `"result":"`+tc.wantResult+`"`, `"reason":"`+tc.wantReason+`"`)
			obsRequireLogLine(t, out, `"event":"cache_revalidate"`, `"result":"304"`, `"reason":"refresh_failed"`)
			if sentinel != nil && strings.Contains(out, sentinel.Error()) {
				t.Fatalf("log leaked raw store error: %s", out)
			}
			if strings.Contains(out, layout.root) {
				t.Fatalf("log leaked cache root: %s", out)
			}
		})
	}
}

func TestObsRevalidate203LogsAccurateStatus(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	var buf bytes.Buffer
	eng.log = zerolog.New(&buf).With().Str("component", "cache").Logger()
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		return t7Response(http.StatusNonAuthoritativeInfo, t7CacheableHeader(), "new"), nil
	}}

	resp, body := t6RoundTrip(t, eng, req, origin)
	if resp.StatusCode != http.StatusNonAuthoritativeInfo || body != "new" {
		t.Fatalf("203 revalidate response = %d %q", resp.StatusCode, body)
	}
	out := buf.String()
	obsRequireLogLine(t, out, `"event":"cache_revalidate"`, `"result":"203"`, `"reason":"revalidated"`)
	if obsHasLogLine(out, `"event":"cache_revalidate"`, `"result":"200"`) {
		t.Fatalf("203 revalidation logged as 200: %s", out)
	}
}

type obsErrReadCloser struct{ err error }

func (r *obsErrReadCloser) Read([]byte) (int, error) { return 0, r.err }
func (r *obsErrReadCloser) Close() error             { return nil }

type obsErrReadFile struct {
	storeReadFile
	err error
}

func (f *obsErrReadFile) Read([]byte) (int, error) { return 0, f.err }

func TestObsStreamAbortReasonsDistinguishPaths(t *testing.T) {
	t.Run("client_closed", func(t *testing.T) {
		st, _ := t5NewStore(t, newStoreFS(), t5Limits())
		eng := t5Engine(t, st, DurabilityNone)
		var buf bytes.Buffer
		eng.log = zerolog.New(&buf).With().Str("component", "cache").Logger()
		origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
		resp, err := eng.RoundTrip(t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
		if err != nil {
			t.Fatalf("roundtrip: %v", err)
		}
		if err := resp.Body.Close(); err != nil {
			t.Fatalf("close body: %v", err)
		}
		obsRequireLogLine(t, buf.String(), `"event":"cache_write"`, `"result":"aborted"`, `"reason":"client_closed"`)
	})

	t.Run("origin_read_error", func(t *testing.T) {
		st, _ := t5NewStore(t, newStoreFS(), t5Limits())
		eng := t5Engine(t, st, DurabilityNone)
		var buf bytes.Buffer
		eng.log = zerolog.New(&buf).With().Str("component", "cache").Logger()
		sentinel := errors.New("obs-sentinel-origin-read-/secret/path")
		origin := &t6Origin{build: func() *http.Response {
			return t5Response("hello", func(r *http.Response) {
				r.Body = &obsErrReadCloser{err: sentinel}
			})
		}}
		resp, err := eng.RoundTrip(t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
		if err != nil {
			t.Fatalf("roundtrip: %v", err)
		}
		_, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if !errors.Is(readErr, sentinel) {
			t.Fatalf("client read error = %v, want sentinel preserved", readErr)
		}
		out := buf.String()
		obsRequireLogLine(t, out, `"event":"cache_write"`, `"result":"aborted"`, `"reason":"origin_read_error"`)
		if obsHasLogLine(out, `"event":"cache_write"`, `"reason":"client_closed"`) {
			t.Fatalf("origin read error misclassified as client_closed: %s", out)
		}
		if strings.Contains(out, sentinel.Error()) {
			t.Fatalf("log leaked raw origin read error: %s", out)
		}
	})

	t.Run("refresh_copy_failed", func(t *testing.T) {
		engineNow := t4cNow.Add(time.Hour)
		eng, st, _ := t7EngineStore(t, engineNow)
		var buf bytes.Buffer
		eng.log = zerolog.New(&buf).With().Str("component", "cache").Logger()
		req := t7Request(t, http.MethodGet, "/assets/a.css")
		id := t7Identity(t, eng, req)
		pub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
		sentinel := errors.New("obs-sentinel-copy-read")
		opens := 0
		baseOpen := st.fs.open
		st.fs.open = func(path string) (storeReadFile, error) {
			f, err := baseOpen(path)
			if err != nil {
				return f, err
			}
			if path == pub.BodyPath {
				opens++
				if opens == 2 {
					return &obsErrReadFile{storeReadFile: f, err: sentinel}, nil
				}
			}
			return f, nil
		}
		origin := &t7Origin{respond: func(call int, _ *http.Request) (*http.Response, error) {
			if call == 1 {
				return t7NotModifiedResponse(), nil
			}
			return t7Response(http.StatusOK, t7CacheableHeader(), "new"), nil
		}}
		_, body := t6RoundTrip(t, eng, req, origin)
		if body != "new" {
			t.Fatalf("fallback body = %q, want new", body)
		}
		out := buf.String()
		obsRequireLogLine(t, out, `"event":"cache_write"`, `"result":"aborted"`, `"reason":"refresh_copy_failed"`)
		if strings.Contains(out, sentinel.Error()) {
			t.Fatalf("log leaked raw copy error: %s", out)
		}
	})
}

func TestObsStoreInitFailureLogsSingleDisableWarn(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	notADir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatalf("write sentinel file: %v", err)
	}
	log, buf := setupLogger()
	res := Setup(context.Background(), *log, setupGetenv(map[string]string{
		"TUNNEL_CACHE_RULES":     setupValidRules(),
		"TUNNEL_CACHE_ENABLED":   "true",
		"TUNNEL_CACHE_DISK_PATH": notADir,
	}))
	if res.Disabled != DisabledStoreInitFailed {
		t.Fatalf("reason=%q, want %q", res.Disabled, DisabledStoreInitFailed)
	}
	out := buf.String()
	if n := strings.Count(out, `"reason":"store_init_failed"`); n != 1 {
		t.Fatalf("store_init_failed WARN count = %d, want 1: %s", n, out)
	}
	if strings.Contains(out, "cache_store_failed") {
		t.Fatalf("duplicate cache_store_failed event present: %s", out)
	}
	if strings.Contains(out, notADir) {
		t.Fatalf("store init log leaked cache path %q: %s", notADir, out)
	}
}

func TestObsLifecycleLogsStoreReadyAndCloseSummary(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.DiskPath = dir
	cfg.Rules = []Rule{{
		Name:         "all",
		Hosts:        []string{"*"},
		PathPrefixes: []string{"/assets/"},
		Enabled:      true,
	}}
	var buf bytes.Buffer
	eng, err := New(cfg, zerolog.New(&buf))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := eng.Open(context.Background()); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		`"event":"cache_store_ready"`, `"event":"cache_close"`,
		`"result":"ok"`, `"sampler_state":"not_started"`, `"store_state":"ok"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("log missing %s: %s", want, out)
		}
	}
	if strings.Contains(out, dir) {
		t.Fatalf("lifecycle log leaked cache path: %s", out)
	}
}
