package cache

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

const (
	sampleModeE002 = "e002"
	sampleModeE003 = "e003"
	sampleModeBoth = "both"

	sampleFieldNameMax = 64
	sampleNameCap      = 64
	sampleUniqueCap    = 10000

	sampleDefaultInterval = 5 * time.Minute
	sampleMinInterval     = time.Minute
	sampleMaxInterval     = time.Hour
)

type sampler struct {
	mode     string
	out      string
	interval time.Duration
	log      zerolog.Logger

	startedAt time.Time
	runID     string
	salt      [32]byte
	saltOK    bool

	engineEnabled bool

	uniqueCap int
	nameCap   int
	nameMax   int

	mu sync.Mutex

	seq          int64
	lastSnapshot time.Time
	gaps         int64

	reqTotal     int64
	reqErrors    int64
	reqWS        int64
	reqOther     int64
	e002Presence map[string]int64
	e002Lines    map[string]int64
	e002Length   map[string]int64
	e002Tokens   map[string]int64
	e002Q        map[string]int64
	e002Syntax   map[string]int64

	e003Responses200 int64
	e003OtherStatus  map[string]int64
	e003PathCount    map[string]int64
	e003VaryInvalid  int64
	e003VaryOverflow int64
	e003VaryStar     int64
	e003VaryAE       int64
	e003VaryNames    map[string]int64
	e003Shapes       map[string]map[string]int64
	e003Unique       map[string]map[[8]byte]struct{}
	e003UniqueOver   map[string]int64
	e003BudgetMax    int64
	e003BudgetOver   int64
	e003BudgetMiss   int64

	startOnce sync.Once
	stopCh    chan struct{}
}

type fieldObservation struct {
	presence   string
	lines      string
	bucket     string
	valueBytes int
	lineCount  int
}

// requestView is the immutable E-003 snapshot taken before origin.RoundTrip.
type requestView struct {
	method        string
	pathClass     string
	hostPresent   bool
	hostBytes     int
	hostBucket    string
	uniqueKey     [8]byte
	hasUnique     bool
	aeLen         int
	aeOK          bool
	shapes        map[string]fieldObservation
	shapeOverflow bool
}

func newSamplerFromEnv(log zerolog.Logger) *sampler {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("TUNNEL_CACHE_SAMPLE")))
	if mode == "" {
		return nil
	}
	if mode != sampleModeE002 && mode != sampleModeE003 && mode != sampleModeBoth {
		log.Warn().Str("mode", mode).Msg("cache sample: invalid TUNNEL_CACHE_SAMPLE, disabled")
		return nil
	}
	interval := sampleDefaultInterval
	if raw := strings.TrimSpace(os.Getenv("TUNNEL_CACHE_SAMPLE_INTERVAL")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < sampleMinInterval || d > sampleMaxInterval {
			log.Warn().Str("interval", raw).Msg("cache sample: invalid TUNNEL_CACHE_SAMPLE_INTERVAL, disabled")
			return nil
		}
		interval = d
	}
	return newSampler(mode, strings.TrimSpace(os.Getenv("TUNNEL_CACHE_SAMPLE_OUT")), interval, log)
}

func newSampler(mode, out string, interval time.Duration, log zerolog.Logger) *sampler {
	s := &sampler{
		mode:         mode,
		out:          out,
		interval:     interval,
		log:          log.With().Str("component", "cache-sample").Logger(),
		startedAt:    time.Now(),
		uniqueCap:    sampleUniqueCap,
		nameCap:      sampleNameCap,
		nameMax:      sampleFieldNameMax,
		e002Presence: map[string]int64{}, e002Lines: map[string]int64{},
		e002Length: map[string]int64{}, e002Tokens: map[string]int64{},
		e002Q: map[string]int64{}, e002Syntax: map[string]int64{},
		e003OtherStatus: map[string]int64{}, e003PathCount: map[string]int64{},
		e003VaryNames: map[string]int64{}, e003Shapes: map[string]map[string]int64{},
		e003Unique: map[string]map[[8]byte]struct{}{}, e003UniqueOver: map[string]int64{},
	}
	s.runID = newRunID()
	if _, err := rand.Read(s.salt[:]); err == nil {
		s.saltOK = true
	}
	s.lastSnapshot = s.startedAt
	return s
}

