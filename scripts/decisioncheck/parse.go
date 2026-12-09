package main

import (
	"fmt"
	"sort"
	"strings"
)

// parseBlock parses the YAML subset used by the review documents: top-level
// scalars, one level of nested maps, scalar block lists and inline lists/maps.
func parseBlock(lines []string) (map[string]any, error) {
	m := map[string]any{}
	for i := 0; i < len(lines); i++ {
		raw := lines[i]
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(raw, " ") || strings.HasPrefix(raw, "\t") {
			return nil, fmt.Errorf("unexpected indented line %q", raw)
		}
		key, rest, ok := strings.Cut(raw, ":")
		if !ok {
			return nil, fmt.Errorf("invalid line %q", raw)
		}
		key = strings.TrimSpace(key)
		rest = strings.TrimSpace(rest)
		if rest != "" {
			v, err := parseInline(rest)
			if err != nil {
				return nil, err
			}
			m[key] = v
			continue
		}
		var child []string
		j := i + 1
		for ; j < len(lines); j++ {
			t := lines[j]
			if strings.TrimSpace(t) == "" {
				continue
			}
			if !strings.HasPrefix(t, " ") && !strings.HasPrefix(t, "\t") {
				break
			}
			child = append(child, t)
		}
		if len(child) == 0 {
			m[key] = nil
			i = j - 1
			continue
		}
		if isBlockList(child) {
			var list []any
			for _, c := range child {
				item := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(c), "-"))
				v, err := parseInline(item)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			m[key] = list
		} else {
			sub := map[string]any{}
			for _, c := range child {
				sk, sr, ok := strings.Cut(strings.TrimSpace(c), ":")
				if !ok {
					return nil, fmt.Errorf("invalid nested line %q", c)
				}
				v, err := parseInline(strings.TrimSpace(sr))
				if err != nil {
					return nil, err
				}
				sub[strings.TrimSpace(sk)] = v
			}
			m[key] = sub
		}
		i = j - 1
	}
	return m, nil
}

func isBlockList(child []string) bool {
	for _, c := range child {
		t := strings.TrimSpace(c)
		if t != "-" && !strings.HasPrefix(t, "- ") {
			return false
		}
	}
	return true
}

