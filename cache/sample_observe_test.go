package cache

import (
	"encoding/json"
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

func testSampler(mode string) *sampler {
	s := newSampler(mode, "", time.Minute, zerolog.Nop())
	s.maxObjectSize = DefaultMaxObjectSize
	return s
}

func sampleResponse(vary ...string) *http.Response {
	h := http.Header{}
	for _, v := range vary {
		h.Add("Vary", v)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     h,
		ProtoMajor: 1,
		Body:       io.NopCloser(strings.NewReader("ok")),
	}
}

func sampleRequest(path string) *http.Request {
	req, _ := http.NewRequest(http.MethodGet, "http://example.com"+path, nil)
	req.Header.Set("Accept-Encoding", "gzip")
	return req
}

func e003Map(t *testing.T, snap sampleSnapshot, key string) map[string]any {
	t.Helper()
	switch m := snap.E003[key].(type) {
	case map[string]any:
		return m
	case map[string]int64:
		out := make(map[string]any, len(m))
		for k, v := range m {
			out[k] = v
		}
		return out
	case map[string]map[string]int64:
		out := make(map[string]any, len(m))
		for k, v := range m {
			out[k] = v
		}
		return out
	}
	t.Fatalf("E003[%s] = %T, want map", key, snap.E003[key])
	return nil
}

func countsOf(v any) map[string]int64 {
	out := map[string]int64{}
	switch m := v.(type) {
	case map[string]int64:
		return m
	case map[string]any:
		for k, x := range m {
			switch n := x.(type) {
			case int64:
				out[k] = n
			case float64:
				out[k] = int64(n)
			}
		}
	}
	return out
}

func TestClassifyAE(t *testing.T) {
	long := strings.Repeat("a", maxVariantSize+1)
	cases := []struct {
		name     string
		values   []string
		presence string
		lines    string
		length   string
		token    string
		q        string
		syntax   string
	}{
		{"missing", nil, "missing", "", "", "", "", ""},
		{"empty", []string{""}, "empty", "", "", "", "", ""},
		{"gzip", []string{"gzip"}, "present", "1", "<=8192", "gzip", "none", "valid"},
		{"fractional", []string{"gzip;q=0.5"}, "present", "1", "<=8192", "gzip", "fractional", "valid"},
		{"zero", []string{"gzip;q=0"}, "present", "1", "<=8192", "gzip", "zero", "valid"},
		{"full", []string{"gzip;q=1"}, "present", "1", "<=8192", "gzip", "full", "valid"},
		{"mixed", []string{"gzip, br;q=0.5"}, "present", "1", "<=8192", "mixed", "fractional", "valid"},
		{"duplicate", []string{"gzip, gzip"}, "present", "1", "<=8192", "", "invalid", "duplicate"},
		{"bad q", []string{"gzip;q=2"}, "present", "1", "<=8192", "", "invalid", "malformed"},
		{"unknown param", []string{"gzip;foo=bar"}, "present", "1", "<=8192", "", "invalid", "malformed"},
		{"non tchar", []string{"gzïp"}, "present", "1", "<=8192", "", "invalid", "malformed"},
		{"two lines", []string{"gzip", "br"}, "present", "2", "<=8192", "", "", "multi-field"},
		{"three lines", []string{"gzip", "br", "zstd"}, "present", "3+", "<=8192", "", "", "multi-field"},
		{"too large", []string{long}, "present", "1", ">8192", "", "", "too-large"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, l, ln, tok, q, syn := classifyAE(tc.values)
			if p != tc.presence || l != tc.lines || ln != tc.length || tok != tc.token || q != tc.q || syn != tc.syntax {
				t.Fatalf("got (%q,%q,%q,%q,%q,%q), want (%q,%q,%q,%q,%q,%q)",
					p, l, ln, tok, q, syn, tc.presence, tc.lines, tc.length, tc.token, tc.q, tc.syntax)
			}
		})
	}
}

