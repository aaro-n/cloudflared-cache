package cache

// CFG-011: sites-enabled style rule directory. Each *.yaml/*.yml file directly
// under the configured directory contributes a rules list; rules are appended
// after every other source (lowest first-match priority). Loading happens once
// at setup: no hot reload, no recursion, symlinks rejected, empty directory
// allowed. Error text never includes the directory path (D55 redaction rules).

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// maxSiteFiles bounds the number of site files read during one setup so a
// misconfigured directory cannot stall startup.
const maxSiteFiles = 256

// loadSiteRules reads and parses every site file in dir. Files are visited in
// ASCII name order (os.ReadDir is sorted); only direct *.yaml/*.yml children
// are considered; subdirectories and other files are ignored.
func loadSiteRules(dir string) ([]Rule, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil, fmt.Errorf("CFG-011: read sites directory: no such directory")
		case errors.Is(err, fs.ErrPermission):
			return nil, fmt.Errorf("CFG-011: read sites directory: permission denied")
		default:
			return nil, fmt.Errorf("CFG-011: read sites directory: not readable")
		}
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml") {
			continue
		}
		// Reject symlinks without following them, before any open.
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("CFG-011: sites entry %q is a symbolic link", name)
		}
		names = append(names, name)
	}
	if len(names) > maxSiteFiles {
		return nil, fmt.Errorf("CFG-011: sites directory has %d files, limit is %d", len(names), maxSiteFiles)
	}
	var rules []Rule
	for _, name := range names {
		fileRules, err := loadSiteFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		rules = append(rules, fileRules...)
	}
	return rules, nil
}

// loadSiteFile reads one site file through the safe open path (symlinks, FIFOs
// and devices are rejected without following) and parses it with the strict
// site schema.
func loadSiteFile(path string) ([]Rule, error) {
	f, info, reason := openRegularInput(path)
	if reason != "" {
		return nil, fmt.Errorf("CFG-011: read sites file: %s", reason)
	}
	defer func() { _ = f.Close() }()
	if info.Size() > maxRulesBytes {
		return nil, fmt.Errorf("CFG-008: sites file is %d bytes, limit is %d", info.Size(), maxRulesBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRulesBytes+1))
	if err != nil {
		return nil, fmt.Errorf("CFG-011: read sites file: read failed")
	}
	if len(data) > maxRulesBytes {
		return nil, fmt.Errorf("CFG-008: sites file is %d bytes, limit is %d", len(data), maxRulesBytes)
	}
	return parseSiteRules(data)
}

// siteRule mirrors the flat rule schema of TUNNEL_CACHE_RULES (jsonRule) with
// yaml tags so site files accept exactly the same fields, plus comments.
type siteRule struct {
	Name         string   `yaml:"name"`
	Host         string   `yaml:"host"`
	Hosts        []string `yaml:"hosts"`
	PathPrefix   string   `yaml:"path_prefix"`
	PathPrefixes []string `yaml:"path_prefixes"`
	Path         string   `yaml:"path"`
	Paths        []string `yaml:"paths"`
	Extensions   []string `yaml:"extensions"`
	Methods      []string `yaml:"methods"`

	RequestHeaders map[string]string `yaml:"request_headers"`

	Enabled             *bool      `yaml:"enabled"`
	LocalTTL            string     `yaml:"local_ttl"`
	Grace               string     `yaml:"grace"`
	Keep                string     `yaml:"keep"`
	IgnoreOriginNoCache *bool      `yaml:"ignore_origin_no_cache"`
	AnonymousOnly       *bool      `yaml:"anonymous_only"`
	AssumePublicMedia   *bool      `yaml:"assume_public_media"`
	AllowCookiePublic   *bool      `yaml:"allow_cookie_public"`
	CloudflareTTL       string     `yaml:"cloudflare_ttl"`
	Probe               *jsonProbe `yaml:"probe"`
}

// toJSONRule converts one site rule to the shared flat-schema rule converter
// so normalization and validation stay identical to TUNNEL_CACHE_RULES.
func (sr siteRule) toJSONRule() jsonRule {
	return jsonRule{
		Name:                sr.Name,
		Host:                sr.Host,
		Hosts:               sr.Hosts,
		PathPrefix:          sr.PathPrefix,
		PathPrefixes:        sr.PathPrefixes,
		Path:                sr.Path,
		Paths:               sr.Paths,
		Extensions:          sr.Extensions,
		Methods:             sr.Methods,
		RequestHeaders:      sr.RequestHeaders,
		Enabled:             sr.Enabled,
		LocalTTL:            sr.LocalTTL,
		Grace:               sr.Grace,
		Keep:                sr.Keep,
		IgnoreOriginNoCache: sr.IgnoreOriginNoCache,
		AnonymousOnly:       sr.AnonymousOnly,
		AssumePublicMedia:   sr.AssumePublicMedia,
		AllowCookiePublic:   sr.AllowCookiePublic,
		CloudflareTTL:       sr.CloudflareTTL,
		Probe:               sr.Probe,
	}
}

// parseSiteRules parses one site file: the document must be a mapping whose
// only top-level key is `rules` (a sequence, possibly empty), validated by the
// shared cache-node walk (canonical lowercase keys, no duplicates, no nulls,
// no aliases) and decoded with unknown fields rejected.
func parseSiteRules(data []byte) ([]Rule, error) {
	if isEmptyCacheYAML(data) {
		return nil, nil
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("CFG-011: invalid sites YAML: %w", err)
	}
	node := &root
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return nil, nil
		}
		node = node.Content[0]
	}
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("CFG-011: sites file must be a mapping with a single top-level rules key")
	}
	if err := validateCacheNode(node, "sites"); err != nil {
		return nil, fmt.Errorf("CFG-011: %w", err)
	}
	var rulesNode *yaml.Node
	keys := 0
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value != "rules" {
			return nil, fmt.Errorf("CFG-011: sites file must contain only a top-level rules key")
		}
		keys++
		rulesNode = node.Content[i+1]
	}
	if keys != 1 || rulesNode == nil {
		return nil, fmt.Errorf("CFG-011: sites file must contain a top-level rules key")
	}
	if rulesNode.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("CFG-011: sites rules must be a list")
	}
	if len(rulesNode.Content) > maxRuleCount {
		return nil, fmt.Errorf("CFG-008: sites file has %d rules, limit is %d", len(rulesNode.Content), maxRuleCount)
	}
	rules := make([]Rule, 0, len(rulesNode.Content))
	for i, item := range rulesNode.Content {
		blob, err := yaml.Marshal(item)
		if err != nil {
			return nil, fmt.Errorf("CFG-011: rule #%d: %v", i, err)
		}
		if len(blob) > maxSingleRuleBytes {
			return nil, fmt.Errorf("CFG-008: rule #%d is %d bytes, limit is %d", i, len(blob), maxSingleRuleBytes)
		}
		dec := yaml.NewDecoder(bytes.NewReader(blob))
		dec.KnownFields(true)
		var sr siteRule
		if err := dec.Decode(&sr); err != nil {
			return nil, fmt.Errorf("CFG-011: rule #%d: %v", i, err)
		}
		rule, err := sr.toJSONRule().toRule()
		if err != nil {
			return nil, fmt.Errorf("CFG-011: rule #%d: %v", i, err)
		}
		rules = append(rules, rule)
	}
	return rules, nil
}
