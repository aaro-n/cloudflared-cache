package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "docs", "review", "decision-register.md")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("repository root not found")
		}
		dir = parent
	}
}

// baseDocs is a minimal, internally consistent document set.
func baseDocs() *Docs {
	entry := Entry{
		ID:                   "PD-01",
		Title:                "test",
		Types:                []string{"work-item"},
		DecisionStatus:       "n/a",
		EvidenceStatus:       "sufficient",
		ImplementationStatus: "not-started",
		GateLevel:            "none",
		AcceptedConflict:     "none",
	}
	row := entry
	return &Docs{
		Register:      []Entry{entry},
		RegisterTable: []Entry{row},
		Findings:      []string{"F-001"},
	}
}

func hasIssue(issues []Issue, cat, substr string) bool {
	for _, is := range issues {
		if is.Category == cat && strings.Contains(is.Message, substr) {
			return true
		}
	}
	return false
}

func TestRealRepoPasses(t *testing.T) {
	root := repoRoot(t)
	d, err := Load(root)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	for _, is := range Validate(d) {
		t.Errorf("[%s] %s", is.Category, is.Message)
	}

	var out, errb bytes.Buffer
	if code := Run(root, &out, &errb); code != 0 {
		t.Fatalf("Run exit %d\nstdout:\n%s\nstderr:\n%s", code, out.String(), errb.String())
	}
	if !strings.Contains(out.String(), "Result: PASS") {
		t.Fatalf("missing PASS in output:\n%s", out.String())
	}
}

func TestParseBlockSubset(t *testing.T) {
	block := strings.TrimPrefix(`
id: PD-99
types: [decision, requirement-change]
gate: { level: gate-0, reasons: [evidence, decision] }
relations: { depends_on: [E-001], changes: [RCP-09] }
links:
  findings: [F-001]
options:
  - A
  - B
`, "\n")
	m, err := parseBlock(splitLines(block))
	if err != nil {
		t.Fatal(err)
	}
	if got := asString(m["id"]); got != "PD-99" {
		t.Errorf("id = %q", got)
	}
	if got := asStrings(m["types"]); !sameSet(got, []string{"decision", "requirement-change"}) {
		t.Errorf("types = %v", got)
	}
	g, ok := asMap(m["gate"])
	if !ok {
		t.Fatal("gate is not a map")
	}
	if asString(g["level"]) != "gate-0" || !sameSet(asStrings(g["reasons"]), []string{"evidence", "decision"}) {
		t.Errorf("gate = %v", g)
	}
	r, ok := asMap(m["relations"])
	if !ok || !sameSet(asStrings(r["depends_on"]), []string{"E-001"}) {
		t.Errorf("relations = %v", m["relations"])
	}
	l, ok := asMap(m["links"])
	if !ok || !sameSet(asStrings(l["findings"]), []string{"F-001"}) {
		t.Errorf("links = %v", m["links"])
	}
	if got := asStrings(m["options"]); len(got) != 2 || got[0] != "A" || got[1] != "B" {
		t.Errorf("options = %v", got)
	}
}

func TestDuplicateID(t *testing.T) {
	d := baseDocs()
	d.Register = append(d.Register, d.Register[0])
	if !hasIssue(Validate(d), catUnique, "duplicate PD id PD-01") {
		t.Fatal("expected duplicate ID error")
	}
}

func TestInvalidStatus(t *testing.T) {
	d := baseDocs()
	d.Register[0].DecisionStatus = "bogus"
	if !hasIssue(Validate(d), catStatus, "invalid decision_status") {
		t.Fatal("expected invalid status error")
	}
}

func TestIncompatibleTypeStatus(t *testing.T) {
	d := baseDocs()
	d.Register[0].DecisionStatus = "proposed"
	if !hasIssue(Validate(d), catCompat, "is work-item but decision_status") {
		t.Fatal("expected work-item compatibility error")
	}

	d = baseDocs()
	d.Register[0].Types = []string{"requirement-change"}
	d.RegisterTable[0].Types = []string{"requirement-change"}
	if !hasIssue(Validate(d), catCompat, "has no rcp_status") {
		t.Fatal("expected requirement-change rcp_status error")
	}
}

func TestDanglingReference(t *testing.T) {
	d := baseDocs()
	d.Register[0].Links.Findings = []string{"F-999"}
	if !hasIssue(Validate(d), catRefs, "missing F-999") {
		t.Fatal("expected dangling reference error")
	}
}