func TestSamplerVaryNormalization(t *testing.T) {
	s := testSampler(sampleModeE003)
	req := sampleRequest("/assets/a.js")
	s.recordResponse(s.buildRequestView(req), sampleResponse("Accept-Language, accept-language, ACCEPT-LANGUAGE, *, Accept-Encoding, a*b, a/b"))

	snap := s.snapshot(time.Now())
	vary := e003Map(t, snap, "vary")
	if got := countsOf(vary["names"])["accept-language"]; got != 3 {
		t.Fatalf("accept-language count = %d, want 3", got)
	}
	if snapshotInt(vary, "star") != 1 || snapshotInt(vary, "accept_encoding") != 1 {
		t.Fatalf("star/AE = %d/%d, want 1/1", snapshotInt(vary, "star"), snapshotInt(vary, "accept_encoding"))
	}
	if _, ok := countsOf(vary["names"])["a*b"]; !ok {
		t.Fatal("a*b should be a normal vary name")
	}
	if got := snapshotInt(vary, "invalid_name"); got != 1 {
		t.Fatalf("invalid_name = %d, want 1 (a/b)", got)
	}
}

func TestSamplerVaryNameLimits(t *testing.T) {
	s := testSampler(sampleModeE003)
	s.nameCap = 2
	s.nameMax = 8
	req := sampleRequest("/assets/a.js")
	s.recordResponse(s.buildRequestView(req), sampleResponse("aaa, bbb, ccc, toolongname, a/b"))

	snap := s.snapshot(time.Now())
	vary := e003Map(t, snap, "vary")
	if len(countsOf(vary["names"])) != 2 {
		t.Fatalf("names = %v, want 2", countsOf(vary["names"]))
	}
	if snapshotInt(vary, "name_overflow") != 1 {
		t.Fatalf("name_overflow = %d, want 1", snapshotInt(vary, "name_overflow"))
	}
	if snapshotInt(vary, "invalid_name") != 2 {
		t.Fatalf("invalid_name = %d, want 2", snapshotInt(vary, "invalid_name"))
	}
}

func TestSamplerUniqueHostPath(t *testing.T) {
	s := testSampler(sampleModeE003)
	reqs := []*http.Request{
		sampleRequest("/assets/a.js?v=1"),
		sampleRequest("/assets/a.js?v=2"),
		sampleRequest("/assets/b.js"),
		sampleRequest("/fileserver/a.js"),
		sampleRequest("/assets/b.js"),
	}
	for _, req := range reqs {
		s.recordResponse(s.buildRequestView(req), sampleResponse("Accept-Language"))
	}

	snap := s.snapshot(time.Now())
	unique := e003Map(t, snap, "unique")
	if got := countsOf(unique["per_path"])["/assets"]; got != 2 {
		t.Fatalf("/assets unique = %d, want 2 (query ignored)", got)
	}
	if got := countsOf(unique["per_path"])["/fileserver"]; got != 1 {
		t.Fatalf("/fileserver unique = %d, want 1", got)
	}
	if got := snapshotInt(snap.E003, "responses_200"); got != 5 {
		t.Fatalf("responses = %d, want 5", got)
	}
}

func TestSamplerUniqueOverflow(t *testing.T) {
	s := testSampler(sampleModeE003)
	s.uniqueCap = 2
	for _, p := range []string{"/assets/a", "/assets/b", "/assets/c"} {
		s.recordResponse(s.buildRequestView(sampleRequest(p)), sampleResponse("Accept-Language"))
	}
	snap := s.snapshot(time.Now())
	unique := e003Map(t, snap, "unique")
	if got := countsOf(unique["per_path"])["/assets"]; got != 2 {
		t.Fatalf("unique = %d, want 2", got)
	}
	if got := countsOf(unique["overflow_per_path"])["/assets"]; got != 1 {
		t.Fatalf("overflow = %d, want 1", got)
	}
}

