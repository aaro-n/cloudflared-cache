package cache

// CFG-011 sites-enabled directory: loading order, strictness, failure modes
// and the SetupWithSources integration (main rules keep first-match priority,
// site rules append last).

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func writeSiteFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSitesLoadOrderAndContent(t *testing.T) {
	dir := t.TempDir()
	writeSiteFile(t, dir, "b.yml", "rules:\n  - name: b-rule\n    path_prefix: /b/\n")
	writeSiteFile(t, dir, "a.yaml", "# site comment\nrules:\n  # rule comment\n  - name: a-rule\n    host: example.com\n    path_prefix: /a/\n    methods:\n      - GET\n    local_ttl: 5m\n")
	writeSiteFile(t, dir, "ignored.txt", "rules: []")
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeSiteFile(t, filepath.Join(dir, "sub"), "c.yaml", "rules:\n  - name: c-rule\n    path_prefix: /c/\n")

	rules, err := loadSiteRules(dir)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(rules) != 2 {
		t.Fatalf("rules = %d, want 2 (a.yaml then b.yml)", len(rules))
	}
	if rules[0].Name != "a-rule" || rules[1].Name != "b-rule" {
		t.Fatalf("ASCII load order broken: %q then %q", rules[0].Name, rules[1].Name)
	}
	a := rules[0]
	if len(a.Hosts) != 1 || a.Hosts[0] != "example.com" {
		t.Fatalf("a hosts = %v", a.Hosts)
	}
	if len(a.PathPrefixes) != 1 || a.PathPrefixes[0] != "/a/" {
		t.Fatalf("a prefixes = %v", a.PathPrefixes)
	}
	if a.TTL == nil || *a.TTL != 5*time.Minute {
		t.Fatalf("a ttl = %v", a.TTL)
	}
	if !a.Enabled {
		t.Fatal("site rules default to enabled")
	}
}

func TestSitesEmptyDirAllowed(t *testing.T) {
	rules, err := loadSiteRules(t.TempDir())
	if err != nil {
		t.Fatalf("empty dir must be allowed: %v", err)
	}
	if len(rules) != 0 {
		t.Fatalf("rules = %d", len(rules))
	}
}

func TestSitesEmptyFileAllowed(t *testing.T) {
	dir := t.TempDir()
	writeSiteFile(t, dir, "empty.yaml", "")
	rules, err := loadSiteRules(dir)
	if err != nil {
		t.Fatalf("empty file must be allowed: %v", err)
	}
	if len(rules) != 0 {
		t.Fatalf("rules = %d", len(rules))
	}
}

func TestSitesMissingDirClassifiesUnreadable(t *testing.T) {
	_, err := loadSiteRules(filepath.Join(t.TempDir(), "missing"))
	if err == nil {
		t.Fatal("missing directory must be an error")
	}
	if !strings.Contains(err.Error(), "CFG-011") {
		t.Fatalf("error must carry CFG-011: %v", err)
	}
	reason, ok := ClassifyConfigError(err)
	if !ok || reason != DisabledConfigUnreadable {
		t.Fatalf("classify = %q ok=%v", reason, ok)
	}
}

func TestSitesRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.yaml")
	writeSiteFile(t, dir, "real.yaml", "rules: []")
	if err := os.Symlink(target, filepath.Join(dir, "link.yaml")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	_, err := loadSiteRules(dir)
	if err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("symlink must be rejected: %v", err)
	}
}

func TestSitesStrictSchema(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantErr string
	}{
		{"unknown rule field", "rules:\n  - name: r\n    path_prefix: /a/\n    bad_field: x\n", "rule #0"},
		{"unknown top-level key", "rules: []\ncache:\n  enabled: true\n", "only a top-level rules key"},
		{"missing rules key", "other: 1\n", "only a top-level rules key"},
		{"rules not a list", "rules: {}\n", "must be a list"},
		{"uppercase key", "Rules: []\n", "canonical lowercase"},
		{"null rule", "rules:\n  -\n", "null"},
		{"null rules value", "rules:\n", "null"},
		{"invalid duration", "rules:\n  - name: r\n    path_prefix: /a/\n    local_ttl: 5x\n", "rule #0"},
	}
	for _, tc := range cases {
		_, err := parseSiteRules([]byte(tc.content))
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("%s: err=%v want substring %q", tc.name, err, tc.wantErr)
		}
	}
}

