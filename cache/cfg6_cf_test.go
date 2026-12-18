package cache

// C6-CF: cross-source CFG-004 tests for T-CFG6-5 (CFG6-12 source-level rule
// mutual exclusion, docs/review/cfg006-test-plan.md §2 D). These tests cover
// only the pure conflict predicate and the env layer's internal conflicts.
// Setup wiring, applyLayer merging, Requested and the Engine three-state belong
// to T-CFG6-6.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const cf6ConflictText = "CFG-004: standalone cache config conflicts with an environment rules source"

func cf6RulesFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rules.json")
	if err := os.WriteFile(path, []byte(`[{"name":"a","path_prefix":"/a"}]`), 0o600); err != nil {
		t.Fatalf("write rules file: %v", err)
	}
	return path
}

func cf6StandaloneFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cache.yml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write standalone file: %v", err)
	}
	return path
}

func cf6WantConflict(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("want CFG-004, got nil")
	}
	if err.Error() != cf6ConflictText {
		t.Fatalf("error = %q, want %q", err.Error(), cf6ConflictText)
	}
	reason, ok := ClassifyConfigError(err)
	if !ok || reason != DisabledConfigConflict {
		t.Fatalf("classification = (%q, %v), want (%q, true)", reason, ok, DisabledConfigConflict)
	}
}

// TestC6CFEnvInternalConflicts covers C6-CF-01..03. The env layer owns these
// conflicts; the cross-source predicate must not be involved.
func TestC6CFEnvInternalConflicts(t *testing.T) {
	rulesFile := cf6RulesFile(t)
	cases := []struct {
		id  string
		env map[string]string
	}{
		{
			id: "C6-CF-01-simple-vs-inline",
			env: map[string]string{
				"TUNNEL_CACHE_RULES":         `[{"name":"a","path_prefix":"/a"}]`,
				"TUNNEL_CACHE_PATH_PREFIXES": "/assets/",
			},
		},
		{
			id: "C6-CF-02-simple-vs-rules-file",
			env: map[string]string{
				"TUNNEL_CACHE_RULES_FILE":    rulesFile,
				"TUNNEL_CACHE_PATH_PREFIXES": "/assets/",
			},
		},
		{
			id: "C6-CF-03-inline-vs-rules-file",
			env: map[string]string{
				"TUNNEL_CACHE_RULES":      `[{"name":"a","path_prefix":"/a"}]`,
				"TUNNEL_CACHE_RULES_FILE": rulesFile,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			_, _, err := FromEnvLayer(envMap(tc.env))
			if err == nil || !strings.HasPrefix(err.Error(), "CFG-004:") {
				t.Fatalf("want CFG-004, got %v", err)
			}
			reason, ok := ClassifyConfigError(err)
			if !ok || reason != DisabledConfigConflict {
				t.Fatalf("classification = (%q, %v), want (%q, true)", reason, ok, DisabledConfigConflict)
			}
		})
	}
}

// TestC6CF04StandaloneWithSimpleRule covers C6-CF-04: a successfully selected
// standalone file that contains rules still conflicts with simple env rules.
func TestC6CF04StandaloneWithSimpleRule(t *testing.T) {
	path := cf6StandaloneFile(t, "cache:\n  enabled: true\n  rules:\n    - name: standalone\n      match:\n        path_prefixes: [\"/s/\"]\n")
	layer, err := LoadStandaloneFile(path)
	if err != nil {
		t.Fatalf("LoadStandaloneFile: %v", err)
	}
	if !layer.Rules.Set {
		t.Fatalf("standalone rules not parsed: %+v", layer.Rules)
	}
	selectedPath, selected := SelectConfigFile(path, "")
	if !selected || selectedPath != path {
		t.Fatalf("selection = (%q, %v), want standalone path", selectedPath, selected)
	}
	cf6WantConflict(t, checkCrossSourceConflict(selected, envRuleSources(envMap(map[string]string{
		"TUNNEL_CACHE_PATH_PREFIXES": "/assets/",
	}))))
}

// TestC6CF0506StandaloneWithEnvRules covers C6-CF-05..06.
func TestC6CF0506StandaloneWithEnvRules(t *testing.T) {
	path := cf6StandaloneFile(t, "cache:\n  enabled: true\n")
	selectedPath, selected := SelectConfigFile(path, "")
	if !selected || selectedPath != path {
		t.Fatalf("selection = (%q, %v), want standalone path", selectedPath, selected)
	}
	cases := []struct {
		id  string
		env map[string]string
	}{
		{"C6-CF-05", map[string]string{"TUNNEL_CACHE_RULES": "[]"}},
		{"C6-CF-06", map[string]string{"TUNNEL_CACHE_RULES_FILE": cf6RulesFile(t)}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			cf6WantConflict(t, checkCrossSourceConflict(selected, envRuleSources(envMap(tc.env))))
		})
	}
}

