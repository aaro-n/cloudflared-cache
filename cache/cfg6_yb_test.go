package cache

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

// C6-YB: standalone YAML boundary tests for CFG6-13 / D43 §4
// (docs/review/cfg006-test-plan.md §2 C; design §4.5 / §4.6 / §5.2.1).
// Every subtest is named after its matrix ID (C6-YB-01..19).

func wantEmptyLayer(t *testing.T, got ConfigLayer) {
	t.Helper()
	if got.Enabled.Set || got.DiskPath.Set || got.MaxSize.Set || got.Rules.Set {
		t.Fatalf("want empty ConfigLayer, got %+v", got)
	}
	if !reflect.DeepEqual(got, ConfigLayer{}) {
		t.Fatalf("want zero ConfigLayer, got %+v", got)
	}
}

func wantCFGError(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || !strings.HasPrefix(err.Error(), code+":") {
		t.Fatalf("want %s error, got %v", code, err)
	}
}

func mustErr(_ ConfigLayer, err error) error { return err }

func errorCode(err error) string {
	if err == nil {
		return ""
	}
	if i := strings.IndexByte(err.Error(), ':'); i > 0 {
		return err.Error()[:i]
	}
	return err.Error()
}

// C6-YB-01 / 02: empty and whitespace-only content (bytes from
// {0x20,0x0A,0x0D}) is accepted as D43 §4 `{}` by both entries.
func TestC6YB0102EmptyContent(t *testing.T) {
	baseline, err := ParseYAMLConfig([]byte("{}"))
	if err != nil {
		t.Fatalf("baseline {}: %v", err)
	}
	if baseline.Source != "yaml" || baseline.Enabled {
		t.Fatalf("baseline {} = %+v", baseline)
	}
	objLayer, err := ParseStandaloneFileLayer([]byte("{}\n"))
	if err != nil {
		t.Fatalf("standalone {}: %v", err)
	}
	wantEmptyLayer(t, objLayer)

	t.Run("C6-YB-01", func(t *testing.T) {
		cfg, err := ParseYAMLConfig([]byte(""))
		if err != nil {
			t.Fatalf("ParseYAMLConfig(empty): %v", err)
		}
		if cfg.Source != "yaml" || cfg.DiskPath != DefaultDiskPath || cfg.MaxSize != DefaultMaxSize {
			t.Fatalf("ParseYAMLConfig(empty): not defaults+yaml: %+v", cfg)
		}
		if !reflect.DeepEqual(cfg, baseline) {
			t.Fatalf("empty config differs from {}: %+v vs %+v", cfg, baseline)
		}
		layer, err := ParseStandaloneFileLayer(nil)
		if err != nil {
			t.Fatalf("ParseStandaloneFileLayer(nil): %v", err)
		}
		wantEmptyLayer(t, layer)
		if !reflect.DeepEqual(layer, objLayer) {
			t.Fatalf("empty layer differs from {}: %+v vs %+v", layer, objLayer)
		}
	})

	t.Run("C6-YB-02", func(t *testing.T) {
		for _, doc := range []string{" ", "\n", "\r\n", "\r", " \n\r\n"} {
			cfg, err := ParseYAMLConfig([]byte(doc))
			if err != nil {
				t.Fatalf("ParseYAMLConfig(%q): %v", doc, err)
			}
			if cfg.Source != "yaml" || !reflect.DeepEqual(cfg, baseline) {
				t.Fatalf("ParseYAMLConfig(%q): not equal to {} config: %+v", doc, cfg)
			}
			layer, err := ParseStandaloneFileLayer([]byte(doc))
			if err != nil {
				t.Fatalf("ParseStandaloneFileLayer(%q): %v", doc, err)
			}
			wantEmptyLayer(t, layer)
			if !reflect.DeepEqual(layer, objLayer) {
				t.Fatalf("layer for %q differs from {} layer: %+v", doc, layer)
			}
		}
	})
}

