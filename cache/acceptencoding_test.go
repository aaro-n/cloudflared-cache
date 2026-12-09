package cache

import (
	"strconv"
	"strings"
	"testing"
)

// parseAE parses Accept-Encoding values that must be accepted and returns the
// parsed form. Any error fails the test with the expected-vs-actual directive
// set, so unimplemented behavior can never look like a successful parse.
func parseAE(t *testing.T, values ...string) acceptEncoding {
	t.Helper()
	ae, err := parseAcceptEncoding(values)
	if err != nil {
		t.Fatalf("parseAcceptEncoding(%q): unexpected error: %v", values, err)
	}
	return ae
}

// requireBypass asserts that the input is rejected with a parse error. The
// error means "cache BYPASS" for the caller; it does not mean the HTTP request
// is rejected.
func requireBypass(t *testing.T, values ...string) {
	t.Helper()
	if _, err := parseAcceptEncoding(values); err == nil {
		t.Fatalf("parseAcceptEncoding(%q) = nil error, want BYPASS error", values)
	}
}

// requireDirectives asserts the exact directive set (count, tokens and
// qvalues). Order is deliberately not asserted: D42 canonicalization, not
// parsing order, defines key equivalence.
func requireDirectives(t *testing.T, ae acceptEncoding, want ...acceptEncodingDirective) {
	t.Helper()
	if len(ae.directives) != len(want) {
		t.Fatalf("directive count = %d (%s), want %d (%s)",
			len(ae.directives), formatDirectives(ae.directives), len(want), formatDirectives(want))
	}
	got := make(map[string]uint16, len(ae.directives))
	for _, d := range ae.directives {
		if _, dup := got[d.token]; dup {
			t.Fatalf("duplicate token %q in parsed directives %s", d.token, formatDirectives(ae.directives))
		}
		got[d.token] = d.q
	}
	for _, w := range want {
		q, ok := got[w.token]
		if !ok {
			t.Fatalf("token %q missing; parsed directives = %s", w.token, formatDirectives(ae.directives))
		}
		if q != w.q {
			t.Fatalf("token %q q = %d, want %d; parsed directives = %s", w.token, q, w.q, formatDirectives(ae.directives))
		}
	}
}

// requireCanonical renders the canonical form and rejects an empty result, so
// two empty strings can never satisfy an equality assertion.
func requireCanonical(t *testing.T, ae acceptEncoding) string {
	t.Helper()
	canonical := canonicalAcceptEncoding(ae)
	if canonical == "" {
		t.Fatalf("canonicalAcceptEncoding(%s) = empty string, want a non-empty canonical form", formatDirectives(ae.directives))
	}
	return canonical
}

func formatDirectives(directives []acceptEncodingDirective) string {
	if len(directives) == 0 {
		return "[]"
	}
	var b strings.Builder
	b.WriteByte('[')
	for i, d := range directives {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(d.token)
		b.WriteString(";q=")
		b.WriteString(strconv.Itoa(int(d.q)))
	}
	b.WriteByte(']')
	return b.String()
}

// TC-C1-AE-01: gzip and gzip;q=1 normalize to the same directive and key.
func TestTCC1AE01QValueNormalized(t *testing.T) {
	implicit := parseAE(t, "gzip")
	explicit := parseAE(t, "gzip;q=1")

	requireDirectives(t, implicit, acceptEncodingDirective{token: "gzip", q: 1000})
	requireDirectives(t, explicit, acceptEncodingDirective{token: "gzip", q: 1000})

	implicitCanonical := requireCanonical(t, implicit)
	explicitCanonical := requireCanonical(t, explicit)
	if implicitCanonical != explicitCanonical {
		t.Fatalf("canonical keys differ: %q vs %q", implicitCanonical, explicitCanonical)
	}
}

