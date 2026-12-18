package cache

import (
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

const (
	schemaVersion     = "e003-sample-v2"
	classifierVersion = "e003-candidate-v1"
)

var (
	buildVersion  = "unknown"
	buildRevision = "unknown"
)

type varyStats struct {
	invalid  int64
	overflow int64
	star     int64
	ae       int64
	names    map[string]int64
}

type budgetStats struct {
	maxObserved int64
	over        int64
	unknown     int64
}

// subsetStats holds the statistics shared by the observation universe and the
// candidate subset. They are never merged across subsets.
type subsetStats struct {
	responses  int64
	paths      map[string]int64
	unique     map[string]map[[8]byte]struct{}
	uniqueOver map[string]int64
	vary       varyStats
	budget     budgetStats
}

type candidateStats struct {
	subsetStats
	nonCandidate int64
	undecidable  int64
	reasons      candidateReasons
}

type buildInfo struct {
	Version  string `json:"version"`
	Revision string `json:"revision"`
}

func newVaryStats() varyStats {
	return varyStats{names: map[string]int64{}}
}

func newSubsetStats() subsetStats {
	return subsetStats{
		paths:      map[string]int64{},
		unique:     map[string]map[[8]byte]struct{}{},
		uniqueOver: map[string]int64{},
		vary:       newVaryStats(),
	}
}

func newCandidateStats() candidateStats {
	return candidateStats{subsetStats: newSubsetStats()}
}

func (r *candidateReasons) add(o candidateReasons) {
	r.NoView += o.NoView
	r.Method += o.Method
	r.Upgrade += o.Upgrade
	r.Status += o.Status
	r.SetCookie += o.SetCookie
	r.CacheControl += o.CacheControl
	r.CacheControlParse += o.CacheControlParse
	r.VaryStar += o.VaryStar
	r.VaryInvalid += o.VaryInvalid
	r.BudgetOver += o.BudgetOver
	r.BudgetUnknown += o.BudgetUnknown
	r.CLUnknown += o.CLUnknown
	r.CLInvalid += o.CLInvalid
	r.CLOver += o.CLOver
	r.CLConfig += o.CLConfig
	r.ContentTypeSSE += o.ContentTypeSSE
	r.ContentTypeParse += o.ContentTypeParse
	r.ContentTypeMulti += o.ContentTypeMulti
	r.TrailerPresent += o.TrailerPresent
	r.TrailerUnknown += o.TrailerUnknown
	r.BodyNil += o.BodyNil
}

func (s *sampler) recordCandidateVary(v *requestView, resp *http.Response) {
	for _, line := range resp.Header.Values("Vary") {
		for _, member := range strings.Split(line, ",") {
			member = trimOWS(member)
			if member == "" {
				continue
			}
			if member == "*" {
				s.mu.Lock()
				s.cand.vary.star++
				s.mu.Unlock()
				continue
			}
			if !validVaryName(member, s.nameMax) {
				s.mu.Lock()
				s.cand.vary.invalid++
				s.mu.Unlock()
				continue
			}
			name := strings.ToLower(member)
			if name == acceptEncodingHeaderName {
				s.mu.Lock()
				s.cand.vary.ae++
				s.mu.Unlock()
				continue
			}
			s.mu.Lock()
			if _, known := s.cand.vary.names[name]; !known && len(s.cand.vary.names) >= s.nameCap {
				s.cand.vary.overflow++
				s.mu.Unlock()
				continue
			}
			s.cand.vary.names[name]++
			s.mu.Unlock()
		}
	}
}

func (s *sampler) recordCandidateBudget(v *requestView, resp *http.Response) {
	total, ok := varyBudget(v, resp, s.nameMax)
	if !ok {
		s.mu.Lock()
		s.cand.budget.unknown++
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	if total > s.cand.budget.maxObserved {
		s.cand.budget.maxObserved = total
	}
	if total > int64(maxVariantSize) {
		s.cand.budget.over++
	}
	s.mu.Unlock()
}

func recordUnique(unique map[string]map[[8]byte]struct{}, over map[string]int64, cap int, class string, key [8]byte) {
	set := unique[class]
	if set == nil {
		set = map[[8]byte]struct{}{}
		unique[class] = set
	}
	if _, ok := set[key]; ok {
		return
	}
	if len(set) >= cap {
		over[class]++
		return
	}
	set[key] = struct{}{}
}

func uniqueCounts(m map[string]map[[8]byte]struct{}) map[string]int64 {
	out := map[string]int64{}
	for class, set := range m {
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

func reasonsMap(r candidateReasons) map[string]int64 {
	return map[string]int64{
		"no_view":                r.NoView,
		"method":                 r.Method,
		"upgrade":                r.Upgrade,
		"status":                 r.Status,
		"set_cookie":             r.SetCookie,
		"cache_control":          r.CacheControl,
		"cache_control_parse":    r.CacheControlParse,
		"vary_star":              r.VaryStar,
		"vary_invalid":           r.VaryInvalid,
		"budget_over":            r.BudgetOver,
		"budget_unknown":         r.BudgetUnknown,
		"content_length_unknown": r.CLUnknown,
		"content_length_invalid": r.CLInvalid,
		"content_length_over":    r.CLOver,
		"content_length_config":  r.CLConfig,
		"content_type_sse":       r.ContentTypeSSE,
		"content_type_parse":     r.ContentTypeParse,
		"content_type_multi":     r.ContentTypeMulti,
		"trailer_present":        r.TrailerPresent,
		"trailer_unknown":        r.TrailerUnknown,
		"body_nil":               r.BodyNil,
	}
}

func buildInfoNow() buildInfo {
	return resolveBuildInfo(buildVersion, buildRevision, debug.ReadBuildInfo)
}

func resolveBuildInfo(
	injectedVersion, injectedRevision string,
	readBuildInfo func() (*debug.BuildInfo, bool),
) buildInfo {
	versionUnset := isUninjectedBuildValue(injectedVersion)
	revisionUnset := isUninjectedBuildValue(injectedRevision)
	if versionUnset && revisionUnset {
		return fallbackBuildInfo(readBuildInfo)
	}
	if !isValidBuildVersion(injectedVersion) || !isValidBuildRevision(injectedRevision) {
		return unknownBuildInfo()
	}
	return buildInfo{Version: injectedVersion, Revision: injectedRevision}
}

func isUninjectedBuildValue(s string) bool {
	if s == "" || s == "unknown" {
		return true
	}
	for i := 0; i < len(s); i++ {
		if !isASCIIWhitespace(s[i]) {
			return false
		}
	}
	return true
}

func isASCIIWhitespace(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\r', '\v', '\f':
		return true
	default:
		return false
	}
}

func isValidBuildVersion(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	switch strings.ToLower(s) {
	case "unknown", "dev", "(devel)":
		return false
	}
	if !isBuildAlnum(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if isBuildAlnum(c) || c == '.' || c == '_' || c == '+' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func isBuildAlnum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isValidBuildRevision(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			continue
		}
		return false
	}
	return true
}

func fallbackBuildInfo(readBuildInfo func() (*debug.BuildInfo, bool)) buildInfo {
	if readBuildInfo == nil {
		return unknownBuildInfo()
	}
	bi, ok := readBuildInfo()
	if !ok || bi == nil {
		return unknownBuildInfo()
	}
	out := buildInfo{Version: unknownIfEmpty(bi.Main.Version)}
	for _, s := range bi.Settings {
		if s.Key == "vcs.revision" {
			out.Revision = unknownIfEmpty(s.Value)
		}
	}
	if out.Revision == "" {
		out.Revision = "unknown"
	}
	return out
}

func unknownBuildInfo() buildInfo {
	return buildInfo{Version: "unknown", Revision: "unknown"}
}

func unknownIfEmpty(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

type sampleSnapshot struct {
	RunID             string           `json:"run_id"`
	SchemaVersion     string           `json:"schema_version"`
	ClassifierVersion string           `json:"classifier_version"`
	MaxObjectSize     int64            `json:"max_object_size"`
	Build             buildInfo        `json:"build"`
	StartedAt         string           `json:"started_at"`
	UpdatedAt         string           `json:"updated_at"`
	IntervalSeconds   int64            `json:"interval_seconds"`
	SnapshotSeq       int64            `json:"snapshot_seq"`
	CountersReset     bool             `json:"counters_reset"`
	Mode              string           `json:"mode"`
	EngineEnabled     bool             `json:"engine_enabled"`
	Requests          map[string]int64 `json:"requests"`
	E002              map[string]any   `json:"e002"`
	E003              map[string]any   `json:"e003"`
	Gaps              map[string]int64 `json:"gaps"`
}

func (s *sampler) snapshot(now time.Time) sampleSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	classifiedTotal := s.cand.responses + s.cand.nonCandidate + s.cand.undecidable
	snap := sampleSnapshot{
		RunID:             s.runID,
		SchemaVersion:     schemaVersion,
		ClassifierVersion: classifierVersion,
		MaxObjectSize:     s.maxObjectSize,
		Build:             s.build,
		StartedAt:         s.startedAt.Format(time.RFC3339),
		UpdatedAt:         now.Format(time.RFC3339),
		IntervalSeconds:   int64(s.interval / time.Second),
		SnapshotSeq:       s.seq,
		Mode:              s.mode,
		EngineEnabled:     s.engineEnabled,
		Requests: map[string]int64{
			"total": s.reqTotal, "errors": s.reqErrors,
			"websocket": s.reqWS, "other_methods": s.reqOther,
		},
		E002: map[string]any{
			"presence": copyCounts(s.e002Presence), "field_lines": copyCounts(s.e002Lines), "length": copyCounts(s.e002Length),
			"tokens": copyCounts(s.e002Tokens), "q": copyCounts(s.e002Q), "syntax": copyCounts(s.e002Syntax),
		},
		E003: map[string]any{
			"responses_200": s.obs.responses, "other_status": copyCounts(s.e003OtherStatus), "paths": copyCounts(s.obs.paths),
			"vary": map[string]any{
				"invalid_name": s.obs.vary.invalid, "name_overflow": s.obs.vary.overflow,
				"star": s.obs.vary.star, "accept_encoding": s.obs.vary.ae, "names": copyCounts(s.obs.vary.names),
			},
			"unique":         map[string]any{"salt_ok": s.saltOK, "per_path": uniqueCounts(s.obs.unique), "overflow_per_path": copyCounts(s.obs.uniqueOver)},
			"request_shapes": copyNested(s.e003Shapes),
			"budget":         map[string]int64{"max_observed": s.obs.budget.maxObserved, "over_budget": s.obs.budget.over, "unknown": s.obs.budget.unknown},
			"candidate": map[string]any{
				"responses":        s.cand.responses,
				"non_candidate":    s.cand.nonCandidate,
				"undecidable":      s.cand.undecidable,
				"classified_total": classifiedTotal,
				"paths":            copyCounts(s.cand.paths),
				"vary": map[string]any{
					"invalid_name": s.cand.vary.invalid, "name_overflow": s.cand.vary.overflow,
					"star": s.cand.vary.star, "accept_encoding": s.cand.vary.ae, "names": copyCounts(s.cand.vary.names),
				},
				"unique":  map[string]any{"salt_ok": s.saltOK, "per_path": uniqueCounts(s.cand.unique), "overflow_per_path": copyCounts(s.cand.uniqueOver)},
				"budget":  map[string]int64{"max_observed": s.cand.budget.maxObserved, "over_budget": s.cand.budget.over, "unknown": s.cand.budget.unknown},
				"reasons": reasonsMap(s.cand.reasons),
			},
		},
		Gaps: map[string]int64{"missing_intervals": s.gaps},
	}
	return snap
}
