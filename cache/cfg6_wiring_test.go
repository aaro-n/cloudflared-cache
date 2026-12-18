package cache

// CFG-006 / C6-MC-10 and wiring evidence.
//
// B-4 (Accepted) forbids adding or modifying upstream test files, so this test
// mirrors the exact `Configuration.Cache yaml.Node` shape used by the patched
// upstream config package. Real binary-level fail-fast/startup checks are
// recorded in docs/verification.md; this file pins the decoder and Setup seam
// behavior in the cache package.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestC6MC10DuplicateTopLevelCacheKeyFailsDecode(t *testing.T) {
	var cfg c6MainConfig
	err := yaml.Unmarshal([]byte("cache:\n  enabled: true\ncache:\n  enabled: false\n"), &cfg)
	if err == nil {
		t.Fatal("duplicate top-level cache key must fail main-config decode")
	}
	if !strings.Contains(err.Error(), "already defined") && !strings.Contains(err.Error(), "mapping key") {
		t.Logf("duplicate-key error text: %v", err)
	}
}

func TestC6MainInvalidYAMLFailsDecode(t *testing.T) {
	var cfg c6MainConfig
	if err := yaml.Unmarshal([]byte("cache: [\n"), &cfg); err == nil {
		t.Fatal("invalid main YAML must fail decode before cache setup")
	}
}

func TestC6WiringMainStandaloneEnvIntoEngineConfig(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")
	mainDir := t.TempDir()
	fileDir := t.TempDir()
	envDir := t.TempDir()

	mainDoc := "cache:\n" +
		"  enabled: true\n" +
		"  directory: " + mainDir + "\n" +
		"  max_size: 1GiB\n" +
		"  rules:\n" +
		"    - name: main-rule\n" +
		"      match:\n" +
		"        path_prefixes: [\"/main/\"]\n"
	standalonePath := filepath.Join(fileDir, "cache.yml")
	standaloneDoc := "cache:\n" +
		"  max_size: 2GiB\n" +
		"  rules:\n" +
		"    - name: standalone-rule\n" +
		"      match:\n" +
		"        path_prefixes: [\"/standalone/\"]\n"
	if err := os.WriteFile(standalonePath, []byte(standaloneDoc), 0o600); err != nil {
		t.Fatalf("write standalone: %v", err)
	}

	// Main config decoded through the same yaml.Node capture shape as upstream.
	var mainCfg c6MainConfig
	if err := yaml.Unmarshal([]byte(mainDoc), &mainCfg); err != nil {
		t.Fatalf("decode main config: %v", err)
	}
	if _, err := ParseYAMLNodeLayer(&mainCfg.Cache); err != nil {
		t.Fatalf("main node layer: %v", err)
	}
	if _, err := LoadStandaloneFile(standalonePath); err != nil {
		t.Fatalf("standalone layer: %v", err)
	}

	log, buf := setupLogger()
	res := SetupWithSources(context.Background(), *log, setupGetenv(map[string]string{
		"TUNNEL_CACHE_MAX_SIZE":  "3GiB",
		"TUNNEL_CACHE_DISK_PATH": envDir,
	}), SetupSources{
		MainCacheNode:  &mainCfg.Cache,
		CLICacheConfig: standalonePath,
	})
	defer prClose(t, res)
	if res.Disabled != "" || res.Engine == nil {
		t.Fatalf("setup failed: disabled=%q engine=%v log=%s", res.Disabled, res.Engine, buf.String())
	}
	if !res.Engine.Enabled() || !res.Engine.StoreReady() {
		t.Fatalf("engine enabled=%v ready=%v, want true/true", res.Engine.Enabled(), res.Engine.StoreReady())
	}
	cfg := res.Engine.Config()
	if cfg.MaxSize != 3<<30 {
		t.Fatalf("MaxSize = %d, want env 3GiB", cfg.MaxSize)
	}
	if cfg.DiskPath != envDir {
		t.Fatalf("DiskPath = %q, want env dir", cfg.DiskPath)
	}
	if len(cfg.Rules) != 1 || cfg.Rules[0].Name != "standalone-rule" {
		t.Fatalf("rules = %+v, want standalone layer to replace main", cfg.Rules)
	}
	if !strings.Contains(buf.String(), `"sources":"main,standalone,env"`) {
		t.Fatalf("missing ordered sources log: %s", buf.String())
	}
	if strings.Contains(buf.String(), standalonePath) || strings.Contains(buf.String(), envDir) {
		t.Fatalf("log leaked config path: %s", buf.String())
	}
}
