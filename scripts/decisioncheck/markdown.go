package main

import (
	"fmt"
	"regexp"
	"strings"
)

func tableCells(line string) []string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "|") {
		return nil
	}
	parts := strings.Split(line, "|")
	if len(parts) > 0 && strings.TrimSpace(parts[0]) == "" {
		parts = parts[1:]
	}
	if len(parts) > 0 && strings.TrimSpace(parts[len(parts)-1]) == "" {
		parts = parts[:len(parts)-1]
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func parseRegisterTable(text string) []Entry {
	var out []Entry
	for _, line := range splitLines(text) {
		cells := tableCells(line)
		if len(cells) < 8 || !pdRe.MatchString(cells[0]) {
			continue
		}
		level, reasons := parseGateCell(cells[6])
		out = append(out, Entry{
			ID:                   cells[0],
			Title:                cells[1],
			Types:                splitList(cells[2]),
			DecisionStatus:       cells[3],
			EvidenceStatus:       cells[4],
			ImplementationStatus: cells[5],
			GateLevel:            level,
			GateReasons:          reasons,
			AcceptedConflict:     cells[7],
		})
	}
	return out
}

func parseGateCell(s string) (string, []string) {
	s = strings.TrimSpace(s)
	if s == "" || s == "none" {
		return "none", nil
	}
	s = strings.ReplaceAll(s, "（", "(")
	s = strings.ReplaceAll(s, "）", ")")
	idx := strings.Index(s, "(")
	if idx < 0 {
		return s, nil
	}
	level := strings.TrimSpace(s[:idx])
	rest := strings.TrimSpace(s[idx+1:])
	rest = strings.TrimSuffix(rest, ")")
	return level, splitList(rest)
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseFirstColumnIDs(text string, re *regexp.Regexp) []string {
	var out []string
	for _, line := range splitLines(text) {
		cells := tableCells(line)
		if len(cells) > 0 && re.MatchString(cells[0]) {
			out = append(out, cells[0])
		}
	}
	return out
}

func parseHeadings(text string, re *regexp.Regexp) []string {
	var out []string
	for _, line := range splitLines(text) {
		if m := re.FindStringSubmatch(line); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

func parseADRs(text string) []ADR {
	var out []ADR
	lines := sectionLines(text, "决策总表")
	for i, line := range lines {
		cells := tableCells(line)
		if len(cells) < 3 || !adrIDRe.MatchString(cells[0]) {
			continue
		}
		status, successor := adrStatus(cells[len(cells)-1])
		out = append(out, ADR{ID: cells[0], Status: status, Successor: successor, Line: i + 1})
	}
	return out
}

// sectionLines returns the body lines of the first level-2 section whose
// heading contains headingContains.
func sectionLines(text, headingContains string) []string {
	var out []string
	in := false
	for _, line := range splitLines(text) {
		if strings.HasPrefix(line, "## ") {
			if in {
				break
			}
			if strings.Contains(line, headingContains) {
				in = true
			}
			continue
		}
		if in {
			out = append(out, line)
		}
	}
	return out
}

func adrStatus(cell string) (string, string) {
	lower := strings.ToLower(cell)
	if strings.Contains(lower, "superseded") {
		succ := ""
		if m := successorRe.FindStringSubmatch(cell); m != nil {
			succ = m[1]
		}
		return "Superseded", succ
	}
	switch {
	case strings.Contains(lower, "accepted"):
		return "Accepted", ""
	case strings.Contains(lower, "proposed"):
		return "Proposed", ""
	case strings.Contains(lower, "deferred"):
		return "Deferred", ""
	case strings.Contains(lower, "rejected"):
		return "Rejected", ""
	}
	return strings.TrimSpace(cell), ""
}

func parsePendingView(text string) (ids []string, count int, hasCount bool) {
	inSection := false
	for _, line := range splitLines(text) {
		if strings.HasPrefix(line, "## ") {
			if strings.Contains(line, "开放决策") {
				inSection = true
				if m := countRe.FindStringSubmatch(line); m != nil {
					fmt.Sscanf(m[1], "%d", &count)
					hasCount = true
				}
				continue
			}
			if inSection {
				break
			}
		}
		if !inSection {
			continue
		}
		cells := tableCells(line)
		if len(cells) > 0 && pdRe.MatchString(cells[0]) {
			ids = append(ids, cells[0])
		}
	}
	return ids, count, hasCount
}