// TC-C1-AE-02: qvalues are part of the variant key; order must not erase them.
func TestTCC1AE02OrderAndQDistinct(t *testing.T) {
	a := parseAE(t, "gzip;q=1, br;q=0.5")
	b := parseAE(t, "gzip;q=0.5, br;q=1")

	requireDirectives(t, a,
		acceptEncodingDirective{token: "gzip", q: 1000},
		acceptEncodingDirective{token: "br", q: 500},
	)
	requireDirectives(t, b,
		acceptEncodingDirective{token: "gzip", q: 500},
		acceptEncodingDirective{token: "br", q: 1000},
	)

	canonicalA := requireCanonical(t, a)
	canonicalB := requireCanonical(t, b)
	if canonicalA == canonicalB {
		t.Fatalf("canonical keys must differ, both %q", canonicalA)
	}
}

// TC-C1-AE-03: directive order must not change the canonical key.
func TestTCC1AE03OrderIndependent(t *testing.T) {
	a := parseAE(t, "gzip, identity")
	b := parseAE(t, "identity, gzip")

	requireDirectives(t, a,
		acceptEncodingDirective{token: "gzip", q: 1000},
		acceptEncodingDirective{token: "identity", q: 1000},
	)
	requireDirectives(t, b,
		acceptEncodingDirective{token: "gzip", q: 1000},
		acceptEncodingDirective{token: "identity", q: 1000},
	)

	canonicalA := requireCanonical(t, a)
	canonicalB := requireCanonical(t, b)
	if canonicalA != canonicalB {
		t.Fatalf("canonical keys differ: %q vs %q", canonicalA, canonicalB)
	}
}

// TC-C1-AE-04: identity is not equivalent to gzip;q=0.
func TestTCC1AE04IdentityVsQZero(t *testing.T) {
	identity := parseAE(t, "identity")
	qZero := parseAE(t, "gzip;q=0")

	requireDirectives(t, identity, acceptEncodingDirective{token: "identity", q: 1000})
	requireDirectives(t, qZero, acceptEncodingDirective{token: "gzip", q: 0})

	identityCanonical := requireCanonical(t, identity)
	qZeroCanonical := requireCanonical(t, qZero)
	if identityCanonical == qZeroCanonical {
		t.Fatalf("identity and gzip;q=0 must differ, both %q", identityCanonical)
	}
}

// TC-C1-AE-05: duplicate tokens, conflicting qvalues and malformed syntax must
// produce a BYPASS error, not a guessed representation.
func TestTCC1AE05InvalidOrConflictBypass(t *testing.T) {
	cases := []string{
		"gzip, gzip",           // duplicate token
		"gzip;q=0.5, gzip;q=1", // conflicting qvalues
		"gzip;q=abc",           // non-numeric qvalue
		"gzip;q=2",             // qvalue out of range
		"gzip;",                // malformed parameter
	}
	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			requireBypass(t, raw)
		})
	}
}

// Wildcard must stay a directive of its own and must not be expanded into the
// concrete codings that happen to be listed (D42; RFC 9110 §12.5.3).
func TestTCC1AEWildcardPreserved(t *testing.T) {
	ae := parseAE(t, "*, br")

	requireDirectives(t, ae,
		acceptEncodingDirective{token: "*", q: 1000},
		acceptEncodingDirective{token: "br", q: 1000},
	)

	canonical := requireCanonical(t, ae)
	if !strings.Contains(canonical, "*") {
		t.Fatalf("canonical %q dropped the wildcard directive", canonical)
	}
}

// Coding tokens and the q parameter name are case-insensitive (RFC 9110
// §5.6.6 parameter names, §12.5.3 codings); normalized tokens are lowercase.
func TestTCC1AECaseInsensitive(t *testing.T) {
	ae := parseAE(t, "GZip;Q=0.5, BR")

	requireDirectives(t, ae,
		acceptEncodingDirective{token: "gzip", q: 500},
		acceptEncodingDirective{token: "br", q: 1000},
	)
}