// C6-YB-03: whitespace-only input containing TAB is not empty content and is
// rejected with CFG-007 by every entry.
func TestC6YB03WhitespaceWithTAB(t *testing.T) {
	t.Run("C6-YB-03", func(t *testing.T) {
		for _, doc := range []string{"\t", " \t\n", "\t\t"} {
			if _, err := ParseYAMLConfig([]byte(doc)); err == nil {
				t.Fatalf("ParseYAMLConfig(%q): want CFG-007, got nil", doc)
			} else {
				wantCFGError(t, err, "CFG-007")
			}
			if _, err := ParseYAMLLayer([]byte(doc)); err == nil {
				t.Fatalf("ParseYAMLLayer(%q): want CFG-007, got nil", doc)
			} else {
				wantCFGError(t, err, "CFG-007")
			}
			if _, err := ParseStandaloneFileLayer([]byte(doc)); err == nil {
				t.Fatalf("ParseStandaloneFileLayer(%q): want CFG-007, got nil", doc)
			} else {
				wantCFGError(t, err, "CFG-007")
			}
		}
	})
}

// C6-YB-04: a non-empty document containing TAB is left to the YAML parser;
// no global TAB rejection is added. A leading TAB is a YAML syntax error and
// therefore CFG-007 by the parser's own rules, not by an empty-content rule.
func TestC6YB04NonEmptyDocumentWithTAB(t *testing.T) {
	t.Run("C6-YB-04", func(t *testing.T) {
		doc := "cache:\n  enabled: true #\tcomment\n"
		layer, err := ParseStandaloneFileLayer([]byte(doc))
		if err != nil {
			t.Fatalf("doc with TAB in comment: %v", err)
		}
		if !layer.Enabled.Set || !layer.Enabled.Value {
			t.Fatalf("enabled not parsed: %+v", layer.Enabled)
		}
		wantCFGError(t, mustErr(ParseStandaloneFileLayer([]byte("\tcache: {}\n"))), "CFG-007")
	})
}

// C6-YB-05 / 06 / 07 / 09: documented empty-document markers are accepted as an
// empty layer and are short-circuited in the strict entry.
func TestC6YB05060709EmptyDocumentMarkers(t *testing.T) {
	for _, tc := range []struct {
		id  string
		doc string
	}{
		{"C6-YB-05", "---"},
		{"C6-YB-06", "--- # comment\n"},
		{"C6-YB-07", "---\n...\n"},
		{"C6-YB-09", "# comment\n---\n"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			layer, err := ParseStandaloneFileLayer([]byte(tc.doc))
			if err != nil {
				t.Fatalf("ParseStandaloneFileLayer(%q): %v", tc.doc, err)
			}
			wantEmptyLayer(t, layer)
		})
	}
	t.Run("C6-YB-05/short-circuit", func(t *testing.T) {
		// ParseYAMLLayer rejects `---`; the strict entry must short-circuit
		// before delegating (design §4.5).
		if _, err := ParseYAMLLayer([]byte("---")); err == nil {
			t.Fatal("ParseYAMLLayer(\"---\"): expected CFG-007 (documents short-circuit requirement)")
		} else {
			wantCFGError(t, err, "CFG-007")
		}
	})
}

// C6-YB-08: comment-only input is explicitly rejected as CFG-007.
func TestC6YB08CommentOnly(t *testing.T) {
	t.Run("C6-YB-08", func(t *testing.T) {
		wantCFGError(t, mustErr(ParseStandaloneFileLayer([]byte("# comment\n"))), "CFG-007")
		if _, err := ParseYAMLConfig([]byte("# comment\n")); err == nil {
			t.Fatal("ParseYAMLConfig(comment-only): want CFG-007, got nil")
		} else {
			wantCFGError(t, err, "CFG-007")
		}
	})
}

// C6-YB-10: comment followed by a valid cache document parses normally.
func TestC6YB10CommentThenValidDocument(t *testing.T) {
	t.Run("C6-YB-10", func(t *testing.T) {
		doc := "# comment\ncache:\n  enabled: true\n"
		layer, err := ParseStandaloneFileLayer([]byte(doc))
		if err != nil {
			t.Fatalf("comment + valid doc: %v", err)
		}
		if !layer.Enabled.Set || !layer.Enabled.Value {
			t.Fatalf("enabled not parsed: %+v", layer.Enabled)
		}
		if _, err := ParseYAMLConfig([]byte(doc)); err != nil {
			t.Fatalf("ParseYAMLConfig(comment + valid doc): %v", err)
		}
	})
}

