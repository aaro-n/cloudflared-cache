package cache

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestPD06AInvalidationLogIsStructuredAndRedacted(t *testing.T) {
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Enabled = true
	ttl := time.Hour
	cfg.Rules = []Rule{{
		Name:         "pd06a",
		Hosts:        []string{"*"},
		PathPrefixes: []string{"/assets/"},
		Methods:      []string{"GET", "HEAD"},
		Enabled:      true,
		TTL:          &ttl,
	}}
	eng, err := New(cfg, zerolog.New(&buf).Level(zerolog.DebugLevel))
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng.now = func() time.Time { return now }
	eng.attachStore(st)

	origin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "ok", nil), nil
	}}
	path := "/assets/sensitive-path-token?token=secret-query"
	if _, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", path, "gzip"), origin); err != nil {
		t.Fatalf("GET: %v", err)
	}
	if _, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", path, "gzip"), origin); err != nil {
		t.Fatalf("POST: %v", err)
	}

	logs := buf.String()
	if !strings.Contains(logs, `"event":"cache_invalidate"`) {
		t.Fatalf("missing cache_invalidate event in logs: %s", logs)
	}
	if !strings.Contains(logs, `"result":"invalidated"`) {
		t.Fatalf("missing invalidated result in logs: %s", logs)
	}
	if !strings.Contains(logs, `"reason":"unsafe_method"`) {
		t.Fatalf("missing unsafe_method reason in logs: %s", logs)
	}
	for _, forbidden := range []string{"sensitive-path-token", "secret-query", "token="} {
		if strings.Contains(logs, forbidden) {
			t.Fatalf("logs leaked %q: %s", forbidden, logs)
		}
	}
}

func TestPD06AUnsafeMethodWithoutStoreIsPassthrough(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	ttl := time.Hour
	cfg.Rules = []Rule{{
		Name:         "pd06a-nostore",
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
	origin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "ok", nil), nil
	}}
	resp, body, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("POST without store: %v", err)
	}
	if resp.StatusCode != http.StatusOK || body != "ok" {
		t.Fatalf("POST without store status=%d body=%q", resp.StatusCode, body)
	}
	if got := resp.Header.Get("X-Cloudflared-Cache"); got != "BYPASS" {
		t.Fatalf("cache status = %q, want BYPASS", got)
	}
}