// OWS is allowed around ";" but not around "=": "q = 0" does not match the
// Accept-Encoding weight grammar (RFC 9110 §12.5.3).
func TestTCC1AEOptionalWhitespace(t *testing.T) {
	valid := []string{
		"gzip ; q=0.5",
		"gzip; q=0.5",
		" gzip;q=0.5 ",
	}
	for _, raw := range valid {
		t.Run(raw, func(t *testing.T) {
			ae := parseAE(t, raw)
			requireDirectives(t, ae, acceptEncodingDirective{token: "gzip", q: 500})
		})
	}

	t.Run("space around equals", func(t *testing.T) {
		requireBypass(t, "gzip;q = 0")
	})
}

// qvalue grammar: "0"/"1" with at most three fractional digits (RFC 9110
// §12.4.2). Values are normalized to thousandths.
func TestTCC1AEQValueValid(t *testing.T) {
	cases := []struct {
		raw  string
		want uint16
	}{
		{"gzip;q=0", 0},
		{"gzip;q=0.", 0},
		{"gzip;q=1.", 1000},
		{"gzip;q=1.000", 1000},
		{"gzip;q=0.001", 1},
		{"gzip;q=0.999", 999},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			ae := parseAE(t, tc.raw)
			requireDirectives(t, ae, acceptEncodingDirective{token: "gzip", q: tc.want})
		})
	}
}

// Out-of-grammar qvalues must BYPASS rather than be truncated or clamped.
func TestTCC1AEQValueInvalid(t *testing.T) {
	cases := []string{
		"gzip;q=1.001",  // above the three-fraction limit
		"gzip;q=0.1234", // four fractional digits
		"gzip;q=0.0000", // four fractional digits, all zero
		"gzip;q=1.0000", // four fractional digits, all zero
		"gzip;q=2",      // above 1
		"gzip;q=-1",     // negative
	}
	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			requireBypass(t, raw)
		})
	}
}

// Accept-Encoding allows only the q weight parameter; any other parameter is
// unknown and must BYPASS instead of being ignored (PD-03 residual policy).
func TestTCC1AEUnknownParamBypass(t *testing.T) {
	cases := []string{
		"gzip;foo=bar",
		"gzip;q=0.5;foo=bar",
	}
	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			requireBypass(t, raw)
		})
	}
}

// Repeating a token is BYPASS whether the qvalue agrees or conflicts; the
// parser must not silently keep the first or last occurrence.
func TestTCC1AEDuplicateTokenBypass(t *testing.T) {
	cases := []string{
		"gzip, gzip",             // same implicit q
		"gzip;q=1, gzip;q=1",     // same explicit q
		"gzip;q=0.5, gzip;q=1",   // conflicting qvalues
		"GZIP, gzip",             // duplicate after lowercasing
		"Gzip;q=0.5, gzip;q=0.5", // duplicate after lowercasing, same q
	}
	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			requireBypass(t, raw)
		})
	}
}

// RFC 9110 §5.6.1.2 requires receivers to ignore a reasonable number of empty
// list elements. No project-level count limit is introduced here; the input
// bytes are already bounded by the transport (see P0.1).
func TestTCC1AEEmptyListElements(t *testing.T) {
	t.Run("ignored", func(t *testing.T) {
		cases := []struct {
			raw  string
			want []acceptEncodingDirective
		}{
			{"gzip,,br", []acceptEncodingDirective{
				{token: "gzip", q: 1000},
				{token: "br", q: 1000},
			}},
			{",gzip", []acceptEncodingDirective{
				{token: "gzip", q: 1000},
			}},
			{"gzip,", []acceptEncodingDirective{
				{token: "gzip", q: 1000},
			}},
		}
		for _, tc := range cases {
			t.Run(tc.raw, func(t *testing.T) {
				ae := parseAE(t, tc.raw)
				requireDirectives(t, ae, tc.want...)
			})
		}
	})

	t.Run("no directives left", func(t *testing.T) {
		for _, raw := range []string{"", ",", ",,,", " , "} {
			t.Run(raw, func(t *testing.T) {
				requireBypass(t, raw)
			})
		}
	})
}