// C6-YB-11: document-end markers are YAML syntax errors, not empty documents.
func TestC6YB11DocumentEndMarker(t *testing.T) {
	t.Run("C6-YB-11", func(t *testing.T) {
		for _, doc := range []string{"...\n", "...\ncache: {}\n", "...\nfoo: bar\n"} {
			wantCFGError(t, mustErr(ParseStandaloneFileLayer([]byte(doc))), "CFG-007")
		}
	})
}

// C6-YB-12..16: explicit empty map, cache: {}, unknown top-level key, flat
// form and syntax errors through both entries.
func TestC6YB1213141516BoundaryInputs(t *testing.T) {
	t.Run("C6-YB-12", func(t *testing.T) {
		layer, err := ParseStandaloneFileLayer([]byte("{}\n"))
		if err != nil {
			t.Fatalf("standalone {}: %v", err)
		}
		wantEmptyLayer(t, layer)
		if _, err := ParseYAMLConfig([]byte("{}\n")); err != nil {
			t.Fatalf("ParseYAMLConfig({}): %v", err)
		}
	})
	t.Run("C6-YB-13", func(t *testing.T) {
		layer, err := ParseStandaloneFileLayer([]byte("cache: {}\n"))
		if err != nil {
			t.Fatalf("standalone cache: {}: %v", err)
		}
		wantEmptyLayer(t, layer)
		if _, err := ParseYAMLConfig([]byte("cache: {}\n")); err != nil {
			t.Fatalf("ParseYAMLConfig(cache: {}): %v", err)
		}
	})
	rejected := map[string][]string{
		"C6-YB-14": {"foo: bar\n", "foo: bar\ncache: {}\n"},
		"C6-YB-15": {"enabled: true\n"},
		"C6-YB-16": {"cache:\n  enabled: [\n"},
	}
	for id, docs := range rejected {
		t.Run(id, func(t *testing.T) {
			for _, doc := range docs {
				wantCFGError(t, mustErr(ParseStandaloneFileLayer([]byte(doc))), "CFG-007")
				if _, err := ParseYAMLConfig([]byte(doc)); err == nil {
					t.Fatalf("ParseYAMLConfig(%q): want CFG-007, got nil", doc)
				} else {
					wantCFGError(t, err, "CFG-007")
				}
			}
		})
	}
}

// C6-YB-17: the empty-file layer is field-wise equal to the {} layer and is
// neutral when merged between main and env layers.
func TestC6YB17EmptyLayerMergeNeutrality(t *testing.T) {
	t.Run("C6-YB-17", func(t *testing.T) {
		emptyLayer, err := ParseStandaloneFileLayer([]byte(""))
		if err != nil {
			t.Fatalf("empty file: %v", err)
		}
		objLayer, err := ParseStandaloneFileLayer([]byte("{}\n"))
		if err != nil {
			t.Fatalf("{}: %v", err)
		}
		if !reflect.DeepEqual(emptyLayer, objLayer) {
			t.Fatalf("empty layer %+v != {} layer %+v", emptyLayer, objLayer)
		}

		mainLayer, err := ParseStandaloneFileLayer([]byte("cache:\n  enabled: true\n  max_size: 1GiB\n"))
		if err != nil {
			t.Fatalf("main layer: %v", err)
		}
		envLayer := ConfigLayer{MaxSize: opt(FlexByteSize(2 << 30))}

		cfgA := DefaultConfig()
		if err := applyLayer(&cfgA, mainLayer); err != nil {
			t.Fatal(err)
		}
		if err := applyLayer(&cfgA, envLayer); err != nil {
			t.Fatal(err)
		}
		cfgB := DefaultConfig()
		if err := applyLayer(&cfgB, mainLayer); err != nil {
			t.Fatal(err)
		}
		if err := applyLayer(&cfgB, emptyLayer); err != nil {
			t.Fatal(err)
		}
		if err := applyLayer(&cfgB, envLayer); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(cfgA, cfgB) {
			t.Fatalf("empty layer changed merge result:\n with=%+v\nwithout=%+v", cfgB, cfgA)
		}
		if !cfgB.Enabled || int64(cfgB.MaxSize) != 2<<30 {
			t.Fatalf("unexpected merged config: enabled=%v max_size=%d", cfgB.Enabled, cfgB.MaxSize)
		}
	})
}

