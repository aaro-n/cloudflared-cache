package cache

import (
	"net/http"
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
