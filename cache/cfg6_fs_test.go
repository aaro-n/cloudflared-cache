package cache

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// C6-FS: stage-A standalone cache file selection and loading tests for
// T-CFG6-2 / CFG-006 §2.1 (docs/review/cfg006-test-plan.md §2 A).

func TestC6FSSelectConfigFile(t *testing.T) {
	cases := []struct {
		name         string
		cli          string
		env          string
		wantPath     string
		wantSelected bool
	}{
		{"C6-FS-01-unset", "", "", "", false},
		{"C6-FS-01-whitespace", " \t", "\n ", "", false},
		{"C6-FS-02-env-only", "", "/env/cache.yml", "/env/cache.yml", true},
		{"C6-FS-02-whitespace-cli", "   ", "/env/cache.yml", "/env/cache.yml", true},
		{"C6-FS-02-trim-paths", " \t ", "  /env/cache.yml  ", "/env/cache.yml", true},
		{"C6-FS-03-cli-only", "/cli/cache.yml", "", "/cli/cache.yml", true},
		{"C6-FS-03-cli-trim", "  /cli/cache.yml\n", "", "/cli/cache.yml", true},
		{"C6-FS-04-cli-over-env", "/cli/a.yml", "/env/b.yml", "/cli/a.yml", true},
		{"C6-FS-05-cli-with-empty-env", "/cli/cache.yml", "", "/cli/cache.yml", true},
		{"C6-FS-05-cli-with-blank-env", "/cli/cache.yml", "   ", "/cli/cache.yml", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path, selected := SelectConfigFile(tc.cli, tc.env)
			if path != tc.wantPath || selected != tc.wantSelected {
				t.Fatalf("SelectConfigFile(%q, %q) = (%q, %v), want (%q, %v)",
					tc.cli, tc.env, path, selected, tc.wantPath, tc.wantSelected)
			}
			if tc.wantSelected && (strings.TrimSpace(tc.wantPath) != tc.wantPath) {
				t.Fatalf("selected path %q must be trimmed", tc.wantPath)
			}
		})
	}
}

func TestC6FSLoadStandaloneFileOK(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return p
	}

	t.Run("C6-FS-03-cli-selected-file", func(t *testing.T) {
		p := write("cli.yml", "cache:\n  enabled: true\n  max_size: 1GiB\n")
		layer, err := LoadStandaloneFile(p)
		if err != nil {
			t.Fatalf("LoadStandaloneFile: %v", err)
		}
		if !layer.Enabled.Set || !layer.Enabled.Value {
			t.Fatalf("enabled not parsed: %+v", layer.Enabled)
		}
		if !layer.MaxSize.Set || int64(layer.MaxSize.Value) != 1<<30 {
			t.Fatalf("max_size not parsed: %+v", layer.MaxSize)
		}
	})

	t.Run("C6-FS-02-env-selected-empty-file", func(t *testing.T) {
		p := write("env.yml", "")
		layer, err := LoadStandaloneFile(p)
		if err != nil {
			t.Fatalf("LoadStandaloneFile(empty): %v", err)
		}
		wantEmptyLayer(t, layer)
	})

	t.Run("C6-FS-05-cache-empty-object", func(t *testing.T) {
		p := write("emptyobj.yml", "cache: {}\n")
		layer, err := LoadStandaloneFile(p)
		if err != nil {
			t.Fatalf("LoadStandaloneFile(cache: {}): %v", err)
		}
		wantEmptyLayer(t, layer)
	})
}