// TestC6CF07StandaloneWithoutRules covers C6-CF-07: source-level detection does
// not depend on whether the selected file contains rules.
func TestC6CF07StandaloneWithoutRules(t *testing.T) {
	path := cf6StandaloneFile(t, "cache:\n  enabled: true\n")
	layer, err := LoadStandaloneFile(path)
	if err != nil {
		t.Fatalf("LoadStandaloneFile: %v", err)
	}
	if layer.Rules.Set {
		t.Fatalf("test file must not contain rules: %+v", layer.Rules)
	}
	selectedPath, selected := SelectConfigFile(path, "")
	if !selected || selectedPath != path {
		t.Fatalf("selection = (%q, %v), want standalone path", selectedPath, selected)
	}
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"simple", map[string]string{"TUNNEL_CACHE_TTL": "5m"}},
		{"inline", map[string]string{"TUNNEL_CACHE_RULES": "[]"}},
		{"rules-file", map[string]string{"TUNNEL_CACHE_RULES_FILE": cf6RulesFile(t)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cf6WantConflict(t, checkCrossSourceConflict(selected, envRuleSources(envMap(tc.env))))
		})
	}
}

// TestC6CF08StandaloneWithEnvScalars covers C6-CF-08: scalar env fields merge
// with a selected standalone file and the env layer records them as explicit.
func TestC6CF08StandaloneWithEnvScalars(t *testing.T) {
	path := cf6StandaloneFile(t, "cache:\n  max_size: 1GiB\n")
	selectedPath, selected := SelectConfigFile(path, "")
	if !selected || selectedPath != path {
		t.Fatalf("selection = (%q, %v), want standalone path", selectedPath, selected)
	}
	env := map[string]string{"TUNNEL_CACHE_MAX_SIZE": "2GiB"}
	if err := checkCrossSourceConflict(selected, envRuleSources(envMap(env))); err != nil {
		t.Fatalf("scalars must not conflict: %v", err)
	}
	layer, _, err := FromEnvLayer(envMap(env))
	if err != nil {
		t.Fatalf("FromEnvLayer: %v", err)
	}
	if !layer.MaxSize.Set || int64(layer.MaxSize.Value) != 2<<30 {
		t.Fatalf("max_size = %+v, want explicit 2GiB", layer.MaxSize)
	}
}

// TestC6CF09EmptyStandaloneStillConflicts covers C6-CF-09: a selected empty file
// is still a selected standalone source.
func TestC6CF09EmptyStandaloneStillConflicts(t *testing.T) {
	path := cf6StandaloneFile(t, "")
	layer, err := LoadStandaloneFile(path)
	if err != nil {
		t.Fatalf("empty standalone file must load: %v", err)
	}
	wantEmptyLayer(t, layer)
	selectedPath, selected := SelectConfigFile(path, "")
	if !selected || selectedPath != path {
		t.Fatalf("selection = (%q, %v), want standalone path", selectedPath, selected)
	}
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"simple", map[string]string{"TUNNEL_CACHE_PATH_PREFIXES": "/assets/"}},
		{"inline", map[string]string{"TUNNEL_CACHE_RULES": "[]"}},
		{"rules-file", map[string]string{"TUNNEL_CACHE_RULES_FILE": cf6RulesFile(t)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cf6WantConflict(t, checkCrossSourceConflict(selected, envRuleSources(envMap(tc.env))))
		})
	}
}

// TestC6CF10EnvSelector covers C6-CF-10: a file chosen through the env selector
// is still a standalone source and conflicts with env rule sources.
func TestC6CF10EnvSelector(t *testing.T) {
	path := cf6StandaloneFile(t, "cache:\n  enabled: true\n")
	selectedPath, selected := SelectConfigFile("", path)
	if !selected || selectedPath != path {
		t.Fatalf("selection = (%q, %v), want env path", selectedPath, selected)
	}
	cf6WantConflict(t, checkCrossSourceConflict(selected, envRuleSources(envMap(map[string]string{
		"TUNNEL_CACHE_RULES": "[]",
	}))))
}

