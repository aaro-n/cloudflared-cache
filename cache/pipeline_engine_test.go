package cache

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

var (
	t3dT0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	t3dT1 = t3dT0.Add(2 * time.Second)
	t3dT2 = t3dT1.Add(8 * time.Second)
)

func t3dConfig() Config {
	ttl := time.Minute
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Rules = []Rule{{
		Name:         "all",
		Hosts:        []string{"*"},
		PathPrefixes: []string{"/"},
		Methods:      []string{http.MethodGet, http.MethodHead},
		Enabled:      true,
		TTL:          &ttl,
	}}
	return cfg
}

func t3dRequest(t *testing.T) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "https://example.com/assets/a.css", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "example.com"
	req.Header.Set("Accept-Encoding", "gzip")
	return req
}

type scriptedOrigin struct {
	calls int
	last  *http.Request
	resp  *http.Response
	err   error
}

func (o *scriptedOrigin) RoundTrip(r *http.Request) (*http.Response, error) {
	o.calls++
	o.last = r
	return o.resp, o.err
}

type sequenceClock struct {
	times []time.Time
	calls int
}

func (c *sequenceClock) now() time.Time {
	if len(c.times) == 0 {
		return time.Time{}
	}
	i := c.calls
	c.calls++
	if i >= len(c.times) {
		return c.times[len(c.times)-1]
	}
	return c.times[i]
}

// clockAwareOrigin records how many clock samples had already happened when
// the origin was invoked. It proves RequestTime is taken before the origin.
type clockAwareOrigin struct {
	clock        *sequenceClock
	resp         *http.Response
	err          error
	calls        int
	last         *http.Request
	callsAtEntry int
}

func (o *clockAwareOrigin) RoundTrip(r *http.Request) (*http.Response, error) {
	o.calls++
	o.last = r
	o.callsAtEntry = o.clock.calls
	return o.resp, o.err
}

func t3dResponse(status int, header http.Header, body io.ReadCloser, contentLength int64) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Status:        http.StatusText(status),
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        header,
		Body:          body,
		ContentLength: contentLength,
	}
}

func TestEngineT3dTimeSampling(t *testing.T) {
	eng := newTestEngine(t, t3dConfig())
	clock := &sequenceClock{times: []time.Time{t3dT0, t3dT1, t3dT2}}
	eng.now = clock.now

	var captured freshnessInput
	pipelineCalls := 0
	eng.pipeline = func(req *http.Request, decision requestDecision, resp *http.Response, in freshnessInput, _ responseAdmissionConfig, _ freshnessConfig) responsePipeline {
		pipelineCalls++
		captured = in
		return responsePipeline{}
	}

	body := &trackingBody{data: "ok"}
	resp0 := t3dResponse(200, http.Header{
		"Date":          {t3dT0.Format(http.TimeFormat)},
		"Cache-Control": {"max-age=60"},
	}, body, 2)
	origin := &clockAwareOrigin{clock: clock, resp: resp0}

	got, err := eng.RoundTrip(t3dRequest(t), origin)
	if err != nil || got != resp0 {
		t.Fatalf("roundtrip: resp=%v err=%v", got, err)
	}
	if origin.callsAtEntry != 1 {
		t.Fatalf("origin saw %d clock samples, want 1 (RequestTime)", origin.callsAtEntry)
	}
	if clock.calls != 3 || pipelineCalls != 1 {
		t.Fatalf("clock calls=%d pipeline calls=%d", clock.calls, pipelineCalls)
	}
	if !captured.RequestTime.Equal(t3dT0) || !captured.ResponseTime.Equal(t3dT1) || !captured.Now.Equal(t3dT2) {
		t.Fatalf("freshness input=%+v", captured)
	}
	if body.reads != 0 || body.closes != 0 {
		t.Fatalf("engine consumed the body: reads=%d closes=%d", body.reads, body.closes)
	}
}

