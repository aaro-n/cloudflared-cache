package cache

import (
	"encoding/json"
	"net/http"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

func nestedMap(t *testing.T, parent map[string]any, key string) map[string]any {
	t.Helper()
	m, ok := parent[key].(map[string]any)
	if !ok {
		t.Fatalf("%s = %T, want map", key, parent[key])
	}
	return m
}

func TestSamplerCandidateDoubleCounting(t *testing.T) {
	s := testSampler(sampleModeE003)

	candidate := sampleResponse()
	nonCandidate := sampleResponse()
	nonCandidate.Header.Set("Set-Cookie", "a=b")
	undecidable := sampleResponse()
	undecidable.TransferEncoding = []string{"chunked"}

	responses := []*http.Response{candidate, nonCandidate, undecidable}
	for i, resp := range responses {
		path := "/assets/" + string(rune('a'+i)) + ".js"
		s.recordResponse(s.buildRequestView(sampleRequest(path)), resp)
	}

	snap := s.snapshot(time.Now())
	if got := snapshotInt(snap.E003, "responses_200"); got != 3 {
		t.Fatalf("observation responses_200 = %d, want 3", got)
	}
	cand := e003Map(t, snap, "candidate")
	if got := snapshotInt(cand, "responses"); got != 1 {
		t.Fatalf("candidate responses = %d, want 1", got)
	}
	if got := snapshotInt(cand, "non_candidate"); got != 1 {
		t.Fatalf("candidate non_candidate = %d, want 1", got)
	}
	if got := snapshotInt(cand, "undecidable"); got != 1 {
		t.Fatalf("candidate undecidable = %d, want 1", got)
	}
	if got := snapshotInt(cand, "classified_total"); got != 3 {
		t.Fatalf("classified_total = %d, want 3 (must equal observation responses)", got)
	}
}

func TestSamplerCandidateUniqueSeparated(t *testing.T) {
	s := testSampler(sampleModeE003)

	candidate := sampleResponse()
	nonCandidate := sampleResponse()
	nonCandidate.Header.Set("Set-Cookie", "a=b")
	s.recordResponse(s.buildRequestView(sampleRequest("/assets/cand.js")), candidate)
	s.recordResponse(s.buildRequestView(sampleRequest("/assets/noncand.js")), nonCandidate)

	snap := s.snapshot(time.Now())
	obsUnique := e003Map(t, snap, "unique")
	if got := countsOf(obsUnique["per_path"])["/assets"]; got != 2 {
		t.Fatalf("observation unique = %d, want 2", got)
	}
	cand := e003Map(t, snap, "candidate")
	candUnique := nestedMap(t, cand, "unique")
	if got := countsOf(candUnique["per_path"])["/assets"]; got != 1 {
		t.Fatalf("candidate unique = %d, want 1", got)
	}
}

func TestSamplerBodyNilIsDiagnostic(t *testing.T) {
	s := testSampler(sampleModeE003)
	resp := sampleResponse()
	resp.Body = nil
	s.recordResponse(s.buildRequestView(sampleRequest("/assets/a.js")), resp)

	snap := s.snapshot(time.Now())
	if got := snapshotInt(snap.E003, "responses_200"); got != 1 {
		t.Fatalf("observation responses_200 = %d, want 1", got)
	}
	if got := countsOf(e003Map(t, snap, "other_status"))["body_nil"]; got != 1 {
		t.Fatalf("body_nil diagnostic = %d, want 1", got)
	}
	cand := e003Map(t, snap, "candidate")
	if got := snapshotInt(cand, "responses"); got != 1 {
		t.Fatalf("candidate responses = %d, want 1 (nil Body must not exclude)", got)
	}
	if got := countsOf(cand["reasons"])["body_nil"]; got != 1 {
		t.Fatalf("candidate reason body_nil = %d, want 1", got)
	}
}

func TestSnapshotCompatibilityFields(t *testing.T) {
	s := testSampler(sampleModeE003)
	s.maxObjectSize = 12345
	snap := s.snapshot(time.Now())

	if snap.SchemaVersion != schemaVersion {
		t.Fatalf("schema_version = %q, want %q", snap.SchemaVersion, schemaVersion)
	}
	if snap.ClassifierVersion != classifierVersion {
		t.Fatalf("classifier_version = %q, want %q", snap.ClassifierVersion, classifierVersion)
	}
	if snap.MaxObjectSize != 12345 {
		t.Fatalf("max_object_size = %d, want 12345", snap.MaxObjectSize)
	}
	if snap.Build.Version == "" || snap.Build.Revision == "" {
		t.Fatalf("build info must be explicit, got %+v", snap.Build)
	}
}

func TestCandidateVaryIsolatedFromObservation(t *testing.T) {
	s := testSampler(sampleModeE003)

	cand := sampleResponse("X-Candidate")
	s.recordResponse(s.buildRequestView(sampleRequest("/assets/a.js")), cand)

	nonCand := sampleResponse("X-NonCandidate")
	nonCand.Header.Set("Set-Cookie", "a=b")
	s.recordResponse(s.buildRequestView(sampleRequest("/assets/b.js")), nonCand)

	snap := s.snapshot(time.Now())
	obsVary := e003Map(t, snap, "vary")
	obsNames := countsOf(obsVary["names"])
	if obsNames["x-candidate"] != 1 || obsNames["x-noncandidate"] != 1 {
		t.Fatalf("observation vary names = %v, want both", obsNames)
	}

	candVary := nestedMap(t, e003Map(t, snap, "candidate"), "vary")
	candNames := countsOf(candVary["names"])
	if candNames["x-candidate"] != 1 {
		t.Fatalf("candidate vary names = %v, want x-candidate=1", candNames)
	}
	if candNames["x-noncandidate"] != 0 {
		t.Fatalf("candidate vary names leaked non-candidate: %v", candNames)
	}
}

func TestCandidateBudgetOverDiagnosticIndependent(t *testing.T) {
	s := testSampler(sampleModeE003)
	req := sampleRequest("/assets/a.js")
	req.Header.Set("X-Big", strings.Repeat("a", maxVariantSize+1))
	s.recordResponse(s.buildRequestView(req), sampleResponse("X-Big"))

	snap := s.snapshot(time.Now())

	// IA-02: the 8 KiB budget keeps its own diagnostic in the observation
	// universe instead of only surfacing through the final three-state.
	if got := snapshotInt(e003Map(t, snap, "budget"), "over_budget"); got != 1 {
		t.Fatalf("observation budget over = %d, want 1", got)
	}

	cand := e003Map(t, snap, "candidate")
	if got := snapshotInt(cand, "non_candidate"); got != 1 {
		t.Fatalf("non_candidate = %d, want 1 (budget over excludes)", got)
	}
	if got := countsOf(cand["reasons"])["budget_over"]; got != 1 {
		t.Fatalf("candidate reason budget_over = %d, want 1", got)
	}
	// Candidate budget stats accumulate only final candidates, so an
	// over-budget response must not leak into the candidate subset.
	if got := countsOf(cand["budget"])["over_budget"]; got != 0 {
		t.Fatalf("candidate budget over = %d, want 0", got)
	}
	if got := snapshotInt(cand, "classified_total"); got != 1 {
		t.Fatalf("classified_total = %d, want 1", got)
	}
}

func TestCandidateReasonsCountedIndependently(t *testing.T) {
	s := testSampler(sampleModeE003)
	resp := sampleResponse()
	resp.Header.Set("Set-Cookie", "a=b")
	resp.ContentLength = -1
	s.recordResponse(s.buildRequestView(sampleRequest("/assets/a.js")), resp)

	snap := s.snapshot(time.Now())
	cand := e003Map(t, snap, "candidate")
	reasons := countsOf(cand["reasons"])
	if reasons["set_cookie"] != 1 || reasons["content_length_unknown"] != 1 {
		t.Fatalf("reasons = %v, want set_cookie=1 content_length_unknown=1", reasons)
	}
	if got := snapshotInt(cand, "non_candidate"); got != 1 {
		t.Fatalf("non_candidate = %d, want 1", got)
	}
	if got := snapshotInt(cand, "undecidable"); got != 0 {
		t.Fatalf("undecidable = %d, want 0 (definite exclusion wins)", got)
	}
}

const testBuildRevision40 = "0123456789abcdef0123456789abcdef01234567"
const testBuildRevision64 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func resolveBuildInfoWith(t *testing.T, injectedVersion, injectedRevision string, bi *debug.BuildInfo, ok bool) buildInfo {
	t.Helper()
	return resolveBuildInfo(injectedVersion, injectedRevision, func() (*debug.BuildInfo, bool) {
		return bi, ok
	})
}

func TestResolveBuildInfoValidInjection(t *testing.T) {
	cases := []struct {
		name string
		ver  string
		rev  string
	}{
		{"tag-and-40", "2026.12.0", testBuildRevision40},
		{"semver-plus-and-64", "2026.12.0-cache.1+cf.735442ba3f83", testBuildRevision64},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveBuildInfoWith(t, tc.ver, tc.rev, nil, false)
			want := buildInfo{Version: tc.ver, Revision: tc.rev}
			if got != want {
				t.Fatalf("resolveBuildInfo = %+v, want %+v", got, want)
			}
		})
	}
}

