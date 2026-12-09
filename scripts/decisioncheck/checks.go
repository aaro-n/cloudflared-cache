package main

func checkRefs(add func(string, string, ...any), e Entry,
	inF func(string) bool, adrExists func(string) bool, inE, inA, inRCP, inT, inReq func(string) bool,
	inPDEorRCP, inFOrADR, inDOrPD, inPD func(string) bool) {
	for _, id := range e.Links.Findings {
		checkRef(add, e.ID, "links.findings", id, inF)
	}
	for _, id := range e.Links.ADR {
		checkRef(add, e.ID, "links.adr", id, adrExists)
	}
	for _, id := range e.Links.Evidence {
		checkRef(add, e.ID, "links.evidence", id, inE)
	}
	for _, id := range e.Links.Assumptions {
		checkRef(add, e.ID, "links.assumptions", id, inA)
	}
	for _, id := range e.Links.RCP {
		checkRef(add, e.ID, "links.rcp", id, inRCP)
	}
	for _, id := range e.Links.Tasks {
		checkRef(add, e.ID, "links.tasks", id, inT)
	}
	for _, id := range e.Links.Requirements {
		for _, tok := range reqRe.FindAllString(id, -1) {
			checkRef(add, e.ID, "links.requirements", tok, inReq)
		}
	}
	for _, id := range e.Relations.DependsOn {
		checkRef(add, e.ID, "relations.depends_on", id, inPDEorRCP)
	}
	for _, id := range e.Relations.BlockedBy {
		checkRef(add, e.ID, "relations.blocked_by", id, inPDEorRCP)
	}
	for _, id := range e.Relations.Implements {
		checkRef(add, e.ID, "relations.implements", id, inFOrADR)
	}
	for _, id := range e.Relations.Changes {
		checkRef(add, e.ID, "relations.changes", id, inRCP)
	}
	for _, id := range e.Relations.Supersedes {
		checkRef(add, e.ID, "relations.supersedes", id, inDOrPD)
	}
	for _, id := range e.Relations.SupersededBy {
		checkRef(add, e.ID, "relations.superseded_by", id, inDOrPD)
	}
	for _, id := range e.Relations.Validates {
		checkRef(add, e.ID, "relations.validates", id, inA)
	}
	for _, id := range e.Relations.ValidatedBy {
		checkRef(add, e.ID, "relations.validated_by", id, inE)
	}
	for _, id := range e.OwnerDecisions {
		checkRef(add, e.ID, "owner_decision", id, inPD)
	}
}

func checkRef(add func(string, string, ...any), owner, field, id string, exists func(string) bool) {
	if id == "" {
		add(catRefs, "%s: %s has an empty reference", owner, field)
		return
	}
	if !exists(id) {
		add(catRefs, "%s: %s references missing %s", owner, field, id)
	}
}

func checkEnums(add func(string, string, ...any), e Entry) {
	if e.DecisionStatus != "" && !in(decisionStatuses, e.DecisionStatus) {
		add(catStatus, "%s has invalid decision_status %q", e.ID, e.DecisionStatus)
	}
	if e.EvidenceStatus != "" && !in(evidenceStatuses, e.EvidenceStatus) {
		add(catStatus, "%s has invalid evidence_status %q", e.ID, e.EvidenceStatus)
	}
	if e.ImplementationStatus != "" && !in(implStatuses, e.ImplementationStatus) {
		add(catStatus, "%s has invalid implementation_status %q", e.ID, e.ImplementationStatus)
	}
	if e.RCPStatus != "" && !in(rcpStatuses, e.RCPStatus) {
		add(catStatus, "%s has invalid rcp_status %q", e.ID, e.RCPStatus)
	}
	if e.AcceptedConflict != "" && !in(conflictValues, e.AcceptedConflict) {
		add(catStatus, "%s has invalid accepted_conflict %q", e.ID, e.AcceptedConflict)
	}
	if e.GateLevel != "" && !in(gateLevels, e.GateLevel) {
		add(catStatus, "%s has invalid gate.level %q", e.ID, e.GateLevel)
	}
	for _, r := range e.GateReasons {
		if !in(gateReasonValues, r) {
			add(catStatus, "%s has invalid gate reason %q", e.ID, r)
		}
	}
}

func checkEntryIDs(add func(string, string, ...any), ns string, entries []Entry) {
	seen := map[string]bool{}
	for _, e := range entries {
		if e.ID == "" {
			add(catUnique, "%s entry at %s:%d has no id", ns, e.SourceFile, e.SourceLine)
			continue
		}
		if seen[e.ID] {
			add(catUnique, "duplicate %s id %s at %s:%d", ns, e.ID, e.SourceFile, e.SourceLine)
		}
		seen[e.ID] = true
	}
}

func checkStringIDs(add func(string, string, ...any), ns string, ids []string) {
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			add(catUnique, "duplicate %s id %s", ns, id)
		}
		seen[id] = true
	}
}

func gateResolved(e Entry, rcpAccepted func(Entry) bool) bool {
	for _, r := range e.GateReasons {
		switch r {
		case "evidence":
			if e.EvidenceStatus != "sufficient" && !evidenceGapAccepted(e) {
				return false
			}
		case "decision":
			if !oneOf(e.DecisionStatus, "accepted", "rejected", "deferred") {
				return false
			}
		case "requirement-change", "correction":
			if !rcpAccepted(e) {
				return false
			}
		case "potential-supersede":
			if !oneOf(e.DecisionStatus, "accepted", "rejected", "deferred") {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func hasType(e Entry, t string) bool {
	return in(e.Types, t)
}

func normConflict(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func in(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func oneOf(v string, list ...string) bool {
	return in(list, v)
}

func sameSet(a, b []string) bool {
	sa := map[string]bool{}
	for _, x := range a {
		sa[x] = true
	}
	sb := map[string]bool{}
	for _, x := range b {
		sb[x] = true
	}
	if len(sa) != len(sb) {
		return false
	}
	for x := range sa {
		if !sb[x] {
			return false
		}
	}
	return true
}

func entrySet(entries []Entry) map[string]bool {
	m := map[string]bool{}
	for _, e := range entries {
		m[e.ID] = true
	}
	return m
}

func stringSet(ids []string) map[string]bool {
	m := map[string]bool{}
	for _, id := range ids {
		m[id] = true
	}
	return m
}

func adrIDs(adrs []ADR) []string {
	out := make([]string, 0, len(adrs))
	for _, a := range adrs {
		out = append(out, a.ID)
	}
	return out
}
