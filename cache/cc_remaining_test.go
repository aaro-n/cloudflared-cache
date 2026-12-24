package cache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// --- CC-11: non-Linux platform disables cache at the unified entry ---
func TestCC11PlatformGate(t *testing.T) {
	cases := []struct {
		goos     string
		disabled bool
	}{
		{"linux", false},
		{"windows", true},
		{"darwin", true},
	}
	for _, tc := range cases {
		t.Run(tc.goos, func(t *testing.T) {
			var buf bytes.Buffer
			log := zerolog.New(&buf)
			res, disabled := setupPlatformGate(tc.goos, log, "env")
			if disabled != tc.disabled {
				t.Fatalf("disabled=%v want %v", disabled, tc.disabled)
			}
			if !tc.disabled {
				if res.Disabled != "" || res.Engine != nil {
					t.Fatalf("linux gate must not disable: %+v", res)
				}
				return
			}
			if res.Disabled != DisabledConfigUnsupported || res.Engine != nil || !res.Requested {
				t.Fatalf("platform disable result = %+v", res)
			}
			out := buf.String()
			if !strings.Contains(out, `"reason":"config_unsupported"`) ||
				!strings.Contains(out, `"feature":"platform_unsupported"`) {
				t.Fatalf("missing platform unsupported warn: %s", out)
			}
			if strings.Contains(out, "windows") || strings.Contains(out, "darwin") {
				t.Fatalf("platform warn must not include local values: %s", out)
			}
		})
	}
}

func TestCC11PlatformGateAfterConfigValidation(t *testing.T) {
	newEnv := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	var buf bytes.Buffer
	res := setupWithPlatform("darwin", context.Background(), zerolog.New(&buf), newEnv(map[string]string{
		"TUNNEL_CACHE_ENABLED": "not-a-bool",
	}), SetupSources{})
	if res.Disabled != DisabledConfigInvalid || res.Engine != nil {
		t.Fatalf("invalid config on non-Linux must report config_invalid: %+v", res)
	}
	if strings.Contains(buf.String(), "platform_unsupported") {
		t.Fatalf("invalid config was masked by platform gate: %s", buf.String())
	}

	buf.Reset()
	res = setupWithPlatform("darwin", context.Background(), zerolog.New(&buf), newEnv(map[string]string{
		"TUNNEL_CACHE_ENABLED":       "true",
		"TUNNEL_CACHE_PATH_PREFIXES": "/assets/",
	}), SetupSources{})
	if res.Disabled != DisabledConfigUnsupported || res.Engine != nil || !res.Requested {
		t.Fatalf("valid config on non-Linux must be platform-disabled: %+v", res)
	}
	if !strings.Contains(buf.String(), `"feature":"platform_unsupported"`) {
		t.Fatalf("missing platform_unsupported warning: %s", buf.String())
	}
}