// C6-YB-18: for the boundary inputs defined in design §4.5, ParseYAMLConfig
// and ParseStandaloneFileLayer agree on success/failure and error code.
// Non-empty inputs where the old entry is intentionally lenient (null, alias,
// merge key, rules: null) are out of scope per Q2 option A.
func TestC6YB18BoundaryInputParity(t *testing.T) {
	t.Run("C6-YB-18", func(t *testing.T) {
		docs := []string{
			"", " ", "\n", "\t", " \t\n",
			"---", "---\n", "--- # comment\n", "---\n...\n",
			"# comment\n", "# comment\n---\n", "# comment\ncache:\n  enabled: true\n",
			"...\n", "...\ncache: {}\n",
			"{}\n", "cache: {}\n",
			"foo: bar\n", "enabled: true\n", "cache:\n  enabled: [\n",
		}
		for _, doc := range docs {
			cfg, oldErr := ParseYAMLConfig([]byte(doc))
			layer, newErr := ParseStandaloneFileLayer([]byte(doc))
			if (oldErr == nil) != (newErr == nil) {
				t.Fatalf("outcome parity for %q: ParseYAMLConfig=%v, ParseStandaloneFileLayer=%v", doc, oldErr, newErr)
			}
			if oldErr != nil && errorCode(oldErr) != errorCode(newErr) {
				t.Fatalf("error code parity for %q: %v vs %v", doc, oldErr, newErr)
			}
			if newErr == nil {
				// Semantic parity on the subset these boundary inputs exercise.
				switch {
				case doc == "" || doc == " " || doc == "\n" || doc == "---" || doc == "---\n" || doc == "{}\n" || doc == "cache: {}\n":
					wantEmptyLayer(t, layer)
					if cfg.Enabled {
						t.Fatalf("%q: unexpected enabled default", doc)
					}
				case strings.Contains(doc, "enabled: true"):
					if !layer.Enabled.Set || !layer.Enabled.Value || !cfg.Enabled {
						t.Fatalf("%q: enabled parity failed: cfg=%v layer=%+v", doc, cfg.Enabled, layer.Enabled)
					}
				}
			}
		}
	})
}

// C6-YB-19: the 4 MiB limit is enforced before empty-content detection, so an
// oversized whitespace or invalid document reports CFG-008 / config_too_large
// rather than a layer or a CFG-007 syntax error.
func TestC6YB19SizeLimit(t *testing.T) {
	t.Run("C6-YB-19", func(t *testing.T) {
		oversized := bytes.Repeat([]byte(" "), maxRulesBytes+1)
		_, err := ParseStandaloneFileLayer(oversized)
		wantCFGError(t, err, "CFG-008")
		reason, ok := ClassifyConfigError(err)
		if !ok || reason != DisabledConfigTooLarge {
			t.Fatalf("classification = (%v, %v), want (%v, true)", reason, ok, DisabledConfigTooLarge)
		}
		if _, err := ParseYAMLConfig(oversized); err == nil {
			t.Fatal("ParseYAMLConfig(oversized whitespace): want CFG-008, got nil")
		} else {
			wantCFGError(t, err, "CFG-008")
		}

		oversizedInvalid := bytes.Repeat([]byte("a"), maxRulesBytes+1)
		wantCFGError(t, mustErr(ParseStandaloneFileLayer(oversizedInvalid)), "CFG-008")

		atLimit := bytes.Repeat([]byte(" "), maxRulesBytes)
		layer, err := ParseStandaloneFileLayer(atLimit)
		if err != nil {
			t.Fatalf("exactly at limit: %v", err)
		}
		wantEmptyLayer(t, layer)
	})
}