// Multi-field Accept-Encoding is not implemented at this stage: any count other
// than a single field value is BYPASS (PD-13/E-004 own the merge semantics).
// These values are never concatenated here.
func TestTCC1AEMultiFieldBypass(t *testing.T) {
	cases := [][]string{
		{},
		{"gzip", "br"},
		{"gzip", ""},
		{"", ""},
	}
	for _, values := range cases {
		t.Run(strings.Join(values, "|"), func(t *testing.T) {
			requireBypass(t, values...)
		})
	}
}

// TC-C1-AE-17: OWS is exactly SP / HTAB (RFC 9110 §5.6.3). Other whitespace
// characters are not OWS, even though Go's unicode-aware trimming would treat
// them as space, and must not make an invalid parameter valid.
func TestTCC1AEWhitespaceOnlySPHTAB(t *testing.T) {
	t.Run("accepted", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
			want []acceptEncodingDirective
		}{
			{
				name: "tab after semicolon",
				raw:  "gzip;\tq=0.5",
				want: []acceptEncodingDirective{{token: "gzip", q: 500}},
			},
			{
				name: "tab around semicolon",
				raw:  "gzip\t;\tq=0.5",
				want: []acceptEncodingDirective{{token: "gzip", q: 500}},
			},
			{
				name: "tab around comma",
				raw:  "gzip\t,\tbr",
				want: []acceptEncodingDirective{{token: "gzip", q: 1000}, {token: "br", q: 1000}},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ae := parseAE(t, tc.raw)
				requireDirectives(t, ae, tc.want...)
			})
		}
	})

	t.Run("not OWS", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
		}{
			{"nbsp", "gzip;\u00a0q=0.5"},
			{"em space", "gzip;\u2003q=0.5"},
			{"ideographic space", "gzip;\u3000q=0.5"},
			{"vertical tab", "gzip;\vq=0.5"},
			{"form feed", "gzip;\fq=0.5"},
			{"carriage return", "gzip;\rq=0.5"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				requireBypass(t, tc.raw)
			})
		}
	})
}

// TC-C1-AE-18: codings are ASCII tokens (RFC 9110 §5.6.2). Tokens containing
// non-ASCII bytes or non-tchar punctuation must BYPASS; valid tchar stays valid.
func TestTCC1AETokenASCII(t *testing.T) {
	t.Run("valid tchar", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
		}{
			{"symbols", "x!#$%&'+-.^_`|~9"},
			{"hyphen", "x-gzip"},
			{"digits", "zstd2"},
			{"embedded star", "a*b"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ae := parseAE(t, tc.raw)
				requireDirectives(t, ae, acceptEncodingDirective{token: strings.ToLower(tc.raw), q: 1000})
			})
		}
	})

	// "*" alone is the wildcard; "*" inside a token is an ordinary tchar.
	t.Run("wildcard stays separate", func(t *testing.T) {
		ae := parseAE(t, "*, a*b")
		requireDirectives(t, ae,
			acceptEncodingDirective{token: "*", q: 1000},
			acceptEncodingDirective{token: "a*b", q: 1000},
		)
	})

	t.Run("invalid token", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
		}{
			{"latin-1", "gz\u00efp"},
			{"cjk", "\u538b\u7f29"},
			{"slash", "a/b"},
			{"colon", "a:b"},
			{"at sign", "a@b"},
			{"parentheses", "gzip(x)"},
			{"dquote", "\"gzip\""},
			{"space inside", "x gzip"},
			{"backslash", "x\\gzip"},
			{"nul", "gzip\x00"},
			{"control", "gzip\x01"},
			{"delete", "gzip\x7f"},
			{"empty coding", ";q=1"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				requireBypass(t, tc.raw)
			})
		}
	})
}

