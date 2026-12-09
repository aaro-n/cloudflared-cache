package cache

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// t2Header builds an http.Header with exactly one field name and the given
// field lines. No values means the header is present but empty, which is
// distinct from a missing header (use http.Header{} for missing).
func t2Header(name string, values ...string) http.Header {
	h := make(http.Header)
	h[http.CanonicalHeaderKey(name)] = values
	return h
}

// t2With builds a base request header with the implicit AE plus one field.
func t2With(name string, values ...string) http.Header {
	h := t2Header("Accept-Encoding", "gzip")
	h[http.CanonicalHeaderKey(name)] = values
	return h
}

func t2ParseVary(t *testing.T, values ...string) []string {
	t.Helper()
	names, outcome := parseVaryNames(values)
	if outcome != varySupported {
		t.Fatalf("parseVaryNames(%q) outcome = %d, want %d (varySupported)", values, outcome, varySupported)
	}
	return names
}

func t2RequireNames(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
}

func t2Key(t *testing.T, h http.Header, names []string) variantKey {
	t.Helper()
	key, err := variantKeyFor(h, names)
	if err != nil {
		t.Fatalf("variantKeyFor(%v): unexpected error: %v", names, err)
	}
	return key
}

func t2RequireBypass(t *testing.T, want bypassReason, h http.Header, names []string) {
	t.Helper()
	key, err := variantKeyFor(h, names)
	if err == nil {
		t.Fatalf("variantKeyFor(%v) = %+v, want bypass %q", names, key, want)
	}
	if !errors.Is(err, want) {
		t.Fatalf("variantKeyFor(%v) error = %v, want %q", names, err, want)
	}
	if key != (variantKey{}) {
		t.Fatalf("variantKeyFor(%v) returned partial key %+v with error", names, key)
	}
}

// TC-C2-VARY-14: a missing request field and a present-empty field have the
// same budget but must produce different hashes.
func TestTCC2VaryMissingVsEmpty(t *testing.T) {
	names := t2ParseVary(t, "Accept-Language")
	t2RequireNames(t, names, []string{"accept-language"})

	missing := t2Key(t, t2Header("Accept-Encoding", "gzip"), names)
	empty := t2Key(t, t2With("Accept-Language", ""), names)

	if missing.size != empty.size {
		t.Fatalf("sizes differ: missing=%d, empty=%d", missing.size, empty.size)
	}
	if missing.hash == empty.hash {
		t.Fatalf("missing and present-empty produced the same hash")
	}
}

// TC-C2-VARY-15: a single field line containing a comma and two field lines
// with the same values must produce different hashes.
func TestTCC2VaryFieldLineBoundary(t *testing.T) {
	names := t2ParseVary(t, "Accept-Language")

	oneLine := t2Key(t, t2With("Accept-Language", "a,b"), names)
	twoLines := t2Key(t, t2With("Accept-Language", "a", "b"), names)

	if oneLine.size != twoLines.size {
		t.Fatalf("budget should be equal for a,b and a;b: %d vs %d", oneLine.size, twoLines.size)
	}
	if oneLine.hash == twoLines.hash {
		t.Fatalf("single line and two lines produced the same hash")
	}
}

// TC-C2-VARY-16: field-line order is part of the request semantics.
func TestTCC2VaryFieldLineOrder(t *testing.T) {
	names := t2ParseVary(t, "Accept-Language")

	ab := t2Key(t, t2With("Accept-Language", "a", "b"), names)
	ba := t2Key(t, t2With("Accept-Language", "b", "a"), names)

	if ab.hash == ba.hash {
		t.Fatalf("reordered field lines produced the same hash")
	}
}

// TC-C2-VARY-17: only a member that is exactly "*" is the wildcard; tokens
// containing "*" are ordinary field names.
func TestTCC2VaryStarExactMember(t *testing.T) {
	names, outcome := parseVaryNames([]string{"*"})
	if outcome != varyNeverStore {
		t.Fatalf("outcome = %d, want %d (varyNeverStore)", outcome, varyNeverStore)
	}
	if names != nil {
		t.Fatalf("varyNeverStore returned names %v, want nil", names)
	}

	names, outcome = parseVaryNames([]string{"x*a", "a*b"})
	if outcome != varySupported {
		t.Fatalf("outcome = %d, want %d (varySupported)", outcome, varySupported)
	}
	t2RequireNames(t, names, []string{"a*b", "x*a"})

	names, outcome = parseVaryNames([]string{"*, gzip"})
	if outcome != varyNeverStore {
		t.Fatalf("star with valid member: outcome = %d, want %d (varyNeverStore)", outcome, varyNeverStore)
	}
	if names != nil {
		t.Fatalf("star with valid member returned names %v, want nil", names)
	}
}

