package cache

import (
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestCC28ImportBoundary enforces the cache package dependency boundary: no
// cloudflared upstream packages and only the approved third-party modules.
func TestCC28ImportBoundary(t *testing.T) {
	allowedThirdParty := []string{
		"github.com/rs/zerolog",
		"github.com/prometheus/client_golang",
		"gopkg.in/yaml.v3",
	}
	forbiddenCloudflared := []string{
		"github.com/cloudflare/cloudflared/proxy",
		"github.com/cloudflare/cloudflared/ingress",
		"github.com/cloudflare/cloudflared/connection",
		"github.com/cloudflare/cloudflared/orchestration",
		"github.com/cloudflare/cloudflared/config",
		"github.com/cloudflare/cloudflared/cmd/",
		"github.com/cloudflare/cloudflared/",
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}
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
			for _, bad := range forbiddenCloudflared {
				if strings.HasPrefix(path, bad) {
					t.Fatalf("%s imports forbidden cloudflared package %q", name, path)
				}
			}
			first := path
			if i := strings.IndexByte(path, '/'); i >= 0 {
				first = path[:i]
			}
			if !strings.Contains(first, ".") {
				continue // standard library
			}
			allowed := false
			for _, prefix := range allowedThirdParty {
				if path == prefix || strings.HasPrefix(path, prefix+"/") {
					allowed = true
					break
				}
			}
			if !allowed {
				t.Fatalf("%s imports non-whitelisted third-party package %q", name, path)
			}
		}
	}
}