func parseInline(s string) (any, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if strings.HasPrefix(s, "[") {
		if !strings.HasSuffix(s, "]") {
			return nil, fmt.Errorf("unterminated list %q", s)
		}
		inner := s[1 : len(s)-1]
		var out []any
		for _, p := range splitTop(inner, ',') {
			if strings.TrimSpace(p) == "" {
				continue
			}
			v, err := parseInline(p)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	if strings.HasPrefix(s, "{") {
		if !strings.HasSuffix(s, "}") {
			return nil, fmt.Errorf("unterminated map %q", s)
		}
		inner := s[1 : len(s)-1]
		out := map[string]any{}
		for _, p := range splitTop(inner, ',') {
			if strings.TrimSpace(p) == "" {
				continue
			}
			k, v, ok := strings.Cut(p, ":")
			if !ok {
				return nil, fmt.Errorf("invalid map entry %q", p)
			}
			val, err := parseInline(v)
			if err != nil {
				return nil, err
			}
			out[strings.TrimSpace(k)] = val
		}
		return out, nil
	}
	return parseScalar(s), nil
}

func parseScalar(s string) any {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	switch strings.ToLower(s) {
	case "null", "~":
		return nil
	case "true":
		return true
	case "false":
		return false
	}
	return s
}

func splitTop(s string, sep rune) []string {
	var out []string
	depth := 0
	var quote rune
	start := 0
	for i, r := range s {
		if quote != 0 {
			if r == quote {
				quote = 0
			}
			continue
		}
		switch r {
		case '"', '\'':
			quote = r
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		case sep:
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

func entryFromMap(m map[string]any, file string, line int) Entry {
	e := Entry{SourceFile: file, SourceLine: line}
	e.ID = asString(m["id"])
	e.Title = asString(m["title"])
	e.Types = asStrings(m["types"])
	e.DecisionStatus = asString(m["decision_status"])
	e.EvidenceStatus = asString(m["evidence_status"])
	e.ImplementationStatus = asString(m["implementation_status"])
	e.AcceptedConflict = asString(m["accepted_conflict"])
	e.RCPStatus = asString(m["rcp_status"])
	e.Kind = asString(m["kind"])
	e.ObjStatus = asString(m["status"])
	e.Approver = asString(m["approver"])
	e.ApprovalDate = asString(m["approval_date"])
	if raw, ok := m["evidence_gap_acceptance"]; ok {
		e.EvidenceGap, e.EvidenceGapInvalid = parseEvidenceGap(raw)
	}
	e.Informs = asStrings(m["informs"])
	e.OwnerDecisions = asStrings(m["owner_decision"])
	e.Targets = asStrings(m["targets"])

	if g, ok := asMap(m["gate"]); ok {
		e.GateLevel = asString(g["level"])
		e.GateReasons = asStrings(g["reasons"])
	}
	if l, ok := asMap(m["links"]); ok {
		e.Links = Links{
			Findings:     asStrings(l["findings"]),
			Requirements: asStrings(l["requirements"]),
			ADR:          asStrings(l["adr"]),
			Evidence:     asStrings(l["evidence"]),
			Assumptions:  asStrings(l["assumptions"]),
			RCP:          asStrings(l["rcp"]),
			Tasks:        asStrings(l["tasks"]),
			Source:       asStrings(l["source"]),
		}
	}
	if r, ok := asMap(m["relations"]); ok {
		e.Relations = Relations{
			DependsOn:    asStrings(r["depends_on"]),
			Validates:    asStrings(r["validates"]),
			ValidatedBy:  asStrings(r["validated_by"]),
			Implements:   asStrings(r["implements"]),
			Changes:      asStrings(r["changes"]),
			Supersedes:   asStrings(r["supersedes"]),
			SupersededBy: asStrings(r["superseded_by"]),
			BlockedBy:    asStrings(r["blocked_by"]),
		}
	}
	if imp := asStrings(m["implements"]); len(imp) > 0 && len(e.Relations.Implements) == 0 {
		e.Relations.Implements = imp
	}
	if vb := asStrings(m["validated_by"]); len(vb) > 0 && len(e.Relations.ValidatedBy) == 0 {
		e.Relations.ValidatedBy = vb
	}
	return e
}

func asString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}

// parseEvidenceGap parses the optional evidence_gap_acceptance block. It returns
// a non-empty message when the block exists but has a wrong shape, a missing or
// non-string field, or an unknown field. Callers must treat a non-empty message
// as a validation error.
func parseEvidenceGap(raw any) (*EvidenceGapAcceptance, string) {
	g, ok := asMap(raw)
	if !ok {
		return nil, "evidence_gap_acceptance must be a mapping"
	}
	gap := &EvidenceGapAcceptance{}
	targets := map[string]*string{
		"approver":      &gap.Approver,
		"approval_date": &gap.ApprovalDate,
		"reason":        &gap.Reason,
		"residual_risk": &gap.ResidualRisk,
	}
	keys := make([]string, 0, len(g))
	for k := range g {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, known := targets[k]; !known {
			return gap, "evidence_gap_acceptance has unknown field " + k
		}
	}
	for _, name := range []string{"approver", "approval_date", "reason", "residual_risk"} {
		v, exists := g[name]
		if !exists {
			return gap, "evidence_gap_acceptance is missing field " + name
		}
		s, ok := v.(string)
		if !ok {
			return gap, "evidence_gap_acceptance field " + name + " must be a string"
		}
		*targets[name] = s
	}
	return gap, ""
}

func asStrings(v any) []string {
	switch t := v.(type) {
	case nil:
		return nil
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			out = append(out, asString(x))
		}
		return out
	case string:
		if t == "" {
			return nil
		}
		return []string{t}
	default:
		return []string{asString(t)}
	}
}

func asMap(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}