// TC-C2-VARY-18: an invalid non-empty member makes the whole response
// unstorable; empty members are ignored.
func TestTCC2VaryInvalidMember(t *testing.T) {
	for _, raw := range []string{"a/b", "a:b", "*, a/b", "a/b, *"} {
		names, outcome := parseVaryNames([]string{raw})
		if outcome != varyUnsupported {
			t.Fatalf("parseVaryNames(%q) outcome = %d, want %d (varyUnsupported)", raw, outcome, varyUnsupported)
		}
		if names != nil {
			t.Fatalf("parseVaryNames(%q) returned names %v, want nil", raw, names)
		}
	}

	names, outcome := parseVaryNames([]string{"", "Accept-Language", ""})
	if outcome != varySupported {
		t.Fatalf("empty members: outcome = %d, want %d (varySupported)", outcome, varySupported)
	}
	t2RequireNames(t, names, []string{"accept-language"})
}

// TC-C2-VARY-19: parseVaryNames removes an explicit Accept-Encoding, and
// variantKeyFor rejects caller-supplied names that still contain it.
func TestTCC2VaryExplicitAEDedup(t *testing.T) {
	names := t2ParseVary(t, "Accept-Encoding, Accept-Language")
	t2RequireNames(t, names, []string{"accept-language"})

	h := t2Header("Accept-Encoding", "gzip")
	h.Set("Accept-Language", "en")

	key := t2Key(t, h, names)
	// accept-encoding=20 bytes + accept-language=en=18 bytes.
	if key.size != 38 {
		t.Fatalf("size = %d, want 38 (AE counted exactly once)", key.size)
	}

	if _, err := variantKeyFor(h, []string{"accept-encoding", "accept-language"}); !errors.Is(err, bypassReasonNamesInvalid) {
		t.Fatalf("explicit AE in names: error = %v, want %q", err, bypassReasonNamesInvalid)
	}
}

// TC-C2-VARY-20: missing Vary and a legal empty list select no explicit
// dimensions; invalid syntax is unstorable.
func TestTCC2VaryResponseEmpty(t *testing.T) {
	cases := []struct {
		name        string
		values      []string
		wantOutcome varyOutcome
	}{
		{"missing", nil, varySupported},
		{"one empty line", []string{""}, varySupported},
		{"only empty members", []string{"", ""}, varySupported},
		{"invalid member", []string{"a/b"}, varyUnsupported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			names, outcome := parseVaryNames(tc.values)
			if outcome != tc.wantOutcome {
				t.Fatalf("outcome = %d, want %d", outcome, tc.wantOutcome)
			}
			if tc.wantOutcome != varySupported && names != nil {
				t.Fatalf("non-supported outcome returned names %v", names)
			}
			if tc.wantOutcome == varySupported && len(names) != 0 {
				t.Fatalf("supported empty Vary returned names %v, want none", names)
			}
		})
	}
}

// TC-C2-VARY-21: names are lowercased; values are raw bytes and case matters.
func TestTCC2VaryNameCaseValueCase(t *testing.T) {
	names := t2ParseVary(t, "ACCEPT-LANGUAGE, X-Custom")
	t2RequireNames(t, names, []string{"accept-language", "x-custom"})

	upper := t2Key(t, func() http.Header {
		h := t2With("Accept-Language", "EN")
		h.Set("X-Custom", "MiXeD")
		return h
	}(), names)
	lower := t2Key(t, func() http.Header {
		h := t2With("Accept-Language", "en")
		h.Set("X-Custom", "mixed")
		return h
	}(), names)

	if upper.hash == lower.hash {
		t.Fatalf("value case was folded into the same hash")
	}
}

// t2BudgetHeaders returns headers whose variant budget is 22 + explicitValueLen:
// accept-encoding=gzip contributes 20 bytes, and x=<value> contributes 2+len.
func t2BudgetHeaders(explicitValueLen int) (http.Header, []string) {
	h := http.Header{
		"Accept-Encoding": {"gzip"},
		"X":               {strings.Repeat("a", explicitValueLen)},
	}
	return h, []string{"x"}
}

