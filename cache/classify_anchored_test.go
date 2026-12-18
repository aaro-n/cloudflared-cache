package cache

// P3 cleanup: error classification must use the first error segment and an
// anchored requirement code. A rule name or config value equal to "CFG-004" or
// "CFG-008" must not change the disable reason.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassifyConfigErrorAnchored(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		reason DisabledReason
		ok     bool
	}{
		{"nil", nil, "", false},
		{"cf005", errors.New("CFG-005: max_size must be > 0"), DisabledConfigInvalid, true},
		{"cf008", errors.New("CFG-008: rules file is 5 bytes"), DisabledConfigTooLarge, true},
		{"cf004", errors.New("CFG-004: only one of a, b may be set"), DisabledConfigConflict, true},
		{"cf003", errors.New("CFG-003: invalid rules JSON"), DisabledConfigInvalid, true},
		{"admin", errors.New(`ADMIN-001: admin listen "0.0.0.0:8080" is not loopback and no token_file is set`), DisabledConfigInvalid, true},
		{"unreadable_not_exist", fmt.Errorf("CFG-007: read rules file %q: %w", "x", fs.ErrNotExist), DisabledConfigUnreadable, true},
		{"unreadable_text", errors.New(`CFG-007: read rules file "x": permission denied`), DisabledConfigUnreadable, true},
		{"invalid_yaml", errors.New("CFG-007: invalid YAML config: bad"), DisabledConfigInvalid, true},
		{"unknown", errors.New("boom"), "", false},

		// The code appears only inside a quoted value: must not hijack.
		{"rule_name_cfg004", errors.New(`CFG-005: rule "CFG-004" has invalid host "x"`), DisabledConfigInvalid, true},
		{"rule_name_cfg008", errors.New(`CFG-005: rule "CFG-008" has invalid host "x"`), DisabledConfigInvalid, true},
		{"durability_value_cfg004", errors.New(`CFG-005: invalid durability "CFG-004" (want none|meta|full)`), DisabledConfigInvalid, true},

		// Multi-error: the first segment decides.
		{"multi_first_cf005", errors.New(`CFG-005: rule "CFG-004" has invalid host "x"; CFG-008: rules file is 5 bytes`), DisabledConfigInvalid, true},
		{"multi_first_cf008", errors.New(`CFG-008: rules file is 5 bytes; CFG-005: max_size must be > 0`), DisabledConfigTooLarge, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason, ok := ClassifyConfigError(tc.err)
			if ok != tc.ok || reason != tc.reason {
				t.Fatalf("got (%q, %v), want (%q, %v)", reason, ok, tc.reason, tc.ok)
			}
		})
	}
}

// TestSetupRuleNameDoesNotHijackReason is an end-to-end check that a rule named
// CFG-004 or CFG-008 still disables the cache with reason=config_invalid.
func TestSetupRuleNameDoesNotHijackReason(t *testing.T) {
	t.Setenv("TUNNEL_CACHE_SAMPLE", "")

	for _, name := range []string{"CFG-004", "CFG-008"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "cache.yaml")
			yaml := "cache:\n" +
				"  enabled: true\n" +
				"  rules:\n" +
				"    - name: " + name + "\n" +
				"      match:\n" +
				"        path_prefixes: [\"/x/\"]\n" +
				"        hosts: [\"bad host\"]\n"
			if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
				t.Fatalf("write cache config: %v", err)
			}

			log, buf := setupLogger()
			res := Setup(context.Background(), *log, setupGetenv(map[string]string{
				"CLOUDFLARED_CACHE_CONFIG": path,
			}))
			if res.Disabled != DisabledConfigInvalid {
				t.Fatalf("reason=%q, want %q", res.Disabled, DisabledConfigInvalid)
			}

			out := buf.String()
			if !strings.Contains(out, `"reason":"config_invalid"`) {
				t.Fatalf("missing config_invalid WARN: %s", out)
			}
			if strings.Contains(out, `"reason":"config_conflict"`) || strings.Contains(out, `"reason":"config_too_large"`) {
				t.Fatalf("value-hijacked reason: %s", out)
			}
			if !strings.Contains(out, `"field":"rules"`) {
				t.Fatalf("field must be rules: %s", out)
			}
		})
	}
}
