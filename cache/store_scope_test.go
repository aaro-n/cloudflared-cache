package cache

import (
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestT4ANoForbiddenKVImports(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}
	forbidden := []string{"bbolt", "badger", "pebble", "redis"}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("unquote %s: %v", spec.Path.Value, err)
			}
			for _, bad := range forbidden {
				if strings.Contains(strings.ToLower(path), bad) {
					t.Fatalf("%s imports forbidden storage dependency %q", name, path)
				}
			}
		}
	}
}

// T4A/T5 guards forbade every storage/HIT symbol in the engine. T6 legitimately
// wires lookup, HIT synthesis and singleflight; T7 wires synchronous
// revalidation. The guard still forbids later-stage (T8) symbols from creeping
// in early and asserts required T6/T7 wiring exists.
func TestT6NoFutureStageWiring(t *testing.T) {
	forbidden := []string{
		"serveStale", "staleWhileRefresh", "useStale",
		"probeScheduler", "serveAdmin", "emitMetrics", "X-Cache", "StatusPartialContent",
	}
	for _, name := range []string{"engine.go", "hit.go", "flight.go", "pipeline.go", "revalidate.go"} {
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		text := string(source)
		for _, symbol := range forbidden {
			if strings.Contains(text, symbol) {
				t.Fatalf("%s must not wire future-stage symbol %q", name, symbol)
			}
		}
	}

	required := map[string][]string{
		"engine.go":     {"serveHit", "flightMiss", "lookupIdentity", "revalidateObject"},
		"hit.go":        {"serveHit", "ceAcceptable"},
		"flight.go":     {"flightGroup"},
		"revalidate.go": {"mergeRevalidate304", "buildRevalidatedResponseHeader"},
	}
	for name, symbols := range required {
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		text := string(source)
		for _, symbol := range symbols {
			if !strings.Contains(text, symbol) {
				t.Fatalf("%s must wire T6 symbol %q", name, symbol)
			}
		}
	}
}