func TestSamplerHostShape(t *testing.T) {
	s := testSampler(sampleModeE003)
	req := sampleRequest("/assets/a.js")
	req.Host = "example.com"
	s.recordResponse(s.buildRequestView(req), sampleResponse("Host"))

	snap := s.snapshot(time.Now())
	shapes := e003Map(t, snap, "request_shapes")
	host := countsOf(shapes["host"])
	if host["presence:present"] != 1 {
		t.Fatalf("host shape = %v", host)
	}
	if _, ok := countsOf(e003Map(t, snap, "vary")["names"])["host"]; !ok {
		t.Fatal("host should be tracked as a vary name")
	}
}

func TestSnapshotAtomicAndPrivacy(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "sample.json")
	s := newSampler(sampleModeBoth, out, time.Minute, zerolog.Nop())
	req := sampleRequest("/assets/secret-path")
	req.Header.Set("Accept-Encoding", "secret-token;q=0.5")
	s.observeRequest(req)
	s.observeResponse(s.buildRequestView(req), sampleResponse("Accept-Language"), nil)
	s.tick(time.Now())

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	var snap sampleSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatalf("snapshot is not valid JSON: %v", err)
	}
	if snap.RunID == "" || snap.SnapshotSeq != 1 || snap.CountersReset {
		t.Fatalf("snapshot metadata = %+v", snap)
	}
	if strings.Contains(string(data), "secret-token") || strings.Contains(string(data), "secret-path") {
		t.Fatal("snapshot leaked raw input")
	}
	if snap.Requests["total"] != 1 || snapshotInt(snap.E003, "responses_200") != 1 {
		t.Fatalf("counts = %+v / %v", snap.Requests, snap.E003)
	}
}

func TestSnapshotWriteFailureDoesNotPanic(t *testing.T) {
	s := newSampler(sampleModeE003, filepath.Join(t.TempDir(), "missing", "sample.json"), time.Minute, zerolog.Nop())
	s.recordResponse(s.buildRequestView(sampleRequest("/assets/a.js")), sampleResponse("Accept-Language"))
	s.tick(time.Now()) // must not panic
}

func TestSamplerGapDetection(t *testing.T) {
	s := testSampler(sampleModeE002)
	s.tick(s.startedAt.Add(2*s.interval + time.Second))
	snap := s.snapshot(time.Now())
	if snap.Gaps["missing_intervals"] != 1 {
		t.Fatalf("gaps = %v, want 1", snap.Gaps)
	}
}

type sampleOrigin struct {
	resp *http.Response
	err  error
	got  *http.Request
}

func (o *sampleOrigin) RoundTrip(req *http.Request) (*http.Response, error) {
	o.got = req
	return o.resp, o.err
}

func TestSamplerPassthroughUnchanged(t *testing.T) {
	resp := sampleResponse("Accept-Language")
	resp.Header.Set("X-Test", "1")
	origin := &sampleOrigin{resp: resp}
	s := testSampler(sampleModeBoth)
	e := &Engine{cfg: Config{Enabled: false}, log: zerolog.Nop(), sampler: s}

	req := sampleRequest("/assets/a.js")
	got, err := e.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if got != resp || origin.got != req {
		t.Fatal("engine changed the request or response identity")
	}
	if e.cfg.Enabled {
		t.Fatal("sampling changed Engine.Enabled")
	}
	if got.Header.Get("X-Test") != "1" {
		t.Fatal("response header changed")
	}
}

func TestSamplerPanicDoesNotBreakPassthrough(t *testing.T) {
	s := testSampler(sampleModeBoth)
	s.e002Presence = nil // force a panic inside recordAE
	resp := sampleResponse()
	e := &Engine{cfg: Config{Enabled: false}, log: zerolog.Nop(), sampler: s}
	got, err := e.RoundTrip(sampleRequest("/assets/a.js"), &sampleOrigin{resp: resp})
	if err != nil || got != resp {
		t.Fatalf("passthrough broke after sampler panic: resp=%v err=%v", got, err)
	}
}