func newRunID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 16)
}

func (s *sampler) wantsE002() bool { return s.mode == sampleModeE002 || s.mode == sampleModeBoth }
func (s *sampler) wantsE003() bool { return s.mode == sampleModeE003 || s.mode == sampleModeBoth }

func (s *sampler) start() {
	s.startOnce.Do(func() {
		s.stopCh = make(chan struct{})
		go s.loop()
	})
}

func (s *sampler) stop() {
	if s.stopCh != nil {
		close(s.stopCh)
	}
}

func (s *sampler) loop() {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case now := <-t.C:
			s.tick(now)
		case <-s.stopCh:
			return
		}
	}
}

func (s *sampler) safeObserveRequest(req *http.Request) (view *requestView) {
	defer func() { _ = recover() }()
	return s.observeRequest(req)
}

func (s *sampler) safeObserveResponse(view *requestView, resp *http.Response, err error) {
	defer func() { _ = recover() }()
	s.observeResponse(view, resp, err)
}

func (s *sampler) observeRequest(req *http.Request) *requestView {
	if req == nil {
		return nil
	}
	ws := req.Header.Get("Upgrade") != ""
	get := req.Method == http.MethodGet
	head := req.Method == http.MethodHead
	s.mu.Lock()
	s.reqTotal++
	if ws {
		s.reqWS++
	} else if !get && !head {
		s.reqOther++
	}
	s.mu.Unlock()

	if s.wantsE002() {
		s.recordAE(req.Header.Values("Accept-Encoding"))
	}
	if ws || !get || !s.wantsE003() {
		return nil
	}
	return s.buildRequestView(req)
}

func (s *sampler) buildRequestView(req *http.Request) *requestView {
	v := &requestView{
		method:    req.Method,
		pathClass: pathClass(req.URL.Path),
		shapes:    map[string]fieldObservation{},
	}
	if req.Host != "" {
		v.hostPresent = true
		v.hostBytes = len(req.Host)
		v.hostBucket = bucketForLen(len(req.Host))
		v.shapes["host"] = fieldObservation{
			presence: "present", lines: "1", bucket: v.hostBucket, valueBytes: v.hostBytes, lineCount: 1,
		}
	} else {
		v.shapes["host"] = fieldObservation{presence: "missing", bucket: "0"}
	}
	if s.saltOK {
		v.uniqueKey = uniqueKeyFor(s.salt, req.Host, req.URL.Path)
		v.hasUnique = true
	}
	v.aeLen, v.aeOK = requestAELength(req)
	for key, values := range req.Header {
		name := strings.ToLower(key)
		if !validVaryName(name, s.nameMax) {
			continue
		}
		if _, exists := v.shapes[name]; exists {
			continue
		}
		if len(v.shapes) >= s.nameCap {
			v.shapeOverflow = true
			continue
		}
		v.shapes[name] = observationOf(values)
	}
	return v
}

func observationOf(values []string) fieldObservation {
	total := 0
	nonEmpty := false
	for _, v := range values {
		total += len(v)
		if v != "" {
			nonEmpty = true
		}
	}
	if len(values) == 0 || !nonEmpty {
		return fieldObservation{presence: "present-empty", lines: lineBucket(len(values)), bucket: "0", lineCount: len(values)}
	}
	return fieldObservation{
		presence: "present", lines: lineBucket(len(values)),
		bucket: bucketForLen(total), valueBytes: total, lineCount: len(values),
	}
}

