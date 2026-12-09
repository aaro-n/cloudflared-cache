// Command decisioncheck validates the docs/review decision register.
//
// It is read-only: it never writes to the input documents. It is stdlib-only
// so it can run without a module, like scripts/filesize.
//
// Usage:
//
//	go run ./scripts/decisioncheck/main.go ./scripts/decisioncheck/parse.go ./scripts/decisioncheck/validate.go
//	go run ./scripts/decisioncheck/main.go ./scripts/decisioncheck/parse.go ./scripts/decisioncheck/validate.go -root .
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

func main() {
	root := flag.String("root", ".", "repository root containing docs/")
	flag.Parse()
	os.Exit(Run(*root, os.Stdout, os.Stderr))
}

// Run loads, validates and reports. Exit codes: 0 pass, 1 errors, 2 load error.
func Run(root string, stdout, stderr io.Writer) int {
	d, err := Load(root)
	if err != nil {
		fmt.Fprintln(stderr, "decisioncheck:", err)
		return 2
	}
	issues := Validate(d)
	printReport(stdout, d, issues)
	for _, is := range issues {
		if is.Level == "ERROR" {
			return 1
		}
	}
	return 0
}

func printReport(w io.Writer, d *Docs, issues []Issue) {
	fmt.Fprintln(w, "Decision Register Validation")
	fmt.Fprintln(w)

	byCat := map[string][]Issue{}
	for _, is := range issues {
		byCat[is.Category] = append(byCat[is.Category], is)
	}
	for _, c := range categories {
		if len(byCat[c]) == 0 {
			fmt.Fprintf(w, "[PASS] %s\n", c)
		} else {
			fmt.Fprintf(w, "[FAIL] %s (%d)\n", c, len(byCat[c]))
		}
	}

	if len(issues) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Errors:")
		for _, c := range categories {
			for _, is := range byCat[c] {
				fmt.Fprintf(w, "- [%s] %s\n", is.Category, is.Message)
			}
		}
	}

	fmt.Fprintln(w)
	printStats(w, d)
	if len(issues) == 0 {
		fmt.Fprintln(w, "\nResult: PASS")
	} else {
		fmt.Fprintln(w, "\nResult: FAIL")
	}
}

func printStats(w io.Writer, d *Docs) {
	var decisionType, proposed, pending, deferred, accepted, rejected, superseded, draft int
	var workItems, reqChangeItems int
	for _, e := range d.Register {
		if hasType(e, "work-item") {
			workItems++
		}
		if hasType(e, "requirement-change") {
			reqChangeItems++
		}
		if !hasType(e, "decision") {
			continue
		}
		decisionType++
		switch e.DecisionStatus {
		case "proposed":
			proposed++
		case "pending-evidence":
			pending++
		case "deferred":
			deferred++
		case "accepted":
			accepted++
		case "rejected":
			rejected++
		case "superseded":
			superseded++
		case "draft":
			draft++
		}
	}
	fmt.Fprintln(w, "Statistics (computed from definitions, not hardcoded):")
	fmt.Fprintf(w, "- decision-type items: %d\n", decisionType)
	fmt.Fprintf(w, "- open decisions (proposed + pending-evidence): %d\n", proposed+pending)
	fmt.Fprintf(w, "- proposed: %d\n", proposed)
	fmt.Fprintf(w, "- pending-evidence: %d\n", pending)
	fmt.Fprintf(w, "- deferred: %d\n", deferred)
	fmt.Fprintf(w, "- accepted/rejected/superseded/draft: %d/%d/%d/%d\n", accepted, rejected, superseded, draft)
	fmt.Fprintf(w, "- work items: %d\n", workItems)
	fmt.Fprintf(w, "- requirement-change items: %d\n", reqChangeItems)
	fmt.Fprintf(w, "- RCP records: %d\n", len(d.RCPs))
	fmt.Fprintf(w, "- evidence records: %d\n", len(d.Evidence))
	fmt.Fprintf(w, "- assumption records: %d\n", len(d.Assumptions))
	fmt.Fprintf(w, "- findings: %d\n", len(d.Findings))
	fmt.Fprintf(w, "- ADRs: %d\n", len(d.ADRs))
	fmt.Fprintf(w, "- tasks: %d\n", len(d.Tasks))
}