func TestSamplerResponseUsesPreOriginView(t *testing.T) {
	s := testSampler(sampleModeBoth)
	e := &Engine{cfg: Config{}, log: zerolog.Nop(), sampler: s}
	req := sampleRequest("/assets/a.js")
	_, err := e.RoundTrip(req, &mutatingOrigin{resp: sampleResponse("Host, Accept-Language")})
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}

	snap := s.snapshot(time.Now())
	paths := countsOf(e003Map(t, snap, "paths"))
	if paths["/assets"] != 1 || paths["/fileserver"] != 0 {
		t.Fatalf("paths = %v; response observation saw the rewritten path", paths)
	}
	if got := countsOf(e003Map(t, snap, "unique")["per_path"])["/assets"]; got != 1 {
		t.Fatalf("unique /assets = %d, want 1", got)
	}
	tokens := countsOf(snap.E002["tokens"])
	if tokens["gzip"] != 1 || tokens["br"] != 0 {
		t.Fatalf("tokens = %v; E-002 saw the rewritten Accept-Encoding", tokens)
	}
	if got := countsOf(e003Map(t, snap, "request_shapes")["host"])["presence:present"]; got != 1 {
		t.Fatalf("host shape = %v", e003Map(t, snap, "request_shapes")["host"])
	}
}

type mutatingOrigin struct {
	resp *http.Response
}

func (m *mutatingOrigin) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Host = "origin.internal"
	req.URL.Host = "origin.internal"
	req.URL.Path = "/fileserver/mutated"
	req.Header.Set("Accept-Encoding", "br")
	return m.resp, nil
}

func TestNewSamplerFromEnv(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "e002")
	t.Setenv("TUNNEL_CACHE_SAMPLE_INTERVAL", "5m")
	if s := newSamplerFromEnv(zerolog.Nop()); s == nil || s.mode != sampleModeE002 {
		t.Fatalf("valid env did not create sampler: %+v", s)
	}

	t.Setenv("TUNNEL_CACHE_SAMPLE", "bogus")
	if s := newSamplerFromEnv(zerolog.Nop()); s != nil {
		t.Fatal("invalid mode should disable sampling")
	}

	t.Setenv("TUNNEL_CACHE_SAMPLE", "e003")
	t.Setenv("TUNNEL_CACHE_SAMPLE_INTERVAL", "30s")
	if s := newSamplerFromEnv(zerolog.Nop()); s != nil {
		t.Fatal("interval below minimum should disable sampling")
	}
}

func TestAttachSamplerRequiresCacheDisabled(t *testing.T) {
	enabled := &Engine{cfg: Config{Enabled: true}, log: zerolog.Nop()}
	enabled.attachSampler(testSampler(sampleModeBoth))
	if enabled.sampler != nil {
		t.Fatal("sampler attached while cache is enabled")
	}

	disabled := &Engine{cfg: Config{Enabled: false}, log: zerolog.Nop()}
	s := testSampler(sampleModeBoth)
	disabled.attachSampler(s)
	defer s.stop()
	if disabled.sampler != s {
		t.Fatal("sampler not attached while cache is disabled")
	}
}

func TestSamplerConcurrent(t *testing.T) {
	s := testSampler(sampleModeBoth)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := sampleRequest("/assets/" + strings.Repeat("a", i%10))
			req.Host = "h" + strings.Repeat("x", i%5)
			for j := 0; j < 10; j++ {
				v := s.observeRequest(req)
				s.observeResponse(v, sampleResponse("Accept-Language"), nil)
			}
		}(i)
	}
	wg.Wait()
	snap := s.snapshot(time.Now())
	if snap.Requests["total"] != 500 || snapshotInt(snap.E003, "responses_200") != 500 {
		t.Fatalf("totals = %v / %v", snap.Requests, snap.E003)
	}
}