func (s *sampler) observeResponse(view *requestView, resp *http.Response, err error) {
	s.mu.Lock()
	if err != nil {
		s.reqErrors++
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	if !s.wantsE003() || view == nil || view.method != http.MethodGet || resp == nil {
		return
	}
	if resp.StatusCode != http.StatusOK {
		s.mu.Lock()
		s.e003OtherStatus[strconv.Itoa(resp.StatusCode)]++
		s.mu.Unlock()
		return
	}
	if resp.Body == nil {
		s.mu.Lock()
		s.e003OtherStatus["body_nil"]++
		s.mu.Unlock()
		return
	}
	s.recordResponse(view, resp)
}

func (s *sampler) recordAE(values []string) {
	presence, lines, length, token, q, syntax := classifyAE(values)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.e002Presence[presence]++
	if lines != "" {
		s.e002Lines[lines]++
	}
	if length != "" {
		s.e002Length[length]++
	}
	if token != "" {
		s.e002Tokens[token]++
	}
	if q != "" {
		s.e002Q[q]++
	}
	if syntax != "" {
		s.e002Syntax[syntax]++
	}
}

func classifyAE(values []string) (presence, lines, length, token, q, syntax string) {
	if len(values) == 0 {
		return "missing", "", "", "", "", ""
	}
	total := 0
	nonEmpty := false
	for _, v := range values {
		total += len(v)
		if v != "" {
			nonEmpty = true
		}
	}
	if !nonEmpty {
		return "empty", "", "", "", "", ""
	}
	switch {
	case len(values) == 1:
		lines = "1"
	case len(values) == 2:
		lines = "2"
	default:
		lines = "3+"
	}
	if total > maxVariantSize {
		length = ">8192"
	} else {
		length = "<=8192"
	}
	if len(values) != 1 {
		return "present", lines, length, "", "", "multi-field"
	}
	if total > maxVariantSize {
		return "present", lines, length, "", "", "too-large"
	}
	ae, err := parseAcceptEncoding(values)
	if err != nil {
		q = "invalid"
		switch {
		case errors.Is(err, errAcceptEncodingDuplicate):
			syntax = "duplicate"
		case errors.Is(err, errAcceptEncodingTooLarge):
			syntax = "too-large"
		case errors.Is(err, errAcceptEncodingMultiField):
			syntax = "multi-field"
		default:
			syntax = "malformed"
		}
		return "present", lines, length, "", q, syntax
	}
	syntax = "valid"
	token = tokenClass(ae)
	q = qClass(ae, values[0])
	return "present", lines, length, token, q, syntax
}

func tokenClass(ae acceptEncoding) string {
	seen := map[string]bool{}
	for _, d := range ae.directives {
		switch d.token {
		case "gzip", "br", "zstd", "deflate", "identity":
			seen[d.token] = true
		default:
			seen["other"] = true
		}
	}
	if len(seen) == 0 {
		return "other"
	}
	if len(seen) > 1 {
		return "mixed"
	}
	for k := range seen {
		return k
	}
	return "other"
}

func qClass(ae acceptEncoding, raw string) string {
	hasQ := hasQParam(raw)
	fractional, zero := false, false
	for _, d := range ae.directives {
		switch {
		case d.q > 0 && d.q < qFull:
			fractional = true
		case d.q == 0:
			zero = true
		}
	}
	switch {
	case fractional:
		return "fractional"
	case zero:
		return "zero"
	case hasQ:
		return "full"
	default:
		return "none"
	}
}

func hasQParam(raw string) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] != ';' {
			continue
		}
		j := i + 1
		for j < len(raw) && isOWS(raw[j]) {
			j++
		}
		if j+1 < len(raw) && (raw[j] == 'q' || raw[j] == 'Q') && raw[j+1] == '=' {
			return true
		}
	}
	return false
}

func (s *sampler) recordResponse(v *requestView, resp *http.Response) {
	s.mu.Lock()
	s.e003Responses200++
	s.e003PathCount[v.pathClass]++
	if v.hasUnique {
		s.recordUniqueLocked(v.pathClass, v.uniqueKey)
	}
	s.mu.Unlock()

	s.recordVary(v, resp)
	s.recordBudget(v, resp)
}

func pathClass(path string) string {
	if strings.HasPrefix(path, "/assets") {
		return "/assets"
	}
	if strings.HasPrefix(path, "/fileserver") {
		return "/fileserver"
	}
	return "other"
}

func uniqueKeyFor(salt [32]byte, host, path string) [8]byte {
	h := sha256.New()
	h.Write(salt[:])
	h.Write([]byte{0})
	h.Write([]byte(host))
	h.Write([]byte{0})
	h.Write([]byte(path))
	var key [8]byte
	copy(key[:], h.Sum(nil)[:8])
	return key
}