func TestResolveBuildInfoUninjectedFallback(t *testing.T) {
	bi := &debug.BuildInfo{
		Main: debug.Module{Version: "(devel)"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "abcdef0123456789abcdef0123456789abcdef01"},
		},
	}
	cases := []struct {
		name string
		ver  string
		rev  string
	}{
		{"default-unknown", "unknown", "unknown"},
		{"empty", "", ""},
		{"whitespace", " \t\r\n\v\f", "\t "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveBuildInfoWith(t, tc.ver, tc.rev, bi, true)
			want := buildInfo{
				Version:  "(devel)",
				Revision: "abcdef0123456789abcdef0123456789abcdef01",
			}
			if got != want {
				t.Fatalf("resolveBuildInfo = %+v, want fallback %+v", got, want)
			}
		})
	}
}

func TestResolveBuildInfoFallbackUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name string
		bi   *debug.BuildInfo
		ok   bool
	}{
		{"not-ok", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, false},
		{"nil", nil, true},
		{"empty-main-and-no-vcs", &debug.BuildInfo{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveBuildInfoWith(t, "unknown", "unknown", tc.bi, tc.ok)
			want := buildInfo{Version: "unknown", Revision: "unknown"}
			if got != want {
				t.Fatalf("resolveBuildInfo = %+v, want %+v", got, want)
			}
		})
	}
}