// TestC6CF11CLIOverridesEnvSelector covers C6-CF-11: only the effective
// selection counts; the overridden env selector does not create a conflict.
func TestC6CF11CLIOverridesEnvSelector(t *testing.T) {
	cliPath := cf6StandaloneFile(t, "cache:\n  enabled: false\n")
	envPath := cf6StandaloneFile(t, "cache:\n  enabled: true\n")
	selectedPath, selected := SelectConfigFile(cliPath, envPath)
	if !selected || selectedPath != cliPath {
		t.Fatalf("selection = (%q, %v), want CLI path", selectedPath, selected)
	}
	env := map[string]string{"TUNNEL_CACHE_MAX_OBJECT_SIZE": "1MiB"}
	if err := checkCrossSourceConflict(selected, envRuleSources(envMap(env))); err != nil {
		t.Fatalf("scalars must not conflict: %v", err)
	}
	layer, _, err := FromEnvLayer(envMap(env))
	if err != nil {
		t.Fatalf("FromEnvLayer: %v", err)
	}
	if !layer.MaxObjectSize.Set || int64(layer.MaxObjectSize.Value) != 1<<20 {
		t.Fatalf("max_object_size = %+v, want explicit 1MiB", layer.MaxObjectSize)
	}
}

// TestC6CF12TTLGraceKeep covers C6-CF-12: TTL/GRACE/KEEP keep the simple-set
// identity (CFG6-12) and conflict with a selected standalone source.
func TestC6CF12TTLGraceKeep(t *testing.T) {
	selectedPath, selected := SelectConfigFile(cf6StandaloneFile(t, "cache: {}\n"), "")
	if !selected || selectedPath == "" {
		t.Fatalf("selection = (%q, %v), want standalone path", selectedPath, selected)
	}
	for _, key := range []string{"TUNNEL_CACHE_TTL", "TUNNEL_CACHE_GRACE", "TUNNEL_CACHE_KEEP"} {
		t.Run(key, func(t *testing.T) {
			cf6WantConflict(t, checkCrossSourceConflict(selected, envRuleSources(envMap(map[string]string{
				key: "5m",
			}))))
		})
	}
}

// TestC6CFNoConflict covers the nil paths: no selection, or no env rule source.
func TestC6CFNoConflict(t *testing.T) {
	cases := []struct {
		name     string
		selected bool
		src      envRuleSourcesResult
	}{
		{"no-selection-no-source", false, envRuleSourcesResult{}},
		{"no-selection-simple", false, envRuleSourcesResult{Simple: true}},
		{"no-selection-inline", false, envRuleSourcesResult{Inline: true}},
		{"no-selection-rules-file", false, envRuleSourcesResult{RulesFile: true}},
		{"no-selection-all", false, envRuleSourcesResult{Simple: true, Inline: true, RulesFile: true}},
		{"selected-no-source", true, envRuleSourcesResult{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkCrossSourceConflict(tc.selected, tc.src); err != nil {
				t.Fatalf("want nil, got %v", err)
			}
		})
	}
}

// TestC6CFMultipleSourcesSingleError proves multiple env rule sources still
// produce exactly one CFG-004.
func TestC6CFMultipleSourcesSingleError(t *testing.T) {
	err := checkCrossSourceConflict(true, envRuleSourcesResult{Simple: true, Inline: true, RulesFile: true})
	cf6WantConflict(t, err)
	if strings.Count(err.Error(), "CFG-004") != 1 {
		t.Fatalf("want one CFG-004, got %q", err.Error())
	}
	if strings.Contains(err.Error(), ";") {
		t.Fatalf("want a single error, got %q", err.Error())
	}
}

// TestC6CFErrorOmitsSourcesAndValues proves the conflict text never contains a
// path, env key value or rule content.
func TestC6CFErrorOmitsSourcesAndValues(t *testing.T) {
	path := cf6StandaloneFile(t, "cache:\n  enabled: true\n")
	selectedPath, selected := SelectConfigFile(path, "")
	if !selected || selectedPath != path {
		t.Fatalf("selection = (%q, %v), want standalone path", selectedPath, selected)
	}
	err := checkCrossSourceConflict(selected, envRuleSources(envMap(map[string]string{
		"TUNNEL_CACHE_RULES":         `[{"name":"secret-rule","path_prefix":"/secret/"}]`,
		"TUNNEL_CACHE_RULES_FILE":    cf6RulesFile(t),
		"TUNNEL_CACHE_PATH_PREFIXES": "/private/",
	})))
	cf6WantConflict(t, err)
	for _, leak := range []string{path, "secret-rule", "/secret/", "/private/", "rules.json"} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("error leaks %q: %q", leak, err.Error())
		}
	}
}