func TestEngineT3dOriginErrorSkipsPipeline(t *testing.T) {
	eng := newTestEngine(t, t3dConfig())
	clock := &sequenceClock{times: []time.Time{t3dT0}}
	eng.now = clock.now

	pipelineCalls := 0
	eng.pipeline = func(req *http.Request, decision requestDecision, resp *http.Response, in freshnessInput, _ responseAdmissionConfig, _ freshnessConfig) responsePipeline {
		pipelineCalls++
		return responsePipeline{}
	}

	sentinel := errors.New("origin down")
	origin := &clockAwareOrigin{clock: clock, err: sentinel}
	got, err := eng.RoundTrip(t3dRequest(t), origin)
	if got != nil || err != sentinel {
		t.Fatalf("resp=%v err=%v", got, err)
	}
	if origin.callsAtEntry != 1 {
		t.Fatalf("origin saw %d clock samples, want 1 (RequestTime)", origin.callsAtEntry)
	}
	if clock.calls != 1 || pipelineCalls != 0 {
		t.Fatalf("clock calls=%d pipeline calls=%d", clock.calls, pipelineCalls)
	}
}

func TestEngineT3dIneligibleSkipsClockAndPipeline(t *testing.T) {
	eng := newTestEngine(t, t3dConfig())
	clock := &sequenceClock{times: []time.Time{t3dT0, t3dT1, t3dT2}}
	eng.now = clock.now

	pipelineCalls := 0
	eng.pipeline = func(req *http.Request, decision requestDecision, resp *http.Response, in freshnessInput, _ responseAdmissionConfig, _ freshnessConfig) responsePipeline {
		pipelineCalls++
		return responsePipeline{}
	}

	req := t3dRequest(t)
	req.Header.Set("Authorization", "Bearer secret")
	resp0 := t3dResponse(200, http.Header{"X-Test": {"v"}}, http.NoBody, 0)
	origin := &scriptedOrigin{resp: resp0}

	got, err := eng.RoundTrip(req, origin)
	if err != nil || got != resp0 {
		t.Fatalf("resp=%v err=%v", got, err)
	}
	if clock.calls != 0 || pipelineCalls != 0 {
		t.Fatalf("clock calls=%d pipeline calls=%d", clock.calls, pipelineCalls)
	}
}

func TestEngineT3dPipelinePanicIsFailOpen(t *testing.T) {
	eng := newTestEngine(t, t3dConfig())
	eng.now = (&sequenceClock{times: []time.Time{t3dT0, t3dT1, t3dT2}}).now
	eng.pipeline = func(req *http.Request, decision requestDecision, resp *http.Response, in freshnessInput, _ responseAdmissionConfig, _ freshnessConfig) responsePipeline {
		panic("boom")
	}

	body := &trackingBody{data: "ok"}
	resp0 := t3dResponse(200, http.Header{
		"Date":          {t3dT0.Format(http.TimeFormat)},
		"Cache-Control": {"max-age=60"},
	}, body, 2)
	origin := &scriptedOrigin{resp: resp0}

	got, err := eng.RoundTrip(t3dRequest(t), origin)
	if err != nil || got != resp0 {
		t.Fatalf("panic changed the result: resp=%v err=%v", got, err)
	}
	if body.reads != 0 || body.closes != 0 {
		t.Fatalf("panic path consumed the body: reads=%d closes=%d", body.reads, body.closes)
	}
}