func TestSamplerSaltFailureMarksUniqueIncomplete(t *testing.T) {
	s := testSampler(sampleModeE003)
	s.saltOK = false
	s.recordResponse(s.buildRequestView(sampleRequest("/assets/a.js")), sampleResponse("Accept-Language"))
	unique := e003Map(t, s.snapshot(time.Now()), "unique")
	if unique["salt_ok"] != false {
		t.Fatalf("salt_ok = %v, want false", unique["salt_ok"])
	}
	if got := countsOf(unique["per_path"]); len(got) != 0 {
		t.Fatalf("per_path = %v, want empty when salt failed", got)
	}

	ok := testSampler(sampleModeE003)
	ok.saltOK = true
	ok.recordResponse(ok.buildRequestView(sampleRequest("/assets/b.js")), sampleResponse("Accept-Language"))
	okUnique := e003Map(t, ok.snapshot(time.Now()), "unique")
	if okUnique["salt_ok"] != true {
		t.Fatalf("salt_ok = %v, want true", okUnique["salt_ok"])
	}
	if got := countsOf(okUnique["per_path"])["/assets"]; got != 1 {
		t.Fatalf("per_path = %d, want 1 when salt ok", got)
	}
}

func TestSamplerBudgetDedupesVaryNames(t *testing.T) {
	s := testSampler(sampleModeE003)
	req := sampleRequest("/assets/a.js")
	req.Header.Set("Accept-Language", "en")
	s.recordResponse(s.buildRequestView(req), sampleResponse("Accept-Language, Accept-Language", "accept-language"))
	budget := e003Map(t, s.snapshot(time.Now()), "budget")
	// One dimension: name(15)+'='(1)+value(2)=18; implicit AE 16+len("gzip")=20; total 38.
	if got := snapshotInt(budget, "max_observed"); got != 38 {
		t.Fatalf("max_observed = %d, want 38 (duplicate names must count once)", got)
	}
}

func TestSamplerBudgetExactFieldLines(t *testing.T) {
	s := testSampler(sampleModeE003)
	req := sampleRequest("/assets/a.js")
	req.Header["X-Thing"] = []string{"a", "b", "c", "d", "e"}
	s.recordResponse(s.buildRequestView(req), sampleResponse("X-Thing"))
	budget := e003Map(t, s.snapshot(time.Now()), "budget")
	// name(7)+'='(1) + four separators + values(5)=17; implicit AE 20; total 37.
	if got := snapshotInt(budget, "max_observed"); got != 37 {
		t.Fatalf("max_observed = %d, want 37 (exact 5 field lines)", got)
	}
}

func TestSamplerNilRequestDoesNotDeadlock(t *testing.T) {
	s := testSampler(sampleModeBoth)
	if v := s.safeObserveRequest(nil); v != nil {
		t.Fatalf("view = %v, want nil", v)
	}
	done := make(chan sampleSnapshot, 1)
	go func() { done <- s.snapshot(time.Now()) }()
	select {
	case snap := <-done:
		if snap.Requests["total"] != 0 {
			t.Fatalf("total = %d, want 0 after nil request", snap.Requests["total"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("snapshot blocked: mutex left locked after nil request")
	}
	s.observeRequest(sampleRequest("/assets/a.js"))
	if got := s.snapshot(time.Now()).Requests["total"]; got != 1 {
		t.Fatalf("total after nil = %d, want 1", got)
	}
}

func TestSamplerE002CountsAllInboundMethods(t *testing.T) {
	s := testSampler(sampleModeE002)
	post, _ := http.NewRequest(http.MethodPost, "http://example.com/assets/x", nil)
	post.Header.Set("Accept-Encoding", "br")
	up, _ := http.NewRequest(http.MethodGet, "http://example.com/ws", nil)
	up.Header.Set("Upgrade", "websocket")
	up.Header.Set("Accept-Encoding", "gzip")
	for _, req := range []*http.Request{post, up, sampleRequest("/assets/a.js")} {
		s.observeRequest(req)
	}
	snap := s.snapshot(time.Now())
	tokens := countsOf(snap.E002["tokens"])
	if tokens["br"] != 1 || tokens["gzip"] != 2 {
		t.Fatalf("tokens = %v, want br=1 gzip=2 (E-002 covers all inbound)", tokens)
	}
	if snap.Requests["other_methods"] != 1 || snap.Requests["websocket"] != 1 {
		t.Fatalf("requests = %v, want other=1 websocket=1", snap.Requests)
	}
}
