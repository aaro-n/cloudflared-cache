package main

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	catUnique  = "Unique IDs"
	catStatus  = "Status enums"
	catCompat  = "Type/status compatibility"
	catRefs    = "Broken references"
	catADR     = "ADR supersession"
	catVerify  = "Verified evidence"
	catGate    = "Gate constraints"
	catView    = "Pending decisions view"
	catSummary = "Register summary table"
	catRCP     = "RCP approvals"
)

// categories is the fixed report order.
var categories = []string{
	catUnique, catStatus, catCompat, catRefs, catADR,
	catVerify, catGate, catView, catSummary, catRCP,
}

var (
	decisionStatuses     = []string{"draft", "proposed", "pending-evidence", "accepted", "rejected", "deferred", "superseded", "n/a"}
	evidenceStatuses     = []string{"not-required", "needed", "in-progress", "sufficient", "n/a"}
	implStatuses         = []string{"n/a", "not-started", "in-progress", "implemented", "verified", "released"}
	rcpStatuses          = []string{"draft", "proposed", "accepted", "rejected", "deferred", "superseded"}
	conflictValues       = []string{"none", "new-adr", "requirement-change", "potential-supersede"}
	gateLevels           = []string{"gate-0", "gate-1", "none"}
	gateReasonValues     = []string{"decision", "requirement-change", "evidence", "correction", "potential-supersede"}
	typeValues           = []string{"decision", "requirement-change", "test-change", "work-item", "evidence", "assumption", "finding", "adr"}
	evidenceObjStatuses  = []string{"planned", "running", "completed", "invalid"}
	assumptionStatuses   = []string{"unverified", "validated", "refuted", "retired"}
	kindValues           = []string{"substantive", "editorial"}
	adrBaseRe            = regexp.MustCompile(`^D\d+`)
	blockingImplStatuses = map[string]bool{"in-progress": true, "implemented": true, "verified": true, "released": true}
)

