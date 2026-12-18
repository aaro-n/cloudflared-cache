package cache

// P3-1: cache-specific WARNs must not leak local filesystem paths. Store
// initialization failures carry an *os.PathError whose Path is the cache
// directory; the WARN must report only the static reason.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestP31StoreInitWarnOmitsCachePath(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	notADir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatalf("write sentinel file: %v", err)
	}

	log, buf := setupLogger()
	res := Setup(context.Background(), *log, setupGetenv(map[string]string{
		"TUNNEL_CACHE_RULES":     setupValidRules(),
		"TUNNEL_CACHE_ENABLED":   "true",
		"TUNNEL_CACHE_DISK_PATH": notADir,
	}))
	if res.Disabled != DisabledStoreInitFailed {
		t.Fatalf("reason=%q, want %q", res.Disabled, DisabledStoreInitFailed)
	}

	out := buf.String()
	if strings.Contains(out, notADir) {
		t.Fatalf("store init WARN leaked the cache path %q: %s", notADir, out)
	}
	if !strings.Contains(out, `"reason":"store_init_failed"`) {
		t.Fatalf("missing store_init_failed WARN: %s", out)
	}
}
