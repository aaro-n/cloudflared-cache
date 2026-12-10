package cache

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

type fakeOrigin struct {
	calls int
	last  *http.Request
}

func (f *fakeOrigin) RoundTrip(r *http.Request) (*http.Response, error) {
	f.calls++
	f.last = r
	return &http.Response{
		StatusCode: 200,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("ok")),
	}, nil
}

func TestEngineDisabledPassthrough(t *testing.T) {
	eng, err := New(DefaultConfig(), zerolog.Nop())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if eng.Enabled() {
		t.Fatal("engine must be disabled by default")
	}
	req, err := http.NewRequest(http.MethodGet, "https://example.com/assets/a.css?x=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "example.com"
	bm := req.Method

	origin := &fakeOrigin{}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	defer resp.Body.Close()

	if origin.calls != 1 {
		t.Fatalf("origin calls=%d want 1", origin.calls)
	}
	if origin.last != req {
		t.Fatal("disabled engine must pass the same request pointer")
	}
	if req.Method != bm || req.Host != "example.com" || req.URL.RawQuery != "x=1" {
		t.Fatal("disabled engine must not mutate the request")
	}
}

func TestEngineEnabledPassthroughSkeleton(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	ttl := time.Minute
	cfg.Rules = []Rule{{
		Name:         "r",
		Hosts:        []string{"*"},
		PathPrefixes: []string{"/assets/"},
		Methods:      []string{"GET", "HEAD"},
		Enabled:      true,
		TTL:          &ttl,
	}}
	eng, err := New(cfg, zerolog.Nop())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if !eng.Enabled() {
		t.Fatal("engine should be enabled")
	}
	req, err := http.NewRequest(http.MethodGet, "https://example.com/assets/a.css", nil)
	if err != nil {
		t.Fatal(err)
	}
	origin := &fakeOrigin{}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	defer resp.Body.Close()
	if origin.calls != 1 {
		t.Fatalf("origin calls=%d want 1 (T1 skeleton)", origin.calls)
	}
}

func TestNewInvalidConfig(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true // no rules -> invalid
	if _, err := New(cfg, zerolog.Nop()); err == nil {
		t.Fatal("expected validation error")
	}
}

// TestEngineDisabledEmitsNoLog locks in LIFE-001: a disabled engine must be a
// pure passthrough with no decision logging (and thus no hashing) per request.
func TestEngineDisabledEmitsNoLog(t *testing.T) {
	var buf bytes.Buffer
	log := zerolog.New(&buf).Level(zerolog.DebugLevel)
	eng, err := New(DefaultConfig(), log)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	req, err := http.NewRequest(http.MethodGet, "https://example.com/assets/a.css?x=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "example.com"
	origin := &fakeOrigin{}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	defer resp.Body.Close()
	if origin.calls != 1 || origin.last != req {
		t.Fatal("disabled engine must be a strict passthrough")
	}
	if buf.Len() != 0 {
		t.Fatalf("disabled engine must not log decisions, got: %s", buf.String())
	}
}

// TestEngineLogFixedFields enforces the OBS-003 fixed log field list for the
// skeleton's decision log: no extra fields such as method.
func TestEngineLogFixedFields(t *testing.T) {
	var buf bytes.Buffer
	log := zerolog.New(&buf).Level(zerolog.DebugLevel)
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Rules = []Rule{{
		Name:         "r",
		Hosts:        []string{"*"},
		PathPrefixes: []string{"/"},
		Methods:      []string{"GET"},
		Enabled:      true,
	}}
	eng, err := New(cfg, log)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	req, err := http.NewRequest(http.MethodGet, "https://example.com/a", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "example.com"
	origin := &fakeOrigin{}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	resp.Body.Close()

	// level/message/component come from zerolog and the logger-wide
	// component tag set in New(); the OBS-003 fixed list governs decision
	// fields only.
	allowed := map[string]bool{
		"level": true, "event": true, "result": true, "reason": true,
		"host": true, "cache_key_hash": true, "message": true,
		"component": true,
	}
	for _, line := range bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatalf("log line is not JSON: %s", line)
		}
		for k := range rec {
			if !allowed[k] {
				t.Fatalf("log field %q is not in the OBS-003 fixed list: %s", k, line)
			}
		}
	}
}

func TestEngineEnabledEligibleStillPassthrough(t *testing.T) {
	var buf bytes.Buffer
	log := zerolog.New(&buf).Level(zerolog.DebugLevel)
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Rules = []Rule{{
		Name: "assets", Hosts: []string{"example.com"}, PathPrefixes: []string{"/assets/"},
		Methods: []string{"GET", "HEAD"}, Enabled: true,
	}}
	eng, err := New(cfg, log)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	req, err := http.NewRequest(http.MethodGet, "https://example.com/assets/a.css?x=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", "gzip")
	origin := &fakeOrigin{}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	resp.Body.Close()
	if origin.calls != 1 {
		t.Fatalf("origin calls=%d want 1", origin.calls)
	}

	rec := lastLogRecord(t, &buf)
	if rec["result"] != "bypass" || rec["reason"] != string(reasonNotImplemented) {
		t.Fatalf("unexpected decision log: %v", rec)
	}
	if _, ok := rec["cache_key_hash"]; !ok {
		t.Fatalf("eligible decision log must include cache_key_hash: %v", rec)
	}
	for _, leak := range []string{"assets/a.css", "x=1"} {
		if strings.Contains(buf.String(), leak) {
			t.Fatalf("log leaked %q: %s", leak, buf.String())
		}
	}
}

func TestEngineEnabledAdmissionBypassLogsReason(t *testing.T) {
	var buf bytes.Buffer
	log := zerolog.New(&buf).Level(zerolog.DebugLevel)
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Rules = []Rule{{
		Name: "all", Hosts: []string{"*"}, PathPrefixes: []string{"/"}, Enabled: true,
	}}
	eng, err := New(cfg, log)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	req, err := http.NewRequest(http.MethodGet, "https://example.com/a", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("Authorization", "Bearer secret")
	origin := &fakeOrigin{}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	resp.Body.Close()

	rec := lastLogRecord(t, &buf)
	if rec["reason"] != string(reasonAuthorization) {
		t.Fatalf("reason=%v want %s", rec["reason"], reasonAuthorization)
	}
	if strings.Contains(buf.String(), "secret") {
		t.Fatalf("log leaked authorization value: %s", buf.String())
	}
}

func lastLogRecord(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	lines := bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n"))
	if len(lines) == 0 || len(lines[0]) == 0 {
		t.Fatalf("no log records: %s", buf.String())
	}
	var rec map[string]any
	if err := json.Unmarshal(lines[len(lines)-1], &rec); err != nil {
		t.Fatalf("log line is not JSON: %s", lines[len(lines)-1])
	}
	return rec
}

func TestEngineLogsHashNotPath(t *testing.T) {
	var buf bytes.Buffer
	log := zerolog.New(&buf).Level(zerolog.DebugLevel)
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Rules = []Rule{{
		Name:         "r",
		Hosts:        []string{"*"},
		PathPrefixes: []string{"/"},
		Methods:      []string{"GET"},
		Enabled:      true,
	}}
	eng, err := New(cfg, log)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	req, err := http.NewRequest(http.MethodGet, "https://example.com/fileserver/secret-account/private.pdf?token=abc", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "example.com"
	origin := &fakeOrigin{}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	resp.Body.Close()

	out := buf.String()
	for _, leak := range []string{"secret-account", "private.pdf", "token=abc"} {
		if strings.Contains(out, leak) {
			t.Fatalf("log leaked %q: %s", leak, out)
		}
	}
	if !strings.Contains(out, "cache_key_hash") {
		t.Fatalf("log missing cache_key_hash: %s", out)
	}
}