// --- CC-12/CC-15: config and rules file symlink/FIFO handling ---
func TestCC12ConfigAndRulesFileBoundaries(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("O_NOFOLLOW/O_NONBLOCK boundary is Linux-specific")
	}
	dir := t.TempDir()
	validYAML := filepath.Join(dir, "valid.yml")
	if err := os.WriteFile(validYAML, []byte("cache:\n  enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkYAML := filepath.Join(dir, "link.yml")
	if err := os.Symlink(validYAML, linkYAML); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := LoadStandaloneFile(linkYAML); err == nil {
		t.Fatal("symlinked standalone config must be rejected")
	} else if !strings.Contains(err.Error(), "not a regular file") || strings.Contains(err.Error(), dir) {
		t.Fatalf("symlink YAML error = %q", err.Error())
	}

	validRules := filepath.Join(dir, "valid.json")
	if err := os.WriteFile(validRules, []byte(`[{"name":"r","path_prefix":"/r/"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	linkRules := filepath.Join(dir, "link.json")
	if err := os.Symlink(validRules, linkRules); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, _, err := ParseRulesFile(linkRules); err == nil {
		t.Fatal("symlinked rules file must be rejected")
	} else if !strings.HasPrefix(err.Error(), "CFG-007: read rules file: ") || strings.Contains(err.Error(), dir) {
		t.Fatalf("symlink rules error = %q", err.Error())
	}

	fifo := filepath.Join(dir, "rules.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	if _, _, err := ParseRulesFile(fifo); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("FIFO rules file error = %v", err)
	}

	// Admin token_file validation must reject a FIFO/symlink without blocking.
	cfg := DefaultConfig()
	cfg.Admin.Enabled = true
	cfg.Admin.TokenFile = fifo
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "must be a regular file") {
		t.Fatalf("FIFO admin token_file error = %v", err)
	}
	linkToken := filepath.Join(dir, "token-link")
	if err := os.Symlink(validRules, linkToken); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	cfg.Admin.TokenFile = linkToken
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "must be a regular file") {
		t.Fatalf("symlink admin token_file error = %v", err)
	}
}

func TestCC12StoreOpenRejectsSymlinkAndFIFO(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("O_NOFOLLOW/O_NONBLOCK boundary is Linux-specific")
	}
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(1)
	published := t4dCommit(t, st, id, "hello")
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(published.BodyPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, published.BodyPath); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, _, err := st.openObjectEntry(context.Background(), id); err == nil {
		t.Fatal("symlinked body must not be opened as a cached object")
	}
	f8RequireNoReadRefs(t, st, id)
	if data, err := os.ReadFile(target); err != nil || string(data) != "hello" {
		t.Fatalf("symlink target changed: %q err=%v", data, err)
	}

	// Startup recovery must remove the symlink (not follow it) and keep the
	// target intact.
	restarted := t6NewStore(t, layout)
	if restarted.objectCount() != 0 {
		t.Fatalf("symlinked object survived recovery: %d", restarted.objectCount())
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("symlink target was removed: %v", err)
	}

	// A FIFO in place of a body must fail open immediately and be rejected.
	layout2 := newObjectLayout(t.TempDir())
	st2 := t4dRecovered(t, layout2)
	id2 := t4cIdentityN(2)
	pub2 := t4dCommit(t, st2, id2, "hello")
	if err := os.Remove(pub2.BodyPath); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(pub2.BodyPath, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	if _, _, err := st2.openObjectEntry(context.Background(), id2); err == nil {
		t.Fatal("FIFO body must be rejected without blocking")
	}
	f8RequireNoReadRefs(t, st2, id2)
}

type unknownDirEntry struct{ os.DirEntry }

func (unknownDirEntry) Type() os.FileMode { return 0 }
func (unknownDirEntry) IsDir() bool       { return false }

func TestCC12RecoveryHandlesDTUnknown(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4dRecovered(t, layout)
	id := t4cIdentityN(3)
	t4dCommit(t, st, id, "hello")

	fs := newStoreFS()
	fs.readDir = func(path string) ([]os.DirEntry, error) {
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		for i := range entries {
			entries[i] = unknownDirEntry{entries[i]}
		}
		return entries, nil
	}
	index, report, err := recoverStore(context.Background(), fs, layout)
	if err != nil {
		t.Fatalf("recover with DT_UNKNOWN entries: %v", err)
	}
	if report.Registered != 1 || index.len() != 1 {
		t.Fatalf("registered=%d index=%d, want 1", report.Registered, index.len())
	}
}

// --- CC-16: probe cleanup is bounded when remove keeps failing ---
func TestCC16ProbeCleanupBounded(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	if err := os.MkdirAll(layout.tmpDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	fs := newStoreFS()
	origCreate := fs.createTemp
	origRemove := fs.remove
	creates := 0
	failRemove := true
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		creates++
		return origCreate(dir, pattern)
	}
	fs.remove = func(path string) error {
		if failRemove && strings.Contains(path, "probe-") {
			return errors.New("injected remove failure")
		}
		return origRemove(path)
	}
	st := newStoreWithLimits(layout, fs, func() time.Time { return t4cNow }, storeLimits{})
	for i := 0; i < 3; i++ {
		if st.probeWritable() {
			t.Fatalf("probe %d succeeded while remove failed", i)
		}
	}
	entries, err := os.ReadDir(layout.tmpDir())
	if err != nil {
		t.Fatal(err)
	}
	if creates != 1 || len(entries) != 1 {
		t.Fatalf("creates=%d tmp entries=%d, want 1/1 (bounded cleanup)", creates, len(entries))
	}
	failRemove = false
	if !st.probeWritable() {
		t.Fatal("probe did not recover after remove succeeded")
	}
	if creates != 2 {
		t.Fatalf("creates=%d, want 2 after recovery", creates)
	}
	entries, err = os.ReadDir(layout.tmpDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("tmp entries after recovery = %d, want 0", len(entries))
	}
}

// --- CC-17: sampler write failure log must not leak local paths ---
func TestCC17SampleWriteFailureLogOmitsPath(t *testing.T) {
	out := filepath.Join(t.TempDir(), "secret-local-dir", "sample.json")
	var buf bytes.Buffer
	s := newSampler(sampleModeE003, out, time.Minute, zerolog.New(&buf))
	s.tick(time.Now())
	logged := buf.String()
	if !strings.Contains(logged, "snapshot write failed") {
		t.Fatalf("missing static failure log: %s", logged)
	}
	if strings.Contains(logged, out) || strings.Contains(logged, "secret-local-dir") {
		t.Fatalf("sampler log leaked local path: %s", logged)
	}
}

// --- CC-25: Engine + Store end-to-end bypass / no-store / fileserver ---
func cc25Engine(t *testing.T) (*Engine, *store) {
	t.Helper()
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	return eng, st
}

func TestCC25BypassRequestsDoNotWriteOrReadStore(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*http.Request)
	}{
		{"authorization", func(r *http.Request) { r.Header.Set("Authorization", "Bearer secret") }},
		{"cookie", func(r *http.Request) { r.Header.Set("Cookie", "sid=secret") }},
		{"signature", func(r *http.Request) { r.Header.Set("Signature", "sig") }},
		{"request_no_store", func(r *http.Request) { r.Header.Set("Cache-Control", "no-store") }},
		{"range", func(r *http.Request) { r.Header.Set("Range", "bytes=0-1") }},
		{"upgrade", func(r *http.Request) { r.Header.Set("Upgrade", "websocket") }},
		{"request_body", func(r *http.Request) {
			r.Body = io.NopCloser(strings.NewReader("abc"))
			r.ContentLength = 3
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng, st := cc25Engine(t)
			origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
			_, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
			if body != "hello" || origin.count() != 1 || st.objectCount() != 1 {
				t.Fatalf("seed: body=%q origin=%d objects=%d", body, origin.count(), st.objectCount())
			}
			req := t6Req(http.MethodGet, "/assets/app.css", "gzip")
			tc.mutate(req)
			resp, body := t6RoundTrip(t, eng, req, origin)
			if resp.StatusCode != http.StatusOK || body != "hello" {
				t.Fatalf("bypass response = %d %q", resp.StatusCode, body)
			}
			if got := resp.Header.Get("X-Cloudflared-Cache"); got != "BYPASS" {
				t.Fatalf("status header = %q, want BYPASS", got)
			}
			if origin.count() != 2 || st.objectCount() != 1 {
				t.Fatalf("bypass touched store: origin=%d objects=%d", origin.count(), st.objectCount())
			}
			_, _ = t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
			if origin.count() != 2 {
				t.Fatalf("seeded object no longer served from HIT: origin=%d", origin.count())
			}
		})
	}

	t.Run("unsafe_percent_backslash", func(t *testing.T) {
		eng, st := cc25Engine(t)
		origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
		for i := 0; i < 2; i++ {
			req := t6Req(http.MethodGet, "/assets/app.css", "gzip")
			req.URL.Path = "/assets/\\secret.css"
			req.URL.RawPath = "/assets/%5csecret.css"
			resp, _ := t6RoundTrip(t, eng, req, origin)
			if got := resp.Header.Get("X-Cloudflared-Cache"); got != "BYPASS" {
				t.Fatalf("request %d status header = %q, want BYPASS", i, got)
			}
		}
		if origin.count() != 2 || st.objectCount() != 0 {
			t.Fatalf("unsafe path reached store: origin=%d objects=%d", origin.count(), st.objectCount())
		}
	})

	t.Run("fileserver_unmatched_zero_rw", func(t *testing.T) {
		eng, st := cc25Engine(t)
		origin := &t6Origin{build: func() *http.Response { return t5Response("file", nil) }}
		for i := 0; i < 2; i++ {
			req := t6Req(http.MethodGet, "/fileserver/secret/private.pdf", "gzip")
			resp, _ := t6RoundTrip(t, eng, req, origin)
			if got := resp.Header.Get("X-Cloudflared-Cache"); got != "BYPASS" {
				t.Fatalf("/fileserver status header = %q, want BYPASS", got)
			}
		}
		if origin.count() != 2 || st.objectCount() != 0 {
			t.Fatalf("/fileserver touched cache: origin=%d objects=%d", origin.count(), st.objectCount())
		}
	})
}

func TestCC25UncacheableResponsesNeverHitDisk(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*http.Response)
	}{
		{"set_cookie", func(r *http.Response) {
			r.Header.Set("Cache-Control", "max-age=60")
			r.Header.Set("Set-Cookie", "sid=secret")
		}},
		{"private", func(r *http.Response) { r.Header.Set("Cache-Control", "private, max-age=60") }},
		{"no_store", func(r *http.Response) { r.Header.Set("Cache-Control", "no-store, max-age=60") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng, st := cc25Engine(t)
			origin := &t6Origin{build: func() *http.Response {
				return t5Response("body", func(r *http.Response) { tc.mutate(r) })
			}}
			for i := 0; i < 2; i++ {
				_, _ = t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
			}
			if origin.count() != 2 || st.objectCount() != 0 {
				t.Fatalf("uncacheable response wrote cache: origin=%d objects=%d", origin.count(), st.objectCount())
			}
		})
	}
}

func TestCC25LogsDoNotLeakSensitiveValues(t *testing.T) {
	eng, _ := cc25Engine(t)
	var buf bytes.Buffer
	eng.log = zerolog.New(&buf).Level(zerolog.DebugLevel).With().Str("component", "cache").Logger()
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	sentinels := []string{
		"Bearer sentinel-auth-value",
		"sid=sentinel-cookie-value",
		"sentinel-signature-value",
		"sentinel-body-value",
		"token=sentinel-query-value",
	}
	requests := []*http.Request{
		func() *http.Request {
			r := t6Req(http.MethodGet, "/assets/app.css", "gzip")
			r.Header.Set("Authorization", sentinels[0])
			return r
		}(),
		func() *http.Request {
			r := t6Req(http.MethodGet, "/assets/app.css", "gzip")
			r.Header.Set("Cookie", sentinels[1])
			return r
		}(),
		func() *http.Request {
			r := t6Req(http.MethodGet, "/assets/app.css", "gzip")
			r.Header.Set("Signature", sentinels[2])
			return r
		}(),
		func() *http.Request {
			r := t6Req(http.MethodGet, "/assets/app.css?token=sentinel-query-value", "gzip")
			r.Body = io.NopCloser(strings.NewReader("sentinel-body-value"))
			r.ContentLength = int64(len("sentinel-body-value"))
			return r
		}(),
	}
	for _, req := range requests {
		_, _ = t6RoundTrip(t, eng, req, origin)
	}
	out := buf.String()
	for _, sentinel := range sentinels {
		if strings.Contains(out, sentinel) {
			t.Fatalf("log leaked sensitive value %q: %s", sentinel, out)
		}
	}
}

func TestCC25FlightFollowerTimeoutBypasses(t *testing.T) {
	eng, _ := cc25Engine(t)
	old := flightWaitTimeout
	flightWaitTimeout = 20 * time.Millisecond
	defer func() { flightWaitTimeout = old }()

	probe := t6Req(http.MethodGet, "/assets/app.css", "gzip")
	decision := eng.evaluateRequest(probe)
	id, ok := eng.lookupIdentity(probe, decision)
	if !ok {
		t.Fatal("expected cacheable identity")
	}
	eng.flight.enter(id)
	defer eng.flight.leaderDone(id)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	start := time.Now()
	resp, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)
	if resp.StatusCode != http.StatusOK || body != "hello" || origin.count() != 1 {
		t.Fatalf("timed-out follower response=%d body=%q origin=%d", resp.StatusCode, body, origin.count())
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("follower timeout took too long: %v", time.Since(start))
	}
}

// --- CC-26: allow_cookie_public JSON/YAML both reject explicitly ---
func TestCC26AllowCookiePublicJSONUnsupported(t *testing.T) {
	res, out := runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES": `[{"name":"r","path_prefix":"/r/","allow_cookie_public":true}]`,
	})
	assertUnsupported(t, res, out, FeatureAllowCookiePublic)

	res, _ = runUnsupportedSetup(t, map[string]string{
		"TUNNEL_CACHE_RULES": `[{"name":"r","path_prefix":"/r/","allow_cookie_public":false}]`,
	})
	assertNotDisabled(t, res)
}

// --- CC-27: ledger claim completion failure releases/isolates the claim ---
func TestCC27LedgerClaimReleaseOnCompletionFailure(t *testing.T) {
	st := t7LedgerStore(t, storeLimits{})
	id := t4cIdentityN(4)
	ledger := t7BeginRetiring(t, st, id, 1, 5, 10)

	st.mu.Lock()
	rec := st.retiredLedger[ledger]
	rec.MetaStateUncertain = true
	claim, err := st.claimLedgerLocked(ledger, claimMetadataRetry)
	if err != nil {
		st.mu.Unlock()
		t.Fatalf("claim metadata retry: %v", err)
	}
	// Force the completion path to fail on generation mismatch.
	st.generations[indexKeyFor(id)] = 2
	if st.completeMetadataRetryClaimLocked(claim) {
		st.mu.Unlock()
		t.Fatal("completion with generation mismatch must fail")
	}
	rec = st.retiredLedger[ledger]
	if rec.ClaimKind != claimNone || rec.ClaimToken != 0 || !rec.MetaStateUncertain ||
		rec.Fault != ledgerFaultGenerationMismatch || st.storeFault != ledgerFaultGenerationMismatch {
		st.mu.Unlock()
		t.Fatalf("faulted claim was not released/isolated: %+v storeFault=%q", *rec, st.storeFault)
	}
	// A retry must not be permanently blocked by an active claim slot.
	rec.Fault = ledgerFaultNone
	rec.MetaStateUncertain = true
	st.refreshStoreFaultLocked()
	if _, err := st.claimLedgerLocked(ledger, claimMetadataRetry); err != nil {
		st.mu.Unlock()
		t.Fatalf("claim slot remained blocked after failed completion: %v", err)
	}
	st.mu.Unlock()
}

// --- CC-28: write error classification coverage ---
func TestCC28ClassifyWriteError(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{nil, "ok"},
		{errCapacityExceeded, "capacity_exceeded"},
		{errFreeSpaceLow, "free_space_low"},
		{errStorageUnavailable, "storage_unavailable"},
		{errStreamClosed, "client_closed"},
		{errStreamTooLarge, "object_too_large"},
		{errStreamLengthMismatch, "length_mismatch"},
		{errStreamTrailer, "trailer_present"},
		{errRefreshBodyMismatch, "refresh_body_mismatch"},
		{errGenerationStale, "generation_stale"},
		{errWriteLeaseReleased, "generation_stale"},
		{errWriteLeaseInvalid, "lease_invalid"},
		{errStoreNotReady, "store_not_ready"},
		{errStoreClosed, "store_not_ready"},
		{context.Canceled, "canceled"},
		{context.DeadlineExceeded, "timeout"},
		{errDiskCheckFailed, "disk_check_failed"},
		{errors.New("unclassified"), "write_failed"},
	}
	for _, tc := range cases {
		_, got := classifyWriteError(tc.err)
		if got != tc.want {
			t.Fatalf("classifyWriteError(%v) reason=%q want %q", tc.err, got, tc.want)
		}
	}
	if runtime.GOOS == "linux" {
		for _, tc := range []struct {
			err  error
			want string
		}{
			{syscall.ENOSPC, "disk_space"},
			{syscall.EDQUOT, "disk_quota"},
		} {
			_, got := classifyWriteError(tc.err)
			if got != tc.want {
				t.Fatalf("classifyWriteError(%v) reason=%q want %q", tc.err, got, tc.want)
			}
		}
	}
}
