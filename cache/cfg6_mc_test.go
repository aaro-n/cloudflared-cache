package cache

import (
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// C6-MC / C6-EQ: main-config `cache:` node parsing tests for T-CFG6-3
// (docs/review/cfg006-test-plan.md §2 H/H2; design §4.1-§4.4, §7.2, §7.3).
//
// The local struct below mirrors how cloudflared's Configuration captures the
// raw `cache:` value node; the cache package must not import the upstream
// config package. Payload-source presence and end-to-end D55 downgrade are
// verified in T-CFG6-6, not here.

type c6MainConfig struct {
	Cache yaml.Node `yaml:"cache"`
}

func mainCacheNode(t *testing.T, doc string) *yaml.Node {
	t.Helper()
	var cfg c6MainConfig
	if err := yaml.Unmarshal([]byte(doc), &cfg); err != nil {
		t.Fatalf("unmarshal main config %q: %v", doc, err)
	}
	return &cfg.Cache
}

func wantConfigInvalid(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("want error, got nil")
	}
	reason, ok := ClassifyConfigError(err)
	if !ok || reason != DisabledConfigInvalid {
		t.Fatalf("classification = (%v, %v), want (%v, true); err=%v", reason, ok, DisabledConfigInvalid, err)
	}
}

func TestC6MC0102NodeAbsentAndEmpty(t *testing.T) {
	t.Run("C6-MC-01-absent", func(t *testing.T) {
		node := mainCacheNode(t, "tunnel: x\n")
		if node.Kind != 0 {
			t.Fatalf("absent cache node kind = %d, want 0", node.Kind)
		}
		layer, err := ParseYAMLNodeLayer(node)
		if err != nil {
			t.Fatalf("ParseYAMLNodeLayer(absent): %v", err)
		}
		wantEmptyLayer(t, layer)

		layer, err = ParseYAMLNodeLayer(nil)
		if err != nil {
			t.Fatalf("ParseYAMLNodeLayer(nil): %v", err)
		}
		wantEmptyLayer(t, layer)
	})

	t.Run("C6-MC-02-empty-mapping", func(t *testing.T) {
		node := mainCacheNode(t, "cache: {}\n")
		if node.Kind != yaml.MappingNode || len(node.Content) != 0 {
			t.Fatalf("cache: {} node kind=%d content=%d", node.Kind, len(node.Content))
		}
		layer, err := ParseYAMLNodeLayer(node)
		if err != nil {
			t.Fatalf("ParseYAMLNodeLayer(cache: {}): %v", err)
		}
		wantEmptyLayer(t, layer)
	})
}

func TestC6MC03NonMappingOrNullRejected(t *testing.T) {
	for _, tc := range []struct {
		name string
		doc  string
	}{
		{"null", "cache: null\n"},
		{"bare-null", "cache:\n"},
		{"false", "cache: false\n"},
		{"list", "cache: []\n"},
		{"string", "cache: \"yes\"\n"},
	} {
		t.Run("C6-MC-03-"+tc.name, func(t *testing.T) {
			_, err := ParseYAMLNodeLayer(mainCacheNode(t, tc.doc))
			wantConfigInvalid(t, err)
		})
	}
}