func TestSupersededWithoutSuccessor(t *testing.T) {
	d := baseDocs()
	d.ADRs = []ADR{{ID: "D1", Status: "Superseded"}}
	if !hasIssue(Validate(d), catADR, "has no successor") {
		t.Fatal("expected missing successor error")
	}

	d = baseDocs()
	d.ADRs = []ADR{{ID: "D1", Status: "Superseded", Successor: "D9"}}
	if !hasIssue(Validate(d), catADR, "superseded by missing D9") {
		t.Fatal("expected missing successor target error")
	}
}

func TestVerifiedWithoutEvidence(t *testing.T) {
	d := baseDocs()
	d.Register[0].ImplementationStatus = "verified"
	if !hasIssue(Validate(d), catVerify, "verified but links no evidence") {
		t.Fatal("expected verified-without-evidence error")
	}
}

func TestPendingViewMismatch(t *testing.T) {
	d := baseDocs()
	d.PendingView = []string{"PD-01"}
	if !hasIssue(Validate(d), catView, "not an open decision") {
		t.Fatal("expected non-open view row error")
	}

	d = baseDocs()
	dec := Entry{
		ID:                   "PD-02",
		Types:                []string{"decision"},
		DecisionStatus:       "proposed",
		EvidenceStatus:       "sufficient",
		ImplementationStatus: "n/a",
		GateLevel:            "none",
		AcceptedConflict:     "none",
	}
	d.Register = append(d.Register, dec)
	d.RegisterTable = append(d.RegisterTable, dec)
	d.PendingHasCount = true
	d.PendingHeadingCount = 0
	issues := Validate(d)
	if !hasIssue(issues, catView, "missing open decision PD-02") {
		t.Fatal("expected missing open decision error")
	}
	if !hasIssue(issues, catView, "heading says 0 open decisions") {
		t.Fatal("expected heading count error")
	}
}

func TestSummaryTableMismatch(t *testing.T) {
	d := baseDocs()
	d.RegisterTable[0].DecisionStatus = "proposed"
	if !hasIssue(Validate(d), catSummary, "summary decision_status") {
		t.Fatal("expected summary mismatch error")
	}
}

func TestRCPAcceptedNeedsApproval(t *testing.T) {
	d := baseDocs()
	d.RCPs = []Entry{{ID: "RCP-01", RCPStatus: "accepted", Kind: "substantive"}}
	if !hasIssue(Validate(d), catRCP, "accepted without approver") {
		t.Fatal("expected RCP approval error")
	}
}

func TestGateBlockedImplemented(t *testing.T) {
	d := baseDocs()
	d.Register[0].EvidenceStatus = "needed"
	d.Register[0].ImplementationStatus = "implemented"
	d.Register[0].GateLevel = "gate-0"
	d.Register[0].GateReasons = []string{"evidence"}
	d.RegisterTable[0] = d.Register[0]
	if !hasIssue(Validate(d), catGate, "gate-0 blocked but implementation_status=implemented") {
		t.Fatal("expected gate constraint error")
	}

	// Resolved evidence clears the constraint.
	d.Register[0].EvidenceStatus = "sufficient"
	d.RegisterTable[0] = d.Register[0]
	if hasIssue(Validate(d), catGate, "gate-0 blocked") {
		t.Fatal("unexpected gate error when evidence is sufficient")
	}
}