func (s *sampler) recordUniqueLocked(class string, key [8]byte) {
	set := s.e003Unique[class]
	if set == nil {
		set = map[[8]byte]struct{}{}
		s.e003Unique[class] = set
	}
	if _, ok := set[key]; ok {
		return
	}
	if len(set) >= s.uniqueCap {
		s.e003UniqueOver[class]++
		return
	}
	set[key] = struct{}{}
}

func (s *sampler) recordVary(v *requestView, resp *http.Response) {
	for _, line := range resp.Header.Values("Vary") {
		for _, member := range strings.Split(line, ",") {
			member = trimOWS(member)
			if member == "" {
				continue
			}
			if member == "*" {
				s.mu.Lock()
				s.e003VaryStar++
				s.mu.Unlock()
				continue
			}
			if !validVaryName(member, s.nameMax) {
				s.mu.Lock()
				s.e003VaryInvalid++
				s.mu.Unlock()
				continue
			}
			name := strings.ToLower(member)
			if name == acceptEncodingHeaderName {
				s.mu.Lock()
				s.e003VaryAE++
				s.mu.Unlock()
				continue
			}
			s.mu.Lock()
			if _, known := s.e003VaryNames[name]; !known && len(s.e003VaryNames) >= s.nameCap {
				s.e003VaryOverflow++
				s.mu.Unlock()
				continue
			}
			s.e003VaryNames[name]++
			s.mu.Unlock()
			s.recordShape(v, name)
		}
	}
}

func validVaryName(name string, max int) bool {
	if len(name) == 0 || len(name) > max {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isTChar(name[i]) {
			return false
		}
	}
	return true
}

func (s *sampler) recordShape(v *requestView, name string) {
	obs, ok := v.shapes[name]
	presence, lines, bucket := "missing", "", "0"
	if ok {
		presence, lines, bucket = obs.presence, obs.lines, obs.bucket
	} else if v.shapeOverflow {
		presence, bucket = "unknown", "unknown"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	shape := s.e003Shapes[name]
	if shape == nil {
		shape = map[string]int64{}
		s.e003Shapes[name] = shape
	}
	shape["presence:"+presence]++
	if lines != "" {
		shape["lines:"+lines]++
	}
	shape["len:"+bucket]++
}

func lineBucket(n int) string {
	if n <= 1 {
		return "1"
	}
	if n == 2 {
		return "2"
	}
	return "3+"
}

func bucketForLen(n int) string {
	if n == 0 {
		return "0"
	}
	if n <= 64 {
		return "1-64"
	}
	if n <= 1024 {
		return "65-1024"
	}
	return ">1024"
}

func requestAELength(req *http.Request) (int, bool) {
	values, ok := req.Header[textproto.CanonicalMIMEHeaderKey(acceptEncodingHeaderName)]
	if !ok || len(values) != 1 {
		return 0, false
	}
	ae, err := parseAcceptEncoding(values)
	if err != nil {
		return 0, false
	}
	return acceptEncodingNameAndEq + len(canonicalAcceptEncoding(ae)), true
}

func (s *sampler) recordBudget(v *requestView, resp *http.Response) {
	total := 0
	seen := map[string]struct{}{}
	for _, line := range resp.Header.Values("Vary") {
		for _, member := range strings.Split(line, ",") {
			member = trimOWS(member)
			if member == "" || member == "*" || !validVaryName(member, s.nameMax) {
				continue
			}
			name := strings.ToLower(member)
			if name == acceptEncodingHeaderName {
				continue
			}
			if _, dup := seen[name]; dup {
				continue
			}
			seen[name] = struct{}{}
			obs, ok := v.shapes[name]
			if !ok {
				if v.shapeOverflow {
					s.mu.Lock()
					s.e003BudgetMiss++
					s.mu.Unlock()
					return
				}
				obs = fieldObservation{presence: "missing", bucket: "0"}
			}
			total += len(name) + 1
			if obs.lineCount > 1 {
				total += obs.lineCount - 1
			}
			total += obs.valueBytes
		}
	}
	if !v.aeOK {
		s.mu.Lock()
		s.e003BudgetMiss++
		s.mu.Unlock()
		return
	}
	total += v.aeLen
	s.mu.Lock()
	if int64(total) > s.e003BudgetMax {
		s.e003BudgetMax = int64(total)
	}
	if total > maxVariantSize {
		s.e003BudgetOver++
	}
	s.mu.Unlock()
}
func (s *sampler) tick(now time.Time) {
	if now.Sub(s.lastSnapshot) > 2*s.interval {
		s.mu.Lock()
		s.gaps++
		s.mu.Unlock()
	}
	snap := s.snapshot(now)
	s.lastSnapshot = now
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		s.log.Warn().Err(err).Msg("cache sample: marshal failed")
		return
	}
	if s.out != "" {
		if err := writeSnapshotAtomic(s.out, data); err != nil {
			s.log.Warn().Err(err).Msg("cache sample: snapshot write failed")
		}
	}
	s.log.Info().
		Str("run_id", snap.RunID).Int64("snapshot_seq", snap.SnapshotSeq).
		Int64("requests", snap.Requests["total"]).Int64("responses_200", snapshotInt(snap.E003, "responses_200")).
		Msg("cache sample snapshot")
}

