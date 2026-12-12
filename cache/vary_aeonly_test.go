package cache

import (
	"testing"
)

func TestT4AVariantHashVersionV2(t *testing.T) {
	if variantHashVersionString != "v2" {
		t.Fatalf("variantHashVersionString = %q, want v2", variantHashVersionString)
	}
	if string(variantHashVersion) != variantHashVersionString {
		t.Fatalf("variantHashVersion = %q, want %q", variantHashVersion, variantHashVersionString)
	}
	if baseKeyVersion != "v2" {
		t.Fatalf("baseKeyVersion = %q, want v2", baseKeyVersion)
	}
}

func TestT4AParseVaryNamesAEOnly(t *testing.T) {
	cases := []struct {
		name        string
		values      []string
		wantOutcome varyOutcome
	}{
		{"missing", nil, varySupported},
		{"empty line", []string{""}, varySupported},
		{"only empty members", []string{"", ""}, varySupported},
		{"explicit ae", []string{"Accept-Encoding"}, varySupported},
		{"explicit ae case", []string{"ACCEPT-ENCODING"}, varySupported},
		{"accept language", []string{"Accept-Language"}, varyUnsupported},
		{"x custom", []string{"X-Custom"}, varyUnsupported},
		{"ae plus language", []string{"Accept-Encoding, Accept-Language"}, varyUnsupported},
		{"multiple lines", []string{"Accept-Encoding", "Accept-Language"}, varyUnsupported},
		{"star", []string{"*"}, varyNeverStore},
		{"invalid", []string{"a/b"}, varyUnsupported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			names, outcome := parseVaryNamesAEOnly(tc.values)
			if outcome != tc.wantOutcome {
				t.Fatalf("outcome = %d, want %d", outcome, tc.wantOutcome)
			}
			if names != nil && len(names) != 0 {
				t.Fatalf("AE-only parser returned names %v", names)
			}
		})
	}
}