func TestEvidenceGapAcceptance(t *testing.T) {
	set := func(d *Docs, gap *EvidenceGapAcceptance) {
		d.Register[0].Types = []string{"decision"}
		d.Register[0].DecisionStatus = "accepted"
		d.Register[0].EvidenceStatus = "needed"
		d.Register[0].ImplementationStatus = "n/a"
		d.Register[0].GateLevel = "gate-0"
		d.Register[0].GateReasons = []string{"evidence"}
		d.Register[0].Approver = "maintainer"
		d.Register[0].ApprovalDate = "2026-12-09"
		d.Register[0].Links = Links{ADR: []string{"D42"}, Findings: []string{"F-001"}}
		d.Register[0].EvidenceGap = gap
		d.RegisterTable[0] = d.Register[0]
	}

	// No gap record: rule 5 still blocks accepted + needed.
	d := baseDocs()
	set(d, nil)
	if !hasIssue(Validate(d), catGate, "accepted while evidence_status=needed") {
		t.Fatal("expected accepted+needed to be blocked without gap acceptance")
	}

	// Partial record: still blocked.
	d = baseDocs()
	set(d, &EvidenceGapAcceptance{Approver: "maintainer"})
	if !hasIssue(Validate(d), catGate, "incomplete evidence_gap_acceptance") {
		t.Fatal("expected incomplete gap acceptance to be rejected")
	}
	if !hasIssue(Validate(d), catGate, "accepted while evidence_status=needed") {
		t.Fatal("expected rule 5 to still block a partial gap record")
	}

	// Whitespace-only fields do not count as complete.
	d = baseDocs()
	set(d, &EvidenceGapAcceptance{
		Approver:     "maintainer",
		ApprovalDate: "2026-12-09",
		Reason:       "   ",
		ResidualRisk: "lower hit rate only",
	})
	if !hasIssue(Validate(d), catGate, "incomplete evidence_gap_acceptance") {
		t.Fatal("expected whitespace-only field to be rejected")
	}

	// Complete record: rule 5 and the gate-0 evidence reason are both resolved.
	d = baseDocs()
	set(d, &EvidenceGapAcceptance{
		Approver:     "maintainer",
		ApprovalDate: "2026-12-09",
		Reason:       "real traffic sampling unavailable",
		ResidualRisk: "lower hit rate only",
	})
	issues := Validate(d)
	if hasIssue(issues, catGate, "accepted while evidence_status=needed") {
		t.Fatal("unexpected rule 5 error with complete gap acceptance")
	}
	if hasIssue(issues, catGate, "gate-0 blocked") {
		t.Fatal("unexpected gate error with complete gap acceptance")
	}
	if hasIssue(issues, catGate, "incomplete evidence_gap_acceptance") {
		t.Fatal("unexpected incomplete-record error with complete gap acceptance")
	}

	// The exception applies only to accepted decisions: a proposed entry with a
	// complete record cannot use it to unblock implementation.
	d = baseDocs()
	set(d, &EvidenceGapAcceptance{
		Approver:     "maintainer",
		ApprovalDate: "2026-12-09",
		Reason:       "real traffic sampling unavailable",
		ResidualRisk: "lower hit rate only",
	})
	d.Register[0].DecisionStatus = "proposed"
	d.Register[0].ImplementationStatus = "implemented"
	d.RegisterTable[0] = d.Register[0]
	if !hasIssue(Validate(d), catGate, "gate-0 blocked but implementation_status=implemented") {
		t.Fatal("expected proposed entry with gap record to remain gate-0 blocked")
	}

	// A complete record with a non-needed evidence status is rejected.
	d = baseDocs()
	set(d, &EvidenceGapAcceptance{
		Approver:     "maintainer",
		ApprovalDate: "2026-12-09",
		Reason:       "real traffic sampling unavailable",
		ResidualRisk: "lower hit rate only",
	})
	d.Register[0].EvidenceStatus = "sufficient"
	d.RegisterTable[0] = d.Register[0]
	if !hasIssue(Validate(d), catGate, "not applicable") {
		t.Fatal("expected complete gap record with sufficient evidence to be rejected")
	}

	// Gate level none: the record is not applicable.
	d = baseDocs()
	set(d, &EvidenceGapAcceptance{
		Approver:     "maintainer",
		ApprovalDate: "2026-12-09",
		Reason:       "real traffic sampling unavailable",
		ResidualRisk: "lower hit rate only",
	})
	d.Register[0].GateLevel = "none"
	d.Register[0].GateReasons = []string{"decision"}
	d.RegisterTable[0] = d.Register[0]
	if !hasIssue(Validate(d), catGate, "not applicable") {
		t.Fatal("expected gate level none to reject the gap record")
	}

	// gate-0 without the evidence reason: the record is not applicable.
	d = baseDocs()
	set(d, &EvidenceGapAcceptance{
		Approver:     "maintainer",
		ApprovalDate: "2026-12-09",
		Reason:       "real traffic sampling unavailable",
		ResidualRisk: "lower hit rate only",
	})
	d.Register[0].GateReasons = []string{"decision"}
	d.RegisterTable[0] = d.Register[0]
	if !hasIssue(Validate(d), catGate, "not applicable") {
		t.Fatal("expected gate-0 without evidence reason to reject the gap record")
	}
}