func snapshotInt(m map[string]any, key string) int64 {
	if v, ok := m[key].(int64); ok {
		return v
	}
	if v, ok := m[key].(float64); ok {
		return int64(v)
	}
	return 0
}

type sampleSnapshot struct {
	RunID           string           `json:"run_id"`
	StartedAt       string           `json:"started_at"`
	UpdatedAt       string           `json:"updated_at"`
	IntervalSeconds int64            `json:"interval_seconds"`
	SnapshotSeq     int64            `json:"snapshot_seq"`
	CountersReset   bool             `json:"counters_reset"`
	Mode            string           `json:"mode"`
	EngineEnabled   bool             `json:"engine_enabled"`
	Requests        map[string]int64 `json:"requests"`
	E002            map[string]any   `json:"e002"`
	E003            map[string]any   `json:"e003"`
	Gaps            map[string]int64 `json:"gaps"`
}

func (s *sampler) snapshot(now time.Time) sampleSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	snap := sampleSnapshot{
		RunID:           s.runID,
		StartedAt:       s.startedAt.Format(time.RFC3339),
		UpdatedAt:       now.Format(time.RFC3339),
		IntervalSeconds: int64(s.interval / time.Second),
		SnapshotSeq:     s.seq,
		Mode:            s.mode,
		EngineEnabled:   s.engineEnabled,
		Requests: map[string]int64{
			"total": s.reqTotal, "errors": s.reqErrors,
			"websocket": s.reqWS, "other_methods": s.reqOther,
		},
		E002: map[string]any{
			"presence": copyCounts(s.e002Presence), "field_lines": copyCounts(s.e002Lines), "length": copyCounts(s.e002Length),
			"tokens": copyCounts(s.e002Tokens), "q": copyCounts(s.e002Q), "syntax": copyCounts(s.e002Syntax),
		},
		E003: map[string]any{
			"responses_200": s.e003Responses200, "other_status": copyCounts(s.e003OtherStatus), "paths": copyCounts(s.e003PathCount),
			"vary": map[string]any{
				"invalid_name": s.e003VaryInvalid, "name_overflow": s.e003VaryOverflow,
				"star": s.e003VaryStar, "accept_encoding": s.e003VaryAE, "names": copyCounts(s.e003VaryNames),
			},
			"unique":         map[string]any{"salt_ok": s.saltOK, "per_path": s.uniqueCountsLocked(), "overflow_per_path": copyCounts(s.e003UniqueOver)},
			"request_shapes": copyNested(s.e003Shapes),
			"budget":         map[string]int64{"max_observed": s.e003BudgetMax, "over_budget": s.e003BudgetOver, "unknown": s.e003BudgetMiss},
		},
		Gaps: map[string]int64{"missing_intervals": s.gaps},
	}
	return snap
}

func (s *sampler) uniqueCountsLocked() map[string]int64 {
	out := map[string]int64{}
	for class, set := range s.e003Unique {
		out[class] = int64(len(set))
	}
	return out
}

func copyCounts(in map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func copyNested(in map[string]map[string]int64) map[string]map[string]int64 {
	out := make(map[string]map[string]int64, len(in))
	for k, v := range in {
		m := make(map[string]int64, len(v))
		for kk, vv := range v {
			m[kk] = vv
		}
		out[k] = m
	}
	return out
}

func writeSnapshotAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".cache-sample-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
