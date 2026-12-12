package cache

import (
	"strings"
	"testing"
)

func TestT4EMinFreeBytesDefaultAndValidation(t *testing.T) {
	if got := DefaultConfig().MinFreeBytes; got != 0 {
		t.Fatalf("default MinFreeBytes = %d, want 0", got)
	}
	cfg := DefaultConfig()
	cfg.MinFreeBytes = -1
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "min_free_bytes") {
		t.Fatalf("negative MinFreeBytes error = %v", err)
	}
	cfg.MinFreeBytes = 0
	if err := cfg.Validate(); err != nil {
		t.Fatalf("zero MinFreeBytes rejected: %v", err)
	}
	cfg.MinFreeBytes = 1
	if err := cfg.Validate(); err != nil {
		t.Fatalf("positive MinFreeBytes rejected: %v", err)
	}
}

func TestT4EMinFreeBytesFromEnv(t *testing.T) {
	env := map[string]string{"TUNNEL_CACHE_MIN_FREE_BYTES": "5MiB"}
	cfg, err := FromEnv(func(key string) string { return env[key] })
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if cfg.MinFreeBytes != 5<<20 {
		t.Fatalf("MinFreeBytes = %d, want %d", cfg.MinFreeBytes, int64(5)<<20)
	}
}

func TestT4EMinFreeBytesFromYAML(t *testing.T) {
	cfg, err := ParseYAMLConfig([]byte("cache:\n  min_free_bytes: 5MiB\n"))
	if err != nil {
		t.Fatalf("ParseYAMLConfig: %v", err)
	}
	if cfg.MinFreeBytes != 5<<20 {
		t.Fatalf("MinFreeBytes = %d, want %d", cfg.MinFreeBytes, int64(5)<<20)
	}
}

func TestT4EMinFreeBytesLayer(t *testing.T) {
	layer, err := ParseYAMLLayer([]byte("cache:\n  min_free_bytes: 5MiB\n"))
	if err != nil {
		t.Fatalf("ParseYAMLLayer: %v", err)
	}
	if !layer.MinFreeBytes.Set {
		t.Fatal("MinFreeBytes not marked set")
	}
	if got := int64(layer.MinFreeBytes.Value); got != 5<<20 {
		t.Fatalf("layer MinFreeBytes = %d, want %d", got, int64(5)<<20)
	}
}