func TestEngineT3dResponseAndErrorPassThrough(t *testing.T) {
	eng := newTestEngine(t, t3dConfig())
	clock := &sequenceClock{times: []time.Time{t3dT0}}
	eng.now = clock.now

	pipelineCalls := 0
	eng.pipeline = func(req *http.Request, decision requestDecision, resp *http.Response, in freshnessInput, _ responseAdmissionConfig, _ freshnessConfig) responsePipeline {
		pipelineCalls++
		return responsePipeline{}
	}

	body := &trackingBody{data: "partial"}
	resp0 := t3dResponse(200, http.Header{"X-Test": {"v"}}, body, 7)
	sentinel := errors.New("partial origin error")
	origin := &clockAwareOrigin{clock: clock, resp: resp0, err: sentinel}

	got, err := eng.RoundTrip(t3dRequest(t), origin)
	if got != resp0 || err != sentinel {
		t.Fatalf("resp=%v err=%v", got, err)
	}
	if origin.callsAtEntry != 1 {
		t.Fatalf("origin saw %d clock samples, want 1 (RequestTime)", origin.callsAtEntry)
	}
	if clock.calls != 1 || pipelineCalls != 0 {
		t.Fatalf("clock calls=%d pipeline calls=%d", clock.calls, pipelineCalls)
	}
	if body.reads != 0 || body.closes != 0 {
		t.Fatalf("response+error consumed the body: reads=%d closes=%d", body.reads, body.closes)
	}
}

type t3dMutatingOrigin struct {
	resp  *http.Response
	calls int
}

func (o *t3dMutatingOrigin) RoundTrip(r *http.Request) (*http.Response, error) {
	o.calls++
	r.Header.Set("X-Origin-Mutation", "1")
	r.Host = "mutated.example"
	r.Method = http.MethodHead
	return o.resp, nil
}

func TestEngineT3dUsesIngressSnapshot(t *testing.T) {
	eng := newTestEngine(t, t3dConfig())

	pipelineCalls := 0
	var gotMethod, gotHost, gotMutation string
	eng.pipeline = func(req *http.Request, decision requestDecision, resp *http.Response, in freshnessInput, _ responseAdmissionConfig, _ freshnessConfig) responsePipeline {
		pipelineCalls++
		gotMethod = req.Method
		gotHost = req.Host
		gotMutation = req.Header.Get("X-Origin-Mutation")
		return responsePipeline{}
	}

	req := t3dRequest(t)
	resp0 := t3dResponse(200, http.Header{
		"Date":          {t3dT0.Format(http.TimeFormat)},
		"Cache-Control": {"max-age=60"},
	}, http.NoBody, 0)
	origin := &t3dMutatingOrigin{resp: resp0}

	got, err := eng.RoundTrip(req, origin)
	if err != nil || got != resp0 {
		t.Fatalf("roundtrip: resp=%v err=%v", got, err)
	}
	if pipelineCalls != 1 {
		t.Fatalf("pipeline calls=%d", pipelineCalls)
	}
	if gotMethod != http.MethodGet || gotHost != "example.com" || gotMutation != "" {
		t.Fatalf("pipeline saw mutated ingress: method=%q host=%q mutation=%q", gotMethod, gotHost, gotMutation)
	}
}

func TestEngineT3dNilResponseSkipsPipeline(t *testing.T) {
	eng := newTestEngine(t, t3dConfig())
	clock := &sequenceClock{times: []time.Time{t3dT0}}
	eng.now = clock.now

	pipelineCalls := 0
	eng.pipeline = func(req *http.Request, decision requestDecision, resp *http.Response, in freshnessInput, _ responseAdmissionConfig, _ freshnessConfig) responsePipeline {
		pipelineCalls++
		return responsePipeline{}
	}

	origin := &scriptedOrigin{}
	got, err := eng.RoundTrip(t3dRequest(t), origin)
	if got != nil || err != nil {
		t.Fatalf("resp=%v err=%v", got, err)
	}
	if clock.calls != 1 || pipelineCalls != 0 {
		t.Fatalf("clock calls=%d pipeline calls=%d", clock.calls, pipelineCalls)
	}
}