func TestResolveBuildInfoPartialInjectionFailsClosed(t *testing.T) {
	cases := []struct {
		name string
		ver  string
		rev  string
	}{
		{"only-version", "2026.12.0", "unknown"},
		{"only-revision", "unknown", testBuildRevision40},
		{"version-empty", "", testBuildRevision40},
		{"revision-empty", "2026.12.0", ""},
		{"version-whitespace", "   ", testBuildRevision40},
		{"revision-whitespace", "2026.12.0", " \t"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveBuildInfoWith(t, tc.ver, tc.rev, nil, false)
			want := buildInfo{Version: "unknown", Revision: "unknown"}
			if got != want {
				t.Fatalf("resolveBuildInfo = %+v, want fail-closed %+v", got, want)
			}
		})
	}
}

func TestResolveBuildInfoInvalidInjectionFailsClosed(t *testing.T) {
	invalidVersions := []string{
		" unknown",
		"unknown",
		"UNKNOWN",
		"DEV",
		"dev",
		"(devel)",
		"2026.12.0 ",
		"2026.12.0\t",
		"2026/12/0",
		"2026.12.0\x00",
		"a" + strings.Repeat("b", 64),
		"-2026.12.0",
		"2026.12.0\n",
		"2026.12.0,1",
	}
	for _, ver := range invalidVersions {
		t.Run("version-"+ver, func(t *testing.T) {
			got := resolveBuildInfoWith(t, ver, testBuildRevision40, nil, false)
			want := buildInfo{Version: "unknown", Revision: "unknown"}
			if got != want {
				t.Fatalf("resolveBuildInfo(ver=%q) = %+v, want %+v", ver, got, want)
			}
		})
	}

	invalidRevisions := []string{
		"",
		"unknown",
		"UNKNOWN",
		" ",
		strings.ToUpper(testBuildRevision40),
		testBuildRevision40[:39],
		testBuildRevision40 + "0",
		strings.Repeat("g", 40),
		" " + testBuildRevision40,
		testBuildRevision40 + " ",
		strings.Repeat("a", 39),
		strings.Repeat("a", 41),
		strings.Repeat("a", 63),
		strings.Repeat("a", 65),
	}
	for _, rev := range invalidRevisions {
		t.Run("revision-"+rev, func(t *testing.T) {
			got := resolveBuildInfoWith(t, "2026.12.0", rev, nil, false)
			want := buildInfo{Version: "unknown", Revision: "unknown"}
			if got != want {
				t.Fatalf("resolveBuildInfo(rev=%q) = %+v, want %+v", rev, got, want)
			}
		})
	}
}