func TestC6FSLoadStandaloneFileErrors(t *testing.T) {
	dir := t.TempDir()

	assertUnreadable := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("want error, got nil")
		}
		if !strings.HasPrefix(err.Error(), "CFG-007: read ") {
			t.Fatalf("error must start with \"CFG-007: read \", got %q", err.Error())
		}
		if strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "secret-cache.yml") {
			t.Fatalf("error text leaks path: %q", err.Error())
		}
		reason, ok := ClassifyConfigError(err)
		if !ok || reason != DisabledConfigUnreadable {
			t.Fatalf("classification = (%v, %v), want (%v, true)", reason, ok, DisabledConfigUnreadable)
		}
	}

	t.Run("C6-FS-06-missing-cli-path", func(t *testing.T) {
		_, err := LoadStandaloneFile(filepath.Join(dir, "secret-cache.yml"))
		assertUnreadable(t, err)
	})

	t.Run("C6-FS-06-directory-is-not-regular", func(t *testing.T) {
		dirPath := filepath.Join(dir, "secret-cache.yml.d")
		if err := os.Mkdir(dirPath, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		_, err := LoadStandaloneFile(dirPath)
		assertUnreadable(t, err)
		if !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("want non-regular rejection, got %q", err.Error())
		}
	})

	t.Run("C6-FS-06-fifo-rejected-before-read", func(t *testing.T) {
		fifo := filepath.Join(dir, "secret-cache.yml.fifo")
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Skipf("mkfifo unavailable: %v", err)
		}
		_, err := LoadStandaloneFile(fifo)
		assertUnreadable(t, err)
		if !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("want non-regular rejection, got %q", err.Error())
		}
	})

	t.Run("empty-path-is-not-a-source", func(t *testing.T) {
		for _, p := range []string{"", "   "} {
			layer, err := LoadStandaloneFile(p)
			assertUnreadable(t, err)
			wantEmptyLayer(t, layer)
		}
	})

	t.Run("C6-YB-contract-invalid-yaml-is-config-invalid", func(t *testing.T) {
		p := filepath.Join(dir, "bad.yml")
		if err := os.WriteFile(p, []byte("cache:\n  enabled: [\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadStandaloneFile(p)
		if err == nil {
			t.Fatal("want CFG-007, got nil")
		}
		if strings.HasPrefix(err.Error(), "CFG-007: read ") {
			t.Fatalf("parse error must not masquerade as unreadable: %q", err.Error())
		}
		wantCFGError(t, err, "CFG-007")
		reason, ok := ClassifyConfigError(err)
		if !ok || reason != DisabledConfigInvalid {
			t.Fatalf("classification = (%v, %v), want (%v, true)", reason, ok, DisabledConfigInvalid)
		}
	})
}

func TestC6FSNoFallback(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "env-valid.yml")
	if err := os.WriteFile(envPath, []byte("cache:\n  enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cliPath := filepath.Join(dir, "cli-missing.yml")

	selected, ok := SelectConfigFile(cliPath, envPath)
	if !ok || selected != cliPath {
		t.Fatalf("selection = (%q, %v), want CLI path", selected, ok)
	}
	layer, err := LoadStandaloneFile(selected)
	if err == nil {
		t.Fatalf("want read error, got layer %+v", layer)
	}
	if !strings.HasPrefix(err.Error(), "CFG-007: read ") {
		t.Fatalf("want CFG-007 read error, got %q", err.Error())
	}
	reason, ok := ClassifyConfigError(err)
	if !ok || reason != DisabledConfigUnreadable {
		t.Fatalf("classification = (%v, %v), want config_unreadable", reason, ok)
	}
	if layer.Enabled.Set {
		t.Fatalf("must not fall back to env file content: %+v", layer)
	}

	// Prove the env candidate was valid: having it must not change the outcome.
	envLayer, err := LoadStandaloneFile(envPath)
	if err != nil {
		t.Fatalf("env candidate should be valid: %v", err)
	}
	if !envLayer.Enabled.Set || !envLayer.Enabled.Value {
		t.Fatalf("env candidate content unexpected: %+v", envLayer.Enabled)
	}
}

func TestC6FSSizeLimit(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return p
	}

	t.Run("over-limit-whitespace", func(t *testing.T) {
		p := write("big-space.yml", bytes.Repeat([]byte(" "), maxRulesBytes+1))
		_, err := LoadStandaloneFile(p)
		wantCFGError(t, err, "CFG-008")
		if strings.Contains(err.Error(), dir) {
			t.Fatalf("error text leaks path: %q", err.Error())
		}
		reason, ok := ClassifyConfigError(err)
		if !ok || reason != DisabledConfigTooLarge {
			t.Fatalf("classification = (%v, %v), want config_too_large", reason, ok)
		}
	})

	t.Run("over-limit-invalid-content", func(t *testing.T) {
		p := write("big-invalid.yml", bytes.Repeat([]byte("a"), maxRulesBytes+1))
		_, err := LoadStandaloneFile(p)
		wantCFGError(t, err, "CFG-008")
		reason, ok := ClassifyConfigError(err)
		if !ok || reason != DisabledConfigTooLarge {
			t.Fatalf("classification = (%v, %v), want config_too_large", reason, ok)
		}
	})

	t.Run("exactly-at-limit-is-accepted", func(t *testing.T) {
		p := write("at-limit.yml", bytes.Repeat([]byte(" "), maxRulesBytes))
		layer, err := LoadStandaloneFile(p)
		if err != nil {
			t.Fatalf("at-limit file: %v", err)
		}
		wantEmptyLayer(t, layer)
	})
}