// TC-C2-BUDGET-01: exactly 8192 bytes is allowed.
func TestTCC2BudgetExactLimit(t *testing.T) {
	h, names := t2BudgetHeaders(8192 - 22)
	key := t2Key(t, h, names)
	if key.size != 8192 {
		t.Fatalf("size = %d, want 8192", key.size)
	}
}

// TC-C2-BUDGET-02: 8193 bytes is BYPASS.
func TestTCC2BudgetOverLimit(t *testing.T) {
	h, names := t2BudgetHeaders(8193 - 22)
	t2RequireBypass(t, bypassReasonBudgetExceeded, h, names)
}

// TC-C2-BUDGET-03: missing and present-empty fields have the same budget but
// different hashes.
func TestTCC2BudgetMissingEmpty(t *testing.T) {
	names := t2ParseVary(t, "X")

	hMissing := t2Header("Accept-Encoding", "gzip")
	hEmpty := t2Header("Accept-Encoding", "gzip")
	hEmpty[http.CanonicalHeaderKey("X")] = []string{""}

	missing := t2Key(t, hMissing, names)
	empty := t2Key(t, hEmpty, names)

	if missing.size != empty.size {
		t.Fatalf("sizes differ: missing=%d, empty=%d", missing.size, empty.size)
	}
	if missing.hash == empty.hash {
		t.Fatalf("missing and present-empty produced the same hash")
	}
}

// TC-C2-BUDGET-04: the AE budget uses the canonical value, not raw input bytes.
func TestTCC2BudgetCanonicalAE(t *testing.T) {
	h := t2Header("Accept-Encoding", "gzip,, ")
	key := t2Key(t, h, nil)
	if key.size != 20 {
		t.Fatalf("size = %d, want 20 (name accept-encoding + '=' + canonical gzip)", key.size)
	}
}

// TC-C2-BUDGET-05: over-budget returns a static reason and no partial key.
func TestTCC2BudgetNoKeyOnOverflow(t *testing.T) {
	h, names := t2BudgetHeaders(8193 - 22)
	key, err := variantKeyFor(h, names)
	if !errors.Is(err, bypassReasonBudgetExceeded) {
		t.Fatalf("error = %v, want %q", err, bypassReasonBudgetExceeded)
	}
	if key != (variantKey{}) {
		t.Fatalf("returned partial key %+v with error", key)
	}
}

// TC-C2-AE-01: T2a maps P3 Accept-Encoding errors to static bypass reasons.
func TestTCC2VariantKeyAcceptEncodingErrors(t *testing.T) {
	cases := []struct {
		name string
		h    http.Header
		want bypassReason
	}{
		{"missing", http.Header{}, bypassReasonAEInvalid},
		{"empty value", t2Header("Accept-Encoding", ""), bypassReasonAEInvalid},
		{"multi-field", http.Header{"Accept-Encoding": {"gzip", "br"}}, bypassReasonAEInvalid},
		{"invalid syntax", t2Header("Accept-Encoding", "gzip;q=2"), bypassReasonAEInvalid},
		{"duplicate token", t2Header("Accept-Encoding", "gzip, gzip"), bypassReasonAEInvalid},
		{"ae budget", t2Header("Accept-Encoding", strings.Repeat("a", 1<<20)), bypassReasonBudgetExceeded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t2RequireBypass(t, tc.want, tc.h, nil)
		})
	}
}

// TC-C2-RES-01: a huge non-AE value is rejected by the budget before any
// join string is built. Allocation measurement is left to a benchmark.
func TestTCC2ResourceLargeNonAE(t *testing.T) {
	h := t2Header("Accept-Encoding", "gzip")
	h[http.CanonicalHeaderKey("X")] = []string{strings.Repeat("a", 1<<20)}
	t2RequireBypass(t, bypassReasonBudgetExceeded, h, []string{"x"})
}

// TC-C2-RES-02: a huge AE token is rejected without a proportional allocation;
// the budget reason wins over the generic AE-invalid reason.
func TestTCC2ResourceLargeAE(t *testing.T) {
	h := t2Header("Accept-Encoding", strings.Repeat("a", 1<<20))
	t2RequireBypass(t, bypassReasonBudgetExceeded, h, nil)
}
