package cache

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseRulesJSONValid(t *testing.T) {
	data := []byte(`[
		{"name":"a","host":"Example.COM","path_prefix":"assets","methods":["get"],"local_ttl":"5m","grace":"1m","extensions":["css"]},
		{"name":"b","hosts":["x.example","y.example"],"paths":["/exact"],"enabled":false}
	]`)
	rules, warns, err := ParseRulesJSON(data, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings: %v", warns)
	}
	if len(rules) != 2 {
		t.Fatalf("got %d rules", len(rules))
	}
	a := rules[0]
	if a.Hosts[0] != "example.com" || a.PathPrefixes[0] != "/assets" {
		t.Fatalf("unexpected normalization: %+v", a)
	}
	if a.Methods[0] != "GET" {
		t.Fatalf("method not normalized: %v", a.Methods)
	}
	if a.TTL == nil || *a.TTL != 5*time.Minute {
		t.Fatalf("ttl not parsed: %v", a.TTL)
	}
	if a.Grace == nil || *a.Grace != time.Minute {
		t.Fatalf("grace not parsed: %v", a.Grace)
	}
	if a.Extensions[0] != ".css" {
		t.Fatalf("extension not normalized: %v", a.Extensions)
	}
	if a.AnonymousOnly != true {
		t.Fatal("anonymous_only should default true")
	}
	if rules[1].Enabled != false {
		t.Fatal("enabled=false not applied")
	}
	if len(rules[1].Paths) != 1 || rules[1].Paths[0] != "/exact" {
		t.Fatalf("paths not parsed: %v", rules[1].Paths)
	}
}

// D44: request-side header conditions must be expressible in every formal
// config source; JSON rules must parse request_headers with the same pass-
// through semantics as YAML.
func TestParseRulesJSONRequestHeaders(t *testing.T) {
	data := []byte(`[
		{"name":"a","path_prefix":"/a","request_headers":{"X-Requested-With":"XMLHttpRequest"}},
		{"name":"b","path_prefix":"/b"}
	]`)
	rules, _, err := ParseRulesJSON(data, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := rules[0].RequestHeaders; got["X-Requested-With"] != "XMLHttpRequest" || len(got) != 1 {
		t.Fatalf("request_headers not parsed: %v", got)
	}
	if rules[1].RequestHeaders != nil {
		t.Fatalf("unset request_headers should stay nil: %v", rules[1].RequestHeaders)
	}
}

func TestParseRulesJSONUnknownField(t *testing.T) {
	_, _, err := ParseRulesJSON([]byte(`[{"name":"a","path_prefix":"/a","bogus":1}]`), true)
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("want unknown field error, got %v", err)
	}
}

func TestParseRulesJSONSingleRuleTooBig(t *testing.T) {
	name := strings.Repeat("x", maxSingleRuleBytes+1)
	data := []byte(fmt.Sprintf(`[{"name":%q,"path_prefix":"/a"}]`, name))
	_, _, err := ParseRulesJSON(data, false)
	if err == nil || !strings.Contains(err.Error(), "CFG-008") {
		t.Fatalf("want CFG-008 error, got %v", err)
	}
}

func TestParseRulesJSONTooMany(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < maxRuleCount+1; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"name":"r%d","path_prefix":"/p"}`, i)
	}
	b.WriteString("]")
	_, _, err := ParseRulesJSON([]byte(b.String()), false)
	if err == nil || !strings.Contains(err.Error(), "exceed limit") {
		t.Fatalf("want count error, got %v", err)
	}
}

func TestParseRulesJSONInlineTooBig(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < 1000; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"name":"rule-%04d-%s","path_prefix":"/p"}`, i, strings.Repeat("x", 40))
	}
	b.WriteString("]")
	_, _, err := ParseRulesJSON([]byte(b.String()), true)
	if err == nil || !strings.Contains(err.Error(), "CFG-008") {
		t.Fatalf("want inline size error, got %v", err)
	}
}

func TestParseRulesFileTooLarge(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rules.json")
	if err := os.WriteFile(path, make([]byte, maxRulesBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := ParseRulesFile(path)
	if err == nil || !strings.Contains(err.Error(), "CFG-008") {
		t.Fatalf("want CFG-008, got %v", err)
	}
}