// Validate runs every check and returns the findings.
func Validate(d *Docs) []Issue {
	var issues []Issue
	add := func(cat, format string, args ...any) {
		issues = append(issues, Issue{Category: cat, Level: "ERROR", Message: fmt.Sprintf(format, args...)})
	}

	// Build lookup sets.
	pdSet := map[string]bool{}
	for _, e := range d.Register {
		pdSet[e.ID] = true
	}
	eSet := entrySet(d.Evidence)
	aSet := entrySet(d.Assumptions)
	rcpSet := entrySet(d.RCPs)
	rcpStatus := map[string]string{}
	for _, e := range d.RCPs {
		rcpStatus[e.ID] = e.RCPStatus
	}
	fSet := stringSet(d.Findings)
	tSet := stringSet(d.Tasks)
	reqSet := stringSet(d.Requirements)
	adrSet := map[string]ADR{}
	for _, a := range d.ADRs {
		if _, ok := adrSet[a.ID]; !ok {
			adrSet[a.ID] = a
		}
	}

	adrExists := func(id string) bool {
		if _, ok := adrSet[id]; ok {
			return true
		}
		_, ok := adrSet[adrBaseRe.FindString(id)]
		return ok
	}
	inPD := func(id string) bool { return pdSet[id] }
	inE := func(id string) bool { return eSet[id] }
	inA := func(id string) bool { return aSet[id] }
	inRCP := func(id string) bool { return rcpSet[id] }
	inF := func(id string) bool { return fSet[id] }
	inT := func(id string) bool { return tSet[id] }
	inReq := func(id string) bool { return reqSet[id] }
	inPDEorRCP := func(id string) bool { return pdSet[id] || eSet[id] || rcpSet[id] }
	inInforms := func(id string) bool { return pdSet[id] || eSet[id] || rcpSet[id] || adrExists(id) }
	inFOrADR := func(id string) bool { return fSet[id] || adrExists(id) }
	inDOrPD := func(id string) bool { return adrExists(id) || pdSet[id] }

	// 1. Unique IDs.
	checkEntryIDs(add, "PD", d.Register)
	checkEntryIDs(add, "E", d.Evidence)
	checkEntryIDs(add, "A", d.Assumptions)
	checkEntryIDs(add, "RCP", d.RCPs)
	checkStringIDs(add, "F", d.Findings)
	checkStringIDs(add, "T", d.Tasks)
	checkStringIDs(add, "D", adrIDs(d.ADRs))

	// 2. Status enums.
	for _, e := range d.Register {
		checkEnums(add, e)
	}
	for _, e := range d.Evidence {
		checkEnums(add, e)
		if !in(evidenceObjStatuses, e.ObjStatus) {
			add(catStatus, "%s has invalid evidence status %q", e.ID, e.ObjStatus)
		}
	}
	for _, e := range d.Assumptions {
		checkEnums(add, e)
		if !in(assumptionStatuses, e.ObjStatus) {
			add(catStatus, "%s has invalid assumption status %q", e.ID, e.ObjStatus)
		}
	}
	for _, e := range d.RCPs {
		checkEnums(add, e)
		if !in(rcpStatuses, e.RCPStatus) {
			add(catStatus, "%s has invalid rcp_status %q", e.ID, e.RCPStatus)
		}
		if e.Kind != "" && !in(kindValues, e.Kind) {
			add(catStatus, "%s has invalid kind %q", e.ID, e.Kind)
		}
	}

	// 3. Type/status compatibility (register only).
	for _, e := range d.Register {
		if len(e.Types) == 0 {
			add(catCompat, "%s has no types", e.ID)
			continue
		}
		for _, t := range e.Types {
			if !in(typeValues, t) {
				add(catStatus, "%s has unknown type %q", e.ID, t)
			}
		}
		isDecision := hasType(e, "decision")
		isRCP := hasType(e, "requirement-change")
		isWork := hasType(e, "work-item")
		if isDecision && e.AcceptedConflict == "" {
			add(catCompat, "%s is decision but has no accepted_conflict", e.ID)
		}
		switch {
		case isWork && e.DecisionStatus != "n/a":
			add(catCompat, "%s is work-item but decision_status=%q (want n/a)", e.ID, e.DecisionStatus)
		case isDecision && (e.DecisionStatus == "n/a" || e.DecisionStatus == ""):
			add(catCompat, "%s is decision but decision_status=%q", e.ID, e.DecisionStatus)
		case isRCP && !isDecision:
			if e.DecisionStatus != "n/a" {
				add(catCompat, "%s is requirement-change but decision_status=%q (want n/a)", e.ID, e.DecisionStatus)
			}
			if e.RCPStatus == "" {
				add(catCompat, "%s is requirement-change but has no rcp_status", e.ID)
			}
		case isRCP && isDecision:
			if len(e.Links.RCP) == 0 && len(e.Relations.Changes) == 0 {
				add(catCompat, "%s is decision+requirement-change but links no RCP", e.ID)
			}
		}
	}

	// 4. Broken references.
	for _, e := range d.Register {
		checkRefs(add, e, inF, adrExists, inE, inA, inRCP, inT, inReq, inPDEorRCP, inFOrADR, inDOrPD, inPD)
		for _, id := range e.Informs {
			checkRef(add, e.ID, "informs", id, inInforms)
		}
	}
	for _, e := range d.Evidence {
		for _, id := range e.Informs {
			checkRef(add, e.ID, "informs", id, inInforms)
		}
		for _, id := range e.Relations.Validates {
			checkRef(add, e.ID, "relations.validates", id, inA)
		}
		for _, id := range e.Relations.ValidatedBy {
			checkRef(add, e.ID, "relations.validated_by", id, inE)
		}
		for _, id := range e.Relations.DependsOn {
			checkRef(add, e.ID, "relations.depends_on", id, inPDEorRCP)
		}
		for _, id := range e.Links.Findings {
			checkRef(add, e.ID, "links.findings", id, inF)
		}
		for _, id := range e.Links.ADR {
			checkRef(add, e.ID, "links.adr", id, adrExists)
		}
	}
	for _, e := range d.Assumptions {
		for _, id := range e.Relations.ValidatedBy {
			checkRef(add, e.ID, "validated_by", id, inE)
		}
		for _, id := range e.Relations.Validates {
			checkRef(add, e.ID, "relations.validates", id, inA)
		}
		for _, id := range e.Informs {
			checkRef(add, e.ID, "informs", id, inInforms)
		}
	}
	for _, e := range d.RCPs {
		for _, id := range e.OwnerDecisions {
			checkRef(add, e.ID, "owner_decision", id, inPD)
		}
		for _, id := range e.Relations.DependsOn {
			checkRef(add, e.ID, "relations.depends_on", id, inPDEorRCP)
		}
		for _, target := range e.Targets {
			for _, tok := range reqRe.FindAllString(target, -1) {
				checkRef(add, e.ID, "targets", tok, inReq)
			}
		}
	}

	// 5. ADR supersession and accepted immutability.
	for _, a := range d.ADRs {
		if a.Status != "Superseded" {
			continue
		}
		if a.Successor == "" {
			add(catADR, "%s is Superseded but has no successor", a.ID)
			continue
		}
		succ, ok := adrSet[a.Successor]
		if !ok {
			add(catADR, "%s superseded by missing %s", a.ID, a.Successor)
			continue
		}
		if succ.Status == "Superseded" {
			add(catADR, "%s superseded by %s, which is itself Superseded", a.ID, a.Successor)
		}
	}
	for _, e := range d.Register {
		if e.DecisionStatus != "accepted" {
			continue
		}
		if e.Approver == "" || e.ApprovalDate == "" {
			add(catADR, "%s accepted without approver/approval_date", e.ID)
		}
		if len(e.Links.ADR) == 0 {
			add(catADR, "%s accepted without links.adr", e.ID)
		}
		for _, id := range e.Links.ADR {
			if a, ok := adrSet[adrBaseRe.FindString(id)]; ok && a.Status == "Superseded" {
				add(catADR, "%s accepted against superseded ADR %s", e.ID, id)
			}
		}
		if (e.AcceptedConflict == "new-adr" || e.AcceptedConflict == "potential-supersede") && len(e.Relations.Supersedes) == 0 {
			add(catADR, "%s accepted with accepted_conflict=%s but no supersedes", e.ID, e.AcceptedConflict)
		}
	}

	// 6. verified requires a verification record.
	for _, group := range [][]Entry{d.Register, d.Evidence, d.Assumptions, d.RCPs} {
		for _, e := range group {
			if e.ImplementationStatus == "verified" && len(e.Links.Evidence) == 0 && len(e.Links.Tasks) == 0 {
				add(catVerify, "%s is verified but links no evidence or task", e.ID)
			}
		}
	}

	// 7. Gate constraints.
	rcpAcceptedFor := func(e Entry) bool {
		ids := append(append([]string{}, e.Links.RCP...), e.Relations.Changes...)
		for _, id := range ids {
			if st := rcpStatus[id]; st == "accepted" || st == "deferred" {
				return true
			}
		}
		return false
	}
	for _, e := range d.Register {
		if e.DecisionStatus == "accepted" && e.EvidenceStatus == "needed" && !evidenceGapAccepted(e) {
			add(catGate, "%s is accepted while evidence_status=needed", e.ID)
		}
		if e.EvidenceGapInvalid != "" {
			add(catGate, "%s: %s", e.ID, e.EvidenceGapInvalid)
		}
		if e.EvidenceGap != nil {
			if !evidenceGapComplete(e) {
				add(catGate, "%s has incomplete evidence_gap_acceptance", e.ID)
			} else if !evidenceGapApplicable(e) {
				add(catGate, "%s has evidence_gap_acceptance but is not applicable (requires accepted decision, evidence_status=needed, gate-0 with evidence reason)", e.ID)
			}
		}
		if e.GateLevel != "gate-0" {
			continue
		}
		if !gateResolved(e, rcpAcceptedFor) && blockingImplStatuses[e.ImplementationStatus] {
			add(catGate, "%s is gate-0 blocked but implementation_status=%s", e.ID, e.ImplementationStatus)
		}
	}

	// 8. Pending decisions view.
	open := map[string]bool{}
	for _, e := range d.Register {
		if hasType(e, "decision") && (e.DecisionStatus == "proposed" || e.DecisionStatus == "pending-evidence") {
			open[e.ID] = true
		}
	}
	seenView := map[string]bool{}
	for _, id := range d.PendingView {
		if seenView[id] {
			add(catView, "pending-decisions.md lists %s more than once", id)
		}
		seenView[id] = true
		if !open[id] {
			add(catView, "pending-decisions.md lists %s, which is not an open decision", id)
		}
	}
	for id := range open {
		if !seenView[id] {
			add(catView, "pending-decisions.md is missing open decision %s", id)
		}
	}
	if d.PendingHasCount && d.PendingHeadingCount != len(open) {
		add(catView, "pending-decisions.md heading says %d open decisions, register defines %d", d.PendingHeadingCount, len(open))
	}

	// 9. Register summary table mirrors the YAML entries.
	regByID := map[string]Entry{}
	for _, e := range d.Register {
		regByID[e.ID] = e
	}
	tableByID := map[string]bool{}
	for _, row := range d.RegisterTable {
		if tableByID[row.ID] {
			add(catSummary, "summary table lists %s more than once", row.ID)
		}
		tableByID[row.ID] = true
		e, ok := regByID[row.ID]
		if !ok {
			add(catSummary, "summary table row %s has no YAML entry", row.ID)
			continue
		}
		if !sameSet(row.Types, e.Types) {
			add(catSummary, "%s summary types %v != YAML %v", row.ID, row.Types, e.Types)
		}
		if row.DecisionStatus != e.DecisionStatus {
			add(catSummary, "%s summary decision_status %q != YAML %q", row.ID, row.DecisionStatus, e.DecisionStatus)
		}
		if row.EvidenceStatus != e.EvidenceStatus {
			add(catSummary, "%s summary evidence_status %q != YAML %q", row.ID, row.EvidenceStatus, e.EvidenceStatus)
		}
		if row.ImplementationStatus != e.ImplementationStatus {
			add(catSummary, "%s summary implementation_status %q != YAML %q", row.ID, row.ImplementationStatus, e.ImplementationStatus)
		}
		if normConflict(row.AcceptedConflict) != normConflict(e.AcceptedConflict) {
			add(catSummary, "%s summary accepted_conflict %q != YAML %q", row.ID, row.AcceptedConflict, e.AcceptedConflict)
		}
		if row.GateLevel != e.GateLevel || !sameSet(row.GateReasons, e.GateReasons) {
			add(catSummary, "%s summary gate %q/%v != YAML %q/%v", row.ID, row.GateLevel, row.GateReasons, e.GateLevel, e.GateReasons)
		}
	}
	for _, e := range d.Register {
		if !tableByID[e.ID] {
			add(catSummary, "register entry %s is missing from the summary table", e.ID)
		}
	}

	// 10. RCP approvals.
	for _, e := range d.RCPs {
		if e.RCPStatus != "accepted" {
			continue
		}
		if e.Approver == "" || e.ApprovalDate == "" {
			add(catRCP, "%s accepted without approver/approval_date", e.ID)
		}
		if len(e.OwnerDecisions) == 0 {
			add(catRCP, "%s accepted without owner_decision", e.ID)
		}
	}

	return issues
}

// evidenceGapComplete reports whether all four acceptance fields contain
// non-whitespace content.
func evidenceGapComplete(e Entry) bool {
	g := e.EvidenceGap
	return g != nil &&
		strings.TrimSpace(g.Approver) != "" &&
		strings.TrimSpace(g.ApprovalDate) != "" &&
		strings.TrimSpace(g.Reason) != "" &&
		strings.TrimSpace(g.ResidualRisk) != ""
}

// evidenceGapApplicable reports whether the entry is in the only scope where
// the exception is defined: an accepted decision with evidence_status=needed,
// gated by a gate-0 evidence reason.
func evidenceGapApplicable(e Entry) bool {
	return hasType(e, "decision") &&
		e.DecisionStatus == "accepted" &&
		e.EvidenceStatus == "needed" &&
		e.GateLevel == "gate-0" &&
		in(e.GateReasons, "evidence")
}

// evidenceGapAccepted reports whether the exception applies to this entry.
// Proposed entries, non-decisions, and entries without a gate-0 evidence reason
// never qualify.
func evidenceGapAccepted(e Entry) bool {
	return evidenceGapComplete(e) && evidenceGapApplicable(e)
}