func TestSitesDuplicateNamesFailValidation(t *testing.T) {
	dir := t.TempDir()
	writeSiteFile(t, dir, "a.yaml", "rules:\n  - name: dup\n    path_prefix: /a/\n")
	writeSiteFile(t, dir, "b.yaml", "rules:\n  - name: dup\n    path_prefix: /b/\n")
	siteRules, err := loadSiteRules(dir)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	cfg := d55EnabledConfig(t.TempDir())
	cfg.Rules = append(cfg.Rules, siteRules...)
	if err := cfg.Validate(); err == nil {
		t.Fatal("duplicate site rule names must fail validation")
	} else if !strings.Contains(err.Error(), "duplicate rule name") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSitesFileTooLarge(t *testing.T) {
	dir := t.TempDir()
	big := make([]byte, maxRulesBytes+1)
	for i := range big {
		big[i] = '#'
	}
	if err := os.WriteFile(filepath.Join(dir, "big.yaml"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := loadSiteRules(dir)
	if err == nil || !strings.Contains(err.Error(), "CFG-008") {
		t.Fatalf("oversized site file must fail as CFG-008: %v", err)
	}
}

func TestSitesRuleTooLarge(t *testing.T) {
	dir := t.TempDir()
	comment := strings.Repeat("#", maxSingleRuleBytes)
	writeSiteFile(t, dir, "big-rule.yaml", "rules:\n  - name: r\n    path_prefix: /a/\n    request_headers:\n      x-a: \""+comment+"\"\n")
	_, err := loadSiteRules(dir)
	if err == nil || !strings.Contains(err.Error(), "CFG-008") {
		t.Fatalf("oversized site rule must fail as CFG-008: %v", err)
	}
}

func TestSitesValidateRequiresAbsolutePath(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SitesDirectory = "relative/sites"
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("relative sites_directory must fail: %v", err)
	}
	if field := configErrorField(err); field != "sites_directory" {
		t.Fatalf("field = %q", field)
	}
}

// The standalone cache file selects the sites directory; rules then come only
// from sites files and must satisfy the enabled-without-rules check.
func TestSetupStandaloneSitesOnlyRules(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	sites := t.TempDir()
	writeSiteFile(t, sites, "site.yaml",
		"rules:\n  # one site rule is enough to enable\n  - name: site-rule\n    host: example.com\n    path_prefix: /site/\n")
	cfgPath := filepath.Join(t.TempDir(), "cache.yaml")
	writeSiteFile(t, filepath.Dir(cfgPath), "cache.yaml", fmt.Sprintf(
		"cache:\n  enabled: true\n  directory: %s\n  sites_directory: %s\n", t.TempDir(), sites))

	getenv := envMap(map[string]string{"CLOUDFLARED_CACHE_CONFIG": cfgPath})
	var logBuf strings.Builder
	res := Setup(context.Background(), zerolog.New(&logBuf).Level(zerolog.DebugLevel), getenv)
	defer func() { _ = res.Engine.Close(context.Background()) }()
	if !res.Requested || res.Engine == nil || res.Disabled != "" {
		t.Fatalf("setup result = %+v (log: %s)", res, logBuf.String())
	}
	if len(res.Config.Rules) != 1 || res.Config.Rules[0].Name != "site-rule" {
		t.Fatalf("rules = %+v", res.Config.Rules)
	}
	if res.Config.SitesDirectory != sites {
		t.Fatalf("sites_directory = %q", res.Config.SitesDirectory)
	}
}

// Main-config rules keep first-match priority over site rules, and both sources
// coexist in one rule list.
func TestSetupStandaloneMainRulesBeforeSites(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	sites := t.TempDir()
	writeSiteFile(t, sites, "10-site.yaml", "rules:\n  - name: site-rule\n    host: example.com\n    path_prefix: /site/\n")
	cfgPath := filepath.Join(t.TempDir(), "cache.yaml")
	writeSiteFile(t, filepath.Dir(cfgPath), "cache.yaml", fmt.Sprintf(
		"cache:\n  enabled: true\n  directory: %s\n  sites_directory: %s\n  rules:\n    - name: main-rule\n      match:\n        hosts: [example.com]\n        path_prefixes: [/main/]\n      cache:\n        enabled: true\n", t.TempDir(), sites))

	getenv := envMap(map[string]string{"CLOUDFLARED_CACHE_CONFIG": cfgPath})
	res := Setup(context.Background(), zerolog.Nop(), getenv)
	defer func() { _ = res.Engine.Close(context.Background()) }()
	if !res.Requested || res.Engine == nil || res.Disabled != "" {
		t.Fatalf("setup result = %+v", res)
	}
	if len(res.Config.Rules) != 2 {
		t.Fatalf("rules = %+v", res.Config.Rules)
	}
	if res.Config.Rules[0].Name != "main-rule" || res.Config.Rules[1].Name != "site-rule" {
		t.Fatalf("main rule must keep first-match priority: %+v", res.Config.Rules)
	}
}

func TestSetupSitesErrorDisablesCacheOnly(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	sites := t.TempDir()
	writeSiteFile(t, sites, "bad.yaml", "rules:\n  - name: r\n    path_prefix: /a/\n    nope: 1\n")
	cfgPath := filepath.Join(t.TempDir(), "cache.yaml")
	writeSiteFile(t, filepath.Dir(cfgPath), "cache.yaml", fmt.Sprintf(
		"cache:\n  enabled: true\n  directory: %s\n  sites_directory: %s\n", t.TempDir(), sites))

	getenv := envMap(map[string]string{"CLOUDFLARED_CACHE_CONFIG": cfgPath})
	var logBuf strings.Builder
	res := Setup(context.Background(), zerolog.New(&logBuf).Level(zerolog.DebugLevel), getenv)
	if res.Disabled != DisabledConfigInvalid || res.Engine != nil || !res.Requested {
		t.Fatalf("bad site file must disable only the cache: %+v", res)
	}
	logged := logBuf.String()
	if !strings.Contains(logged, "cache_disabled") || !strings.Contains(logged, `"field":"rules"`) {
		t.Fatalf("static disable warn missing: %s", logged)
	}
	if strings.Contains(logged, "bad.yaml") || strings.Contains(logged, sites) {
		t.Fatalf("disable warn leaked the path: %s", logged)
	}
}