// TC-C1-AE-19: the AE dimension of the variant budget counts
// len("accept-encoding") + 1 + len(normalizedAE). Exactly 8192 bytes is
// allowed; one more byte is BYPASS. P3 enforces only this dimension; the full
// Vary budget (dedupe, sort, merge) is T2.
func TestTCC1AEBudgetBoundary(t *testing.T) {
	t.Run("exact limit allowed", func(t *testing.T) {
		token := strings.Repeat("a", maxVariantSize-acceptEncodingNameAndEq)
		ae := parseAE(t, token)
		requireDirectives(t, ae, acceptEncodingDirective{token: token, q: qFull})
	})

	t.Run("one byte over bypass", func(t *testing.T) {
		token := strings.Repeat("a", maxVariantSize-acceptEncodingNameAndEq+1)
		requireBypass(t, token)
	})

	t.Run("comma is counted", func(t *testing.T) {
		// The two tokens fit the budget without a separator; the single ','
		// between them pushes the AE dimension one byte over the limit.
		first := strings.Repeat("a", 4000)
		second := strings.Repeat("b", maxVariantSize-acceptEncodingNameAndEq-4000)
		requireBypass(t, first+","+second)
	})

	t.Run("suffix length matches canonical", func(t *testing.T) {
		for _, q := range []uint16{0, 1, 10, 50, 100, 500, 999, qFull} {
			ae := acceptEncoding{directives: []acceptEncodingDirective{{token: "x", q: q}}}
			want := acceptEncodingNameAndEq + len(canonicalAcceptEncoding(ae))
			got := acceptEncodingNameAndEq + len("x") + qSuffixLen(q)
			if got != want {
				t.Fatalf("q=%d: budget length = %d, canonical length = %d", q, got, want)
			}
		}
	})

	t.Run("q suffix counted at boundary", func(t *testing.T) {
		suffix := qSuffixLen(1) // ";q=0.001"
		token := strings.Repeat("a", maxVariantSize-acceptEncodingNameAndEq-suffix)
		ae := parseAE(t, token+";q=0.001")
		requireDirectives(t, ae, acceptEncodingDirective{token: token, q: 1})
		requireBypass(t, token+"a;q=0.001")
	})

	t.Run("ows and q in multi-token length", func(t *testing.T) {
		ae := parseAE(t, "a\t,\tb;q=0.5")
		requireDirectives(t, ae,
			acceptEncodingDirective{token: "a", q: qFull},
			acceptEncodingDirective{token: "b", q: 500},
		)
		canonical := requireCanonical(t, ae)
		want := acceptEncodingNameAndEq + len("a") + 1 + len("b") + qSuffixLen(500)
		if got := acceptEncodingNameAndEq + len(canonical); got != want {
			t.Fatalf("budget length = %d, want %d (canonical %q)", got, want, canonical)
		}
	})
}

// TC-C1-AE-20: every thousandth q in 0..1000 must have a canonical suffix whose
// byte length matches the budget accounting, and the canonical form must
// round-trip back to the same q.
func TestTCC1AEQValueExhaustive(t *testing.T) {
	for q := uint16(0); q <= qFull; q++ {
		ae := acceptEncoding{directives: []acceptEncodingDirective{{token: "x", q: q}}}
		canonical := canonicalAcceptEncoding(ae)

		want := acceptEncodingNameAndEq + len("x") + qSuffixLen(q)
		if got := acceptEncodingNameAndEq + len(canonical); got != want {
			t.Fatalf("q=%d: budget length = %d, canonical length = %d (%q)", q, got, want, canonical)
		}

		parsed := parseAE(t, canonical)
		if len(parsed.directives) != 1 {
			t.Fatalf("q=%d: canonical %q parsed %d directives", q, canonical, len(parsed.directives))
		}
		if got := parsed.directives[0]; got.token != "x" || got.q != q {
			t.Fatalf("q=%d: canonical %q round-trip = %+v", q, canonical, got)
		}
	}
}
