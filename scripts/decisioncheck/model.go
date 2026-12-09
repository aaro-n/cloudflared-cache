// Package main implements a read-only validator for the decision register.
//
// The documents under docs/review are Markdown with embedded YAML blocks. This
// file holds the data model and the file loader. The YAML subset parser lives
// in parse.go and the Markdown table parsers in markdown.go. Everything is
// stdlib-only so it can run without a module, matching scripts/filesize.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Entry is one register/evidence/assumption/RCP record.
type Entry struct {
	ID                   string
	Title                string
	Types                []string
	DecisionStatus       string
	EvidenceStatus       string
	ImplementationStatus string
	AcceptedConflict     string
	RCPStatus            string
	Kind                 string
	ObjStatus            string
	Approver             string
	ApprovalDate         string
	EvidenceGap          *EvidenceGapAcceptance
	EvidenceGapInvalid   string
	GateLevel            string
	GateReasons          []string
	Links                Links
	Relations            Relations
	Informs              []string
	OwnerDecisions       []string
	Targets              []string
	SourceFile           string
	SourceLine           int
}

// EvidenceGapAcceptance records an explicit maintainer decision to accept a
// missing-evidence gap. It does not change the evidence axis.
type EvidenceGapAcceptance struct {
	Approver     string
	ApprovalDate string
	Reason       string
	ResidualRisk string
}

// Links mirrors the links map used in the documents.
type Links struct {
	Findings     []string
	Requirements []string
	ADR          []string
	Evidence     []string
	Assumptions  []string
	RCP          []string
	Tasks        []string
	Source       []string
}

// Relations mirrors the relations map used in the documents.
type Relations struct {
	DependsOn    []string
	Validates    []string
	ValidatedBy  []string
	Implements   []string
	Changes      []string
	Supersedes   []string
	SupersededBy []string
	BlockedBy    []string
}

// ADR is one row of docs/decisions.md §1.
type ADR struct {
	ID        string
	Status    string
	Successor string
	Line      int
}

// Docs is the parsed input set.
type Docs struct {
	Root                string
	Register            []Entry
	RegisterTable       []Entry
	Evidence            []Entry
	Assumptions         []Entry
	RCPs                []Entry
	Findings            []string
	Tasks               []string
	ADRs                []ADR
	Requirements        []string
	PendingView         []string
	PendingHeadingCount int
	PendingHasCount     bool
}

// Issue is one validation finding.
type Issue struct {
	Category string
	Level    string
	Message  string
}

var (
	pdRe        = regexp.MustCompile(`^PD-\d\d[AB]?$`)
	adrIDRe     = regexp.MustCompile(`^D\d+$`)
	findingRe   = regexp.MustCompile(`^F-\d{3}$`)
	taskHeading = regexp.MustCompile(`^###\s+(T-[A-Z]\d+)\b`)
	reqRe       = regexp.MustCompile(`\b([A-Z]{2,6}-\d{3})\b`)
	successorRe = regexp.MustCompile(`(?i)\bby\s+(D\d+)`)
	countRe     = regexp.MustCompile(`(\d+)\s*项`)
)

// Load reads and parses all documents relative to root.
func Load(root string) (*Docs, error) {
	d := &Docs{Root: root}
	read := func(rel string) (string, error) {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return "", fmt.Errorf("read %s: %w", rel, err)
		}
		return string(b), nil
	}

	regText, err := read("docs/review/decision-register.md")
	if err != nil {
		return nil, err
	}
	if d.Register, err = parseEntryBlocks("docs/review/decision-register.md", regText); err != nil {
		return nil, err
	}
	d.RegisterTable = parseRegisterTable(regText)

	if d.Evidence, err = parseFileBlocks("docs/review/evidence.md", root); err != nil {
		return nil, err
	}
	if d.Assumptions, err = parseFileBlocks("docs/review/assumptions.md", root); err != nil {
		return nil, err
	}
	if d.RCPs, err = parseFileBlocks("docs/review/requirement-changes.md", root); err != nil {
		return nil, err
	}

	findText, err := read("docs/review/findings.md")
	if err != nil {
		return nil, err
	}
	d.Findings = parseFirstColumnIDs(findText, findingRe)

	taskText, err := read("docs/review/implementation-order.md")
	if err != nil {
		return nil, err
	}
	d.Tasks = parseHeadings(taskText, taskHeading)

	adrText, err := read("docs/decisions.md")
	if err != nil {
		return nil, err
	}
	d.ADRs = parseADRs(adrText)

	reqText, err := read("docs/requirements.md")
	if err != nil {
		return nil, err
	}
	d.Requirements = reqRe.FindAllString(reqText, -1)

	pendingText, err := read("docs/review/pending-decisions.md")
	if err != nil {
		return nil, err
	}
	d.PendingView, d.PendingHeadingCount, d.PendingHasCount = parsePendingView(pendingText)

	return d, nil
}

func parseFileBlocks(rel, root string) ([]Entry, error) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rel, err)
	}
	return parseEntryBlocks(rel, string(b))
}

type yamlBlock struct {
	line  int
	lines []string
}

func splitLines(text string) []string {
	raw := strings.Split(text, "\n")
	for i := range raw {
		raw[i] = strings.TrimRight(raw[i], "\r")
	}
	return raw
}

func extractYAMLBlocks(text string) []yamlBlock {
	lines := splitLines(text)
	var out []yamlBlock
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != "```yaml" {
			continue
		}
		start := i + 2 // 1-based line of first content line
		var body []string
		j := i + 1
		for ; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "```" {
				break
			}
			body = append(body, lines[j])
		}
		out = append(out, yamlBlock{line: start, lines: body})
		i = j
	}
	return out
}

func parseEntryBlocks(file, text string) ([]Entry, error) {
	var out []Entry
	for _, b := range extractYAMLBlocks(text) {
		m, err := parseBlock(b.lines)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", file, b.line, err)
		}
		out = append(out, entryFromMap(m, file, b.line))
	}
	return out, nil
}