func TestParseEvidenceGapAcceptance(t *testing.T) {
	valid := "```yaml\nid: PD-99\ntypes: [decision]\ndecision_status: accepted\nevidence_status: needed\n" +
		"gate: { level: gate-0, reasons: [evidence] }\n" +
		"evidence_gap_acceptance:\n" +
		"  approver: maintainer\n" +
		"  approval_date: 2026-12-09\n" +
		"  reason: no real traffic sample\n" +
		"  residual_risk: lower hit rate only\n" +
		"```\n"
	entries, err := parseEntryBlocks("test.md", valid)
	if err != nil {
		t.Fatalf("parse valid: %v", err)
	}
	if len(entries) != 1 || entries[0].EvidenceGap == nil || entries[0].EvidenceGapInvalid != "" {
		t.Fatalf("valid block parsed as %+v", entries)
	}
	if got := entries[0].EvidenceGap.Approver; got != "maintainer" {
		t.Fatalf("approver = %q", got)
	}

	cases := []struct {
		name string
		body string
		want string
	}{
		{"not a mapping", "evidence_gap_acceptance: yes\n", "must be a mapping"},
		{"non-string field", "evidence_gap_acceptance:\n  approver: [x]\n  approval_date: 2026-12-09\n  reason: r\n  residual_risk: k\n", "must be a string"},
		{"missing field", "evidence_gap_acceptance:\n  approver: maintainer\n  approval_date: 2026-12-09\n  reason: r\n", "missing field"},
		{"unknown field", "evidence_gap_acceptance:\n  approver: maintainer\n  approval_date: 2026-12-09\n  reason: r\n  residual_risk: k\n  owner: x\n", "unknown field"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := "```yaml\nid: PD-99\ntypes: [decision]\n" + tc.body + "```\n"
			entries, err := parseEntryBlocks("test.md", text)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if len(entries) != 1 {
				t.Fatalf("entries = %d", len(entries))
			}
			if !strings.Contains(entries[0].EvidenceGapInvalid, tc.want) {
				t.Fatalf("invalid = %q, want contains %q", entries[0].EvidenceGapInvalid, tc.want)
			}
		})
	}
}

func TestEvidenceGapYAMLValidateEndToEnd(t *testing.T) {
	root := repoRoot(t)
	base, err := Load(root)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	text := "```yaml\nid: PD-99\ntitle: end-to-end gap\ntypes: [decision]\n" +
		"decision_status: accepted\nevidence_status: needed\nimplementation_status: n/a\n" +
		"accepted_conflict: none\napprover: maintainer\napproval_date: 2026-12-09\n" +
		"gate: { level: gate-0, reasons: [evidence] }\n" +
		"links:\n  findings: [F-001]\n  adr: [D42]\n" +
		"evidence_gap_acceptance:\n" +
		"  approver: maintainer\n" +
		"  approval_date: 2026-12-09\n" +
		"  reason: no real traffic sample\n" +
		"  residual_risk: lower hit rate only\n" +
		"```\n"
	entries, err := parseEntryBlocks("test.md", text)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d", len(entries))
	}
	base.Register = entries
	base.RegisterTable = entries
	if hasIssue(Validate(base), catGate, "PD-99") {
		t.Fatalf("valid YAML should not produce a gate error: %+v", Validate(base))
	}

	// Same parsed record with a non-applicable gate must fail.
	entries[0].GateLevel = "none"
	base.Register = entries
	base.RegisterTable = entries
	if !hasIssue(Validate(base), catGate, "not applicable") {
		t.Fatal("expected parsed record with gate level none to be rejected")
	}
}

func TestDoesNotModifyInputs(t *testing.T) {
	root := repoRoot(t)
	files := []string{
		"docs/review/decision-register.md",
		"docs/review/evidence.md",
		"docs/review/assumptions.md",
		"docs/review/requirement-changes.md",
		"docs/review/pending-decisions.md",
		"docs/review/findings.md",
		"docs/review/implementation-order.md",
		"docs/decisions.md",
		"docs/requirements.md",
	}
	before := hashFiles(t, root, files)
	var out, errb bytes.Buffer
	_ = Run(root, &out, &errb)
	after := hashFiles(t, root, files)
	for _, f := range files {
		if before[f] != after[f] {
			t.Errorf("%s changed during validation", f)
		}
	}
}

func hashFiles(t *testing.T, root string, files []string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		sum := sha256.Sum256(b)
		out[f] = fmt.Sprintf("%x", sum)
	}
	return out
}
