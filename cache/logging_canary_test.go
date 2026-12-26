package cache

// CFG-010 security acceptance (docs/review/log-sites-config-design.md §8):
// the same canary secret is injected into every sensitive position — request
// Authorization/Cookie/Referer headers, query token, response Set-Cookie,
// response body and origin error text — and every logging output channel
// (inherited, stdout, stderr, file×json, file×text) is scanned at DEBUG level.
// Redaction happens before output by construction: events are built from
// static fields, and DEBUG shares the emit path with INFO, so no level can
// bypass the policy.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

const canarySecret = "SECRET_CANARY_12345"

// canaryPlainRequest carries the secret only in the query and headers that
// are never logged; it stays cacheable.
func canaryPlainRequest(path string) *http.Request {
	req := t6Req(http.MethodGet, path+"?token="+canarySecret, "gzip")
	req.Header.Set("Referer", "https://example.com/ref?sid="+canarySecret)
	return req
}

// canaryAuthedRequest adds credentials so the strict admission policy routes
// it to BYPASS.
func canaryAuthedRequest(path string) *http.Request {
	req := canaryPlainRequest(path)
	req.Header.Set("Authorization", "Bearer "+canarySecret)
	req.Header.Set("Cookie", "sid="+canarySecret)
	return req
}

func canaryOrigin() *t6Origin {
	return &t6Origin{build: func() *http.Response {
		return t5Response("canary-body-"+canarySecret, func(r *http.Response) {
			r.Header.Set("Set-Cookie", "sid="+canarySecret)
			r.Header.Set("Cache-Control", "public, max-age=60")
			r.Header.Set("Date", time.Now().UTC().Format(http.TimeFormat))
		})
	}}
}

type canaryErrorOrigin struct{}

func (canaryErrorOrigin) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("origin transport failed: " + canarySecret)
}

// runCanaryTraffic drives MISS, HIT, BYPASS and an origin error through the
// engine, then closes it so the close summary is emitted too.
func runCanaryTraffic(t *testing.T, eng *Engine) {
	t.Helper()
	if err := eng.Open(context.Background()); err != nil {
		t.Fatalf("open: %v", err)
	}
	origin := canaryOrigin()
	for i := 0; i < 2; i++ { // MISS then HIT
		resp, err := eng.RoundTrip(canaryPlainRequest("/d55/app.css"), origin)
		if err != nil {
			t.Fatalf("roundtrip: %v", err)
		}
		if err := resp.Body.Close(); err != nil {
			t.Fatal(err)
		}
	}
	resp, err := eng.RoundTrip(canaryAuthedRequest("/d55/app.css"), origin)
	if err != nil {
		t.Fatalf("bypass roundtrip: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.RoundTrip(canaryPlainRequest("/d55/missing.css"), canaryErrorOrigin{}); err == nil {
		t.Fatal("origin error must surface to the caller")
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
}

func assertNoCanary(t *testing.T, label, output string) {
	t.Helper()
	if strings.Contains(output, canarySecret) {
		t.Fatalf("canary secret leaked in %s output", label)
	}
}

func canaryFileConfig(t *testing.T, format LoggingFormat) Config {
	t.Helper()
	cfg := d55EnabledConfig(t.TempDir())
	cfg.Logging = LoggingConfig{
		Level:  LogLevelDebug,
		Output: LogOutputFile,
		File:   filepath.Join(t.TempDir(), "cache.log"),
		Format: format,
	}
	return cfg
}

func TestLoggingCanaryInheritedOutput(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	var buf bytes.Buffer
	eng, err := New(d55EnabledConfig(t.TempDir()), zerolog.New(&buf).Level(zerolog.DebugLevel))
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	runCanaryTraffic(t, eng)
	if !strings.Contains(buf.String(), "cache_request") {
		t.Fatalf("traffic must produce decision events at debug: %s", buf.String())
	}
	assertNoCanary(t, "inherited", buf.String())
}

func TestLoggingCanaryFileJSON(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	cfg := canaryFileConfig(t, LogFormatJSON)
	var injected bytes.Buffer
	eng, err := New(cfg, zerolog.New(&injected).Level(zerolog.DebugLevel))
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	runCanaryTraffic(t, eng)
	data, err := os.ReadFile(cfg.Logging.File)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if !strings.Contains(string(data), "cache_request") {
		t.Fatalf("file log must carry decision events: %s", data)
	}
	assertNoCanary(t, "file-json", string(data))
	assertNoCanary(t, "file-json-injected", injected.String())
}

func TestLoggingCanaryFileText(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	cfg := canaryFileConfig(t, LogFormatText)
	eng, err := New(cfg, zerolog.New(&bytes.Buffer{}).Level(zerolog.DebugLevel))
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	runCanaryTraffic(t, eng)
	data, err := os.ReadFile(cfg.Logging.File)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	// Positive assertion: the security test must fail on an empty log, not
	// pass vacuously when no event was written to the channel.
	if !strings.Contains(string(data), "cache_request") {
		t.Fatalf("text log must carry decision events (test must not pass on an empty log): %s", data)
	}
	assertNoCanary(t, "file-text", string(data))
}

// captureFd replaces one process standard stream with a pipe so the stdout and
// stderr logging channels can be scanned. The engine must be created inside fn
// because resolveEngineLogger binds the stream at construction time.
func captureFd(t *testing.T, target **os.File, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := *target
	*target = w
	done := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()
	func() {
		defer func() {
			*target = old
			_ = w.Close()
		}()
		fn()
	}()
	return <-done
}

func TestLoggingCanaryStdout(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	cfg := d55EnabledConfig(t.TempDir())
	cfg.Logging = LoggingConfig{Level: LogLevelDebug, Output: LogOutputStdout}
	out := captureFd(t, &os.Stdout, func() {
		eng, err := New(cfg, zerolog.New(&bytes.Buffer{}).Level(zerolog.DebugLevel))
		if err != nil {
			t.Fatalf("new: %v", err)
		}
		runCanaryTraffic(t, eng)
	})
	if !strings.Contains(out, "cache_request") {
		t.Fatalf("stdout channel must carry decision events: %s", out)
	}
	assertNoCanary(t, "stdout", out)
}

func TestLoggingCanaryStderr(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	cfg := d55EnabledConfig(t.TempDir())
	cfg.Logging = LoggingConfig{Level: LogLevelDebug, Output: LogOutputStderr}
	out := captureFd(t, &os.Stderr, func() {
		eng, err := New(cfg, zerolog.New(&bytes.Buffer{}).Level(zerolog.DebugLevel))
		if err != nil {
			t.Fatalf("new: %v", err)
		}
		runCanaryTraffic(t, eng)
	})
	if !strings.Contains(out, "cache_request") {
		t.Fatalf("stderr channel must carry decision events: %s", out)
	}
	assertNoCanary(t, "stderr", out)
}