func TestResolveBuildInfoFallbackVersionRules(t *testing.T) {
	t.Run("missing-version-with-vcs", func(t *testing.T) {
		bi := &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abc"}}}
		got := resolveBuildInfoWith(t, "unknown", "unknown", bi, true)
		want := buildInfo{Version: "unknown", Revision: "abc"}
		if got != want {
			t.Fatalf("resolveBuildInfo = %+v, want %+v", got, want)
		}
	})
	t.Run("version-without-vcs", func(t *testing.T) {
		bi := &debug.BuildInfo{Main: debug.Module{Version: "v1.0.0"}}
		got := resolveBuildInfoWith(t, "unknown", "unknown", bi, true)
		want := buildInfo{Version: "v1.0.0", Revision: "unknown"}
		if got != want {
			t.Fatalf("resolveBuildInfo = %+v, want %+v", got, want)
		}
	})
}

func TestBuildInfoNowUsesInjectedPackageVars(t *testing.T) {
	oldVersion, oldRevision := buildVersion, buildRevision
	t.Cleanup(func() {
		buildVersion, buildRevision = oldVersion, oldRevision
	})
	buildVersion = "2026.12.0"
	buildRevision = testBuildRevision40

	got := buildInfoNow()
	want := buildInfo{Version: "2026.12.0", Revision: testBuildRevision40}
	if got != want {
		t.Fatalf("buildInfoNow = %+v, want %+v", got, want)
	}
}

func TestBuildInfoSnapshotSerialization(t *testing.T) {
	snap := sampleSnapshot{
		RunID:         "run-1",
		SchemaVersion: schemaVersion,
		Build:         buildInfo{Version: "2026.12.0", Revision: testBuildRevision40},
		Requests:      map[string]int64{},
		E002:          map[string]any{},
		E003:          map[string]any{},
		Gaps:          map[string]int64{},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	wantBuild := `"build":{"version":"2026.12.0","revision":"` + testBuildRevision40 + `"}`
	if !strings.Contains(string(raw), wantBuild) {
		t.Fatalf("snapshot json = %s, want build fragment %s", raw, wantBuild)
	}

	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	var buildMap map[string]string
	if err := json.Unmarshal(decoded["build"], &buildMap); err != nil {
		t.Fatalf("unmarshal build: %v", err)
	}
	if len(buildMap) != 2 || buildMap["version"] != "2026.12.0" || buildMap["revision"] != testBuildRevision40 {
		t.Fatalf("build json = %v, want only version/revision", buildMap)
	}

	var roundTrip sampleSnapshot
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if roundTrip.Build != snap.Build {
		t.Fatalf("round-trip build = %+v, want %+v", roundTrip.Build, snap.Build)
	}
}