func TestC6MC040506070809StructureErrors(t *testing.T) {
	cases := []struct {
		name    string
		id      string
		doc     string
		wantSub string
	}{
		{
			name: "nested-duplicate-key",
			id:   "C6-MC-04",
			doc:  "cache:\n  enabled: true\n  enabled: false\n",
		},
		{
			name:    "uppercase-key",
			id:      "C6-MC-05",
			doc:     "cache:\n  Enabled: true\n",
			wantSub: "canonical lowercase",
		},
		{
			name:    "alias-outside-subtree",
			id:      "C6-MC-06",
			doc:     "outside: &o true\ncache:\n  enabled: *o\n",
			wantSub: "alias",
		},
		{
			name: "merge-key",
			id:   "C6-MC-07",
			doc:  "cache:\n  base: &b\n    enabled: true\n  <<: *b\n",
		},
		{
			name: "unknown-field",
			id:   "C6-MC-08",
			doc:  "cache:\n  bogus: 1\n",
		},
		{
			name: "rules-internal-unknown-field",
			id:   "C6-MC-09",
			doc:  "cache:\n  rules:\n    - name: a\n      match:\n        path_prefixes: [\"/a\"]\n      bogus: 1\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.id+"-"+tc.name, func(t *testing.T) {
			node := mainCacheNode(t, tc.doc)
			if tc.id == "C6-MC-04" {
				// The raw node must preserve duplicates; validateCacheNode
				// rejects them instead of yaml.v3 dropping one silently.
				if node.Kind != yaml.MappingNode {
					t.Fatalf("expected raw mapping node, got kind=%d", node.Kind)
				}
			}
			_, err := ParseYAMLNodeLayer(node)
			wantConfigInvalid(t, err)
			if tc.wantSub != "" && !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestC6EQ01NodeAndStandaloneEquivalence(t *testing.T) {
	docs := []string{
		"cache:\n  enabled: false\n  rules: []\n",
		"cache:\n  enabled: true\n  max_size: 1GiB\n  defaults:\n    ttl: 5m\n  stale:\n    max_stale: 1m\n  observability:\n    metrics: false\n  rules:\n    - name: a\n      match:\n        path_prefixes: [\"/a\"]\n",
		"cache: {}\n",
	}
	for i, doc := range docs {
		t.Run("C6-EQ-01-doc"+strings.Repeat("I", i+1), func(t *testing.T) {
			nodeLayer, err := ParseYAMLNodeLayer(mainCacheNode(t, doc))
			if err != nil {
				t.Fatalf("node layer: %v", err)
			}
			fileLayer, err := ParseStandaloneFileLayer([]byte(doc))
			if err != nil {
				t.Fatalf("standalone layer: %v", err)
			}
			if !reflect.DeepEqual(nodeLayer, fileLayer) {
				t.Fatalf("layer mismatch:\n node=%+v\n file=%+v", nodeLayer, fileLayer)
			}
		})
	}
}

func TestC6EQ02ExplicitFalseVsUnset(t *testing.T) {
	t.Run("C6-EQ-02", func(t *testing.T) {
		explicit, err := ParseYAMLNodeLayer(mainCacheNode(t, "cache:\n  enabled: false\n"))
		if err != nil {
			t.Fatalf("explicit false: %v", err)
		}
		if !explicit.Enabled.Set || explicit.Enabled.Value {
			t.Fatalf("explicit false: %+v", explicit.Enabled)
		}
		unset, err := ParseYAMLNodeLayer(mainCacheNode(t, "cache:\n  max_size: 1GiB\n"))
		if err != nil {
			t.Fatalf("unset enabled: %v", err)
		}
		if unset.Enabled.Set {
			t.Fatalf("unset enabled must remain unset: %+v", unset.Enabled)
		}
		if reflect.DeepEqual(explicit.Enabled, unset.Enabled) {
			t.Fatal("explicit false and unset must be distinguishable")
		}
	})
}

func TestC6EQ03EmptyListVsUnset(t *testing.T) {
	t.Run("C6-EQ-03", func(t *testing.T) {
		empty, err := ParseYAMLNodeLayer(mainCacheNode(t, "cache:\n  rules: []\n"))
		if err != nil {
			t.Fatalf("rules: []: %v", err)
		}
		if !empty.Rules.Set || len(empty.Rules.Value) != 0 {
			t.Fatalf("rules: [] must be Set with an empty slice: %+v", empty.Rules)
		}
		unset, err := ParseYAMLNodeLayer(mainCacheNode(t, "cache: {}\n"))
		if err != nil {
			t.Fatalf("unset rules: %v", err)
		}
		if unset.Rules.Set {
			t.Fatalf("unset rules must remain unset: %+v", unset.Rules)
		}
	})
}

func TestC6EQ04RejectionParity(t *testing.T) {
	docs := []string{
		"cache:\n  bogus: 1\n",
		"cache:\n  enabled: true\n  enabled: false\n",
		"cache:\n  enabled: &a true\n  observability:\n    redact_host: *a\n",
		"cache:\n  base: &b\n    enabled: true\n  <<: *b\n",
		"cache:\n  rules: null\n",
		"cache:\n  rules:\n    - name: a\n      match:\n        path_prefixes: [\"/a\"]\n      bogus: 1\n",
		"cache:\n  Enabled: true\n",
	}
	for i, doc := range docs {
		t.Run("C6-EQ-04-case"+strings.Repeat("I", i+1), func(t *testing.T) {
			_, nodeErr := ParseYAMLNodeLayer(mainCacheNode(t, doc))
			_, fileErr := ParseStandaloneFileLayer([]byte(doc))
			wantConfigInvalid(t, nodeErr)
			wantConfigInvalid(t, fileErr)
		})
	}
}

// C6-EQ-05: an alias pointing to an anchor outside the cache subtree must be
// rejected by node validation before any Marshal, so the error classification
// stays config_invalid.
func TestC6EQ05AliasOutsideSubtree(t *testing.T) {
	doc := "outside: &o true\ncache:\n  enabled: *o\n"
	layer, err := ParseYAMLNodeLayer(mainCacheNode(t, doc))
	wantConfigInvalid(t, err)
	wantEmptyLayer(t, layer)
	if !strings.Contains(err.Error(), "alias") {
		t.Fatalf("expected node validation to reject the alias before Marshal, got %v", err)
	}
}