func TestEngineT3dNoDiskWrites(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	cfg := t3dConfig()
	cfg.DiskPath = dir
	eng := newTestEngine(t, cfg)

	origin := &scriptedOrigin{resp: t3dResponse(200, http.Header{
		"Date":          {t3dT0.Format(http.TimeFormat)},
		"Cache-Control": {"max-age=60"},
	}, http.NoBody, 0)}
	got, err := eng.RoundTrip(t3dRequest(t), origin)
	if err != nil || got == nil {
		t.Fatalf("roundtrip: resp=%v err=%v", got, err)
	}
	if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
		t.Fatalf("cache directory was created or stat failed: %v", statErr)
	}
}

func TestEngineT3dNoHIT(t *testing.T) {
	eng := newTestEngine(t, t3dConfig())
	origin := &scriptedOrigin{resp: t3dResponse(200, http.Header{
		"Date":          {t3dT0.Format(http.TimeFormat)},
		"Cache-Control": {"max-age=60"},
	}, http.NoBody, 0)}

	for i := 0; i < 2; i++ {
		got, err := eng.RoundTrip(t3dRequest(t), origin)
		if err != nil || got == nil {
			t.Fatalf("roundtrip %d: resp=%v err=%v", i, got, err)
		}
	}
	if origin.calls != 2 {
		t.Fatalf("origin calls=%d want 2 (no HIT)", origin.calls)
	}
}

func TestEngineT3dNoResponseLogs(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	var buf bytes.Buffer
	log := zerolog.New(&buf).Level(zerolog.DebugLevel)
	eng, err := New(t3dConfig(), log)
	if err != nil {
		t.Fatalf("new: %v", err)
	}

	origin := &scriptedOrigin{resp: t3dResponse(200, http.Header{
		"Date":          {t3dT0.Format(http.TimeFormat)},
		"Cache-Control": {"max-age=60"},
	}, http.NoBody, 0)}
	got, err := eng.RoundTrip(t3dRequest(t), origin)
	if err != nil || got == nil {
		t.Fatalf("roundtrip: resp=%v err=%v", got, err)
	}

	out := strings.TrimSpace(buf.String())
	if out == "" {
		t.Fatal("expected the existing request decision log")
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 1 {
		t.Fatalf("expected exactly one log record, got %d:\n%s", len(lines), out)
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatalf("log is not JSON: %v", err)
	}
	if rec["event"] != "cache_request" {
		t.Fatalf("unexpected event: %v", rec)
	}
	for _, forbidden := range []string{"cache_response", "snapshot", "freshness", "admission", "cache_candidate"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("unexpected response-pipeline log %q: %s", forbidden, out)
		}
	}
}

type countingOrigin struct {
	mu       sync.Mutex
	calls    int
	makeResp func() *http.Response
}

func (o *countingOrigin) RoundTrip(r *http.Request) (*http.Response, error) {
	o.mu.Lock()
	o.calls++
	o.mu.Unlock()
	return o.makeResp(), nil
}

func TestEngineT3dConcurrentPassthrough(t *testing.T) {
	eng := newTestEngine(t, t3dConfig())
	origin := &countingOrigin{makeResp: func() *http.Response {
		return t3dResponse(200, http.Header{
			"Date":          {t3dT0.Format(http.TimeFormat)},
			"Cache-Control": {"max-age=60"},
		}, http.NoBody, 0)
	}}

	const n = 50
	reqs := make([]*http.Request, n)
	for i := range reqs {
		reqs[i] = t3dRequest(t)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, n)
	for _, req := range reqs {
		wg.Add(1)
		go func(req *http.Request) {
			defer wg.Done()
			resp, err := eng.RoundTrip(req, origin)
			if err != nil {
				errCh <- err
				return
			}
			if resp == nil {
				errCh <- errors.New("nil response")
				return
			}
			if resp.Body != nil {
				_ = resp.Body.Close()
			}
		}(req)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	origin.mu.Lock()
	calls := origin.calls
	origin.mu.Unlock()
	if calls != n {
		t.Fatalf("origin calls=%d want %d", calls, n)
	}
}
