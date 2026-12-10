package cache

import (
	"os"
	"strings"
	"testing"
	"time"
)

func baseRule() Rule {
	ttl := 5 * time.Minute
	return Rule{
		Name:         "r",
		Hosts:        []string{"*"},
		PathPrefixes: []string{"/assets/"},
		Methods:      []string{"GET", "HEAD"},
		Enabled:      true,
		TTL:          &ttl,
	}
}

func TestDefaultConfigValidate(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatalf("default config should validate: %v", err)
	}
}

func TestValidateEnabledRequiresRules(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "no rules") {
		t.Fatalf("want no rules error, got %v", err)
	}
}

func TestValidateMaxObjectTooLarge(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxObjectSize = cfg.MaxSize + 1
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "max_object_size") {
		t.Fatalf("want max_object_size error, got %v", err)
	}
}

func TestValidateAdminNonLoopbackRequiresToken(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Admin.Enabled = true
	cfg.Admin.Listen = "0.0.0.0:8080"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "ADMIN-001") {
		t.Fatalf("want ADMIN-001 error, got %v", err)
	}
	cfg.Admin.Listen = "127.0.0.1:8080"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("loopback admin should validate: %v", err)
	}
}

func TestValidateAdminTokenFileUnreadable(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Admin.Enabled = true
	cfg.Admin.TokenFile = "/nonexistent/cache-token"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "token_file") {
		t.Fatalf("want token_file error, got %v", err)
	}
}

func TestValidateProbeSchedulerEnum(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Probe.Scheduler = "random"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "probe scheduler") {
		t.Fatalf("want probe scheduler error, got %v", err)
	}
	cfg.Probe.Scheduler = "edf"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("edf scheduler should validate: %v", err)
	}
}

func TestValidateProbeRequiresCache(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Probe.Enabled = true
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "probe.enabled requires cache.enabled") {
		t.Fatalf("want probe/cache error, got %v", err)
	}
}

func TestValidateDuplicateRuleNames(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	a, b := baseRule(), baseRule()
	cfg.Rules = []Rule{a, b}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate rule name") {
		t.Fatalf("want duplicate error, got %v", err)
	}
}

func TestValidateRuleNeedsPath(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	r := baseRule()
	r.PathPrefixes = nil
	r.Paths = nil
	cfg.Rules = []Rule{r}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "path_prefixes or paths") {
		t.Fatalf("want path error, got %v", err)
	}
}

func TestValidateRuleHosts(t *testing.T) {
	validHosts := []string{
		"*",
		"example.com",
		"Example.COM",
		"example.com:1",
		"example.com:443",
		"example.com:65535",
		"127.0.0.1:8080",
		"[2001:db8::1]:443",
		"[::1]",
	}
	for _, host := range validHosts {
		t.Run("valid/"+host, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Enabled = true
			r := baseRule()
			r.Hosts = []string{host}
			cfg.Rules = []Rule{r}
			if err := cfg.Validate(); err != nil {
				t.Fatalf("host %q should be valid: %v", host, err)
			}
		})
	}

	invalidHosts := []string{
		"*.example.com",
		"example.com:abc",
		"example.com:+80",
		"example.com:0",
		"example.com:65536",
		"https://example.com",
		"example.com/path",
		"bad host",
		"-bad.example",
		"bad..example",
	}
	for _, host := range invalidHosts {
		t.Run("invalid/"+host, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Enabled = true
			r := baseRule()
			r.Hosts = []string{host}
			cfg.Rules = []Rule{r}
			if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "host") {
				t.Fatalf("host %q should be rejected, got %v", host, err)
			}
		})
	}
}

func TestValidateRejectsUnsupportedMethod(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	r := baseRule()
	r.Methods = []string{"POST"}
	cfg.Rules = []Rule{r}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("want method error, got %v", err)
	}
}

func TestValidateRuleRequestHeaders(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Enabled = true
		r := baseRule()
		r.RequestHeaders = map[string]string{"X-Mode": "edge", "Accept-Language": "en"}
		cfg.Rules = []Rule{r}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("valid request_headers should validate: %v", err)
		}
	})

	t.Run("invalid name", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Enabled = true
		r := baseRule()
		r.RequestHeaders = map[string]string{"Bad Header": "x"}
		cfg.Rules = []Rule{r}
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "request_headers") {
			t.Fatalf("want request_headers error, got %v", err)
		}
	})

	t.Run("duplicate case-insensitive name", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Enabled = true
		r := baseRule()
		r.RequestHeaders = map[string]string{"X-Mode": "edge", "x-mode": "edge"}
		cfg.Rules = []Rule{r}
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate request_headers") {
			t.Fatalf("want duplicate request_headers error, got %v", err)
		}
	})
}

func TestValidateInvalidDurability(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Durability = "sometimes"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "durability") {
		t.Fatalf("want durability error, got %v", err)
	}
}

func TestValidateAssumePublicMediaRequiresAnonymousOnly(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	r := baseRule()
	r.AssumePublicMedia = true
	r.AnonymousOnly = false
	cfg.Rules = []Rule{r}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "assume_public_media requires anonymous_only") {
		t.Fatalf("want media/anonymous error, got %v", err)
	}
}

func TestValidateAdminTokenFilePermissions(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/token"
	if err := os.WriteFile(path, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.Admin.Enabled = true
	cfg.Admin.Listen = "127.0.0.1:8080"
	cfg.Admin.TokenFile = path
	if err := cfg.Validate(); err != nil {
		t.Fatalf("0600 token should validate: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("want permission error, got %v", err)
	}
}

func TestIsLoopbackListen(t *testing.T) {
	tests := map[string]bool{
		"127.0.0.1:8080": true,
		"localhost:8080": true,
		"[::1]:8080":     true,
		"0.0.0.0:8080":   false,
		":8080":          false,
		"10.0.0.1:8080":  false,
	}
	for in, want := range tests {
		if got := isLoopbackListen(in); got != want {
			t.Fatalf("isLoopbackListen(%q)=%v want %v", in, got, want)
		}
	}
}
