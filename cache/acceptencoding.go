package cache

import (
	"errors"
	"sort"
	"strings"
)

// Variant budget (frozen 2026-12-08, docs/architecture.md §5.1):
//
//	variant_size = sum(len(lowercase_header_name) + 1 + len(normalized_value))
//
// P3 only enforces the implicit Accept-Encoding dimension. The full Vary
// budget (dedupe, sort, merge with explicit Vary headers) belongs to T2.
const (
	maxVariantSize           = 8192
	acceptEncodingHeaderName = "accept-encoding"
	acceptEncodingNameAndEq  = len(acceptEncodingHeaderName) + 1 // name + '='
	qFull                    = uint16(1000)                      // q=1, omitted from the canonical form
)

var (
	errAcceptEncodingMalformed  = errors.New("cache: malformed Accept-Encoding")
	errAcceptEncodingDuplicate  = errors.New("cache: duplicate Accept-Encoding token")
	errAcceptEncodingTooLarge   = errors.New("cache: Accept-Encoding exceeds the variant budget")
	errAcceptEncodingMultiField = errors.New("cache: multi-field Accept-Encoding is not supported")
)

// acceptEncoding is the minimal parsed form of request Accept-Encoding needed
// by D42. It keeps the negotiated directives (token + q) so later stages can
// build variant keys and evaluate Content-Encoding acceptability without
// re-parsing the raw header.
//
// It intentionally does not include Content-Encoding support policy; that
// belongs to PD-02 and is out of scope for the T-C1 first batch.
type acceptEncoding struct {
	directives []acceptEncodingDirective
}

// acceptEncodingDirective is one coding token and its normalized qvalue.
//
// q is expressed in thousandths in the range 0..1000, so an omitted q or an
// explicit q=1 both normalize to 1000, q=0.5 is 500, and q=0 is 0. Thousandths
// keep the RFC 9110 qvalue precision (at most three fractional digits) exactly
// representable and avoid float comparison in key construction.
type acceptEncodingDirective struct {
	token string
	q     uint16 // 0..1000; 1000 == q=1
}

// parseAcceptEncoding parses a single request Accept-Encoding field value into
// the minimal D42 representation. Duplicate tokens and malformed syntax are
// reported as errors so callers can BYPASS.
//
// Parsing is a single linear scan: list elements are substrings of the input,
// tokens are lowercased in place where already lowercase, and no per-element
// slice is allocated. The AE dimension of the variant budget is checked as the
// scan progresses, so oversized input stops early.
//
// Multi-field values are not merged at this stage (PD-13/E-004): any count
// other than one field value is BYPASS.
func parseAcceptEncoding(values []string) (acceptEncoding, error) {
	if len(values) != 1 {
		return acceptEncoding{}, errAcceptEncodingMultiField
	}
	raw := values[0]
	if raw == "" {
		return acceptEncoding{}, errAcceptEncodingMalformed
	}

	var ae acceptEncoding
	seen := make(map[string]struct{})
	size := acceptEncodingNameAndEq

	start := 0
	for i := 0; i <= len(raw); i++ {
		if i < len(raw) && raw[i] != ',' {
			continue
		}
		elem := trimOWS(raw[start:i])
		start = i + 1
		if elem == "" {
			// RFC 9110 §5.6.1.2: ignore empty list elements. The total input is
			// already bounded by the transport, so no separate count limit is
			// introduced here.
			continue
		}

		token, q, err := parseAcceptEncodingElement(elem)
		if err != nil {
			return acceptEncoding{}, err
		}

		// tokens contain ASCII tchar only, so lowercasing cannot change the byte
		// length; account for the budget before ToLower can allocate for a large
		// uppercase token.
		next := size + len(token) + qSuffixLen(q)
		if len(ae.directives) > 0 {
			next++ // ',' between directives
		}
		if next > maxVariantSize {
			return acceptEncoding{}, errAcceptEncodingTooLarge
		}
		size = next

		token = strings.ToLower(token)
		if _, dup := seen[token]; dup {
			return acceptEncoding{}, errAcceptEncodingDuplicate
		}
		seen[token] = struct{}{}

		ae.directives = append(ae.directives, acceptEncodingDirective{token: token, q: q})
	}

	if len(ae.directives) == 0 {
		return acceptEncoding{}, errAcceptEncodingMalformed
	}
	return ae, nil
}

// parseAcceptEncodingElement parses one list element: coding [ OWS ";" OWS "q="
// qvalue ]. It returns the token as written; lowercasing and budget accounting
// happen in the caller.
func parseAcceptEncodingElement(elem string) (string, uint16, error) {
	i := 0
	for i < len(elem) && isTChar(elem[i]) {
		i++
	}
	if i == 0 {
		return "", 0, errAcceptEncodingMalformed
	}
	token := elem[:i]

	for i < len(elem) && isOWS(elem[i]) {
		i++
	}
	if i == len(elem) {
		return token, qFull, nil
	}
	if elem[i] != ';' {
		return "", 0, errAcceptEncodingMalformed
	}
	i++
	for i < len(elem) && isOWS(elem[i]) {
		i++
	}

	// Only the q weight parameter is defined for Accept-Encoding, and the "q="
	// itself may not contain OWS (RFC 9110 §12.5.3).
	if i+1 >= len(elem) || (elem[i] != 'q' && elem[i] != 'Q') || elem[i+1] != '=' {
		return "", 0, errAcceptEncodingMalformed
	}
	i += 2

	q, n, err := parseQValue(elem[i:])
	if err != nil {
		return "", 0, err
	}
	i += n

	for i < len(elem) && isOWS(elem[i]) {
		i++
	}
	if i != len(elem) {
		// Trailing unknown parameter or garbage after the weight.
		return "", 0, errAcceptEncodingMalformed
	}
	return token, q, nil
}

// parseQValue parses an RFC 9110 §12.4.2 qvalue and returns it in thousandths
// plus the number of consumed bytes. Callers must verify that the remainder is
// empty, so "0.5x", "0.1234" and "1.001" are rejected.
func parseQValue(s string) (uint16, int, error) {
	if s == "" {
		return 0, 0, errAcceptEncodingMalformed
	}

	switch s[0] {
	case '0':
		if len(s) == 1 || s[1] != '.' {
			return 0, 1, nil // "0"
		}
		i := 2
		val, digits := 0, 0
		for i < len(s) && digits < 3 && s[i] >= '0' && s[i] <= '9' {
			val = val*10 + int(s[i]-'0')
			digits++
			i++
		}
		for k := digits; k < 3; k++ {
			val *= 10
		}
		return uint16(val), i, nil
	case '1':
		if len(s) == 1 || s[1] != '.' {
			return qFull, 1, nil // "1"
		}
		i := 2
		for i < len(s) && i-2 < 3 && s[i] == '0' {
			i++
		}
		return qFull, i, nil
	default:
		return 0, 0, errAcceptEncodingMalformed
	}
}

// canonicalAcceptEncoding renders the normalized negotiation directives used in
// the variant key: lowercase tokens sorted by name, q omitted when 1, the
// shortest q with at most three fractional digits, and "," separators with no
// whitespace. It does not mutate the input.
func canonicalAcceptEncoding(ae acceptEncoding) string {
	if len(ae.directives) == 0 {
		return ""
	}

	sorted := append([]acceptEncodingDirective(nil), ae.directives...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].token < sorted[j].token })

	n := 0
	for i, d := range sorted {
		if i > 0 {
			n++
		}
		n += len(d.token) + qSuffixLen(d.q)
	}

	var b strings.Builder
	b.Grow(n)
	for i, d := range sorted {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(d.token)
		appendCanonicalQ(&b, d.q)
	}
	return b.String()
}

// qSuffixLen returns the canonical byte length of the weight suffix appended to
// a token. Keep it in sync with appendCanonicalQ; the boundary test asserts the
// two agree.
func qSuffixLen(q uint16) int {
	if q == qFull {
		return 0
	}
	if q == 0 {
		return len(";q=0")
	}
	n := 3
	for n > 0 && q%10 == 0 {
		q /= 10
		n--
	}
	return len(";q=0.") + n
}

// appendCanonicalQ writes the canonical weight suffix. q must be in 0..1000.
func appendCanonicalQ(b *strings.Builder, q uint16) {
	if q == qFull {
		return
	}
	b.WriteString(";q=0")
	if q == 0 {
		return
	}
	b.WriteByte('.')
	buf := [3]byte{
		byte('0' + q/100),
		byte('0' + (q/10)%10),
		byte('0' + q%10),
	}
	n := 3
	for n > 0 && buf[n-1] == '0' {
		n--
	}
	b.Write(buf[:n])
}

// isOWS reports whether b is HTTP optional whitespace: SP or HTAB only
// (RFC 9110 §5.6.3).
func isOWS(b byte) bool {
	return b == ' ' || b == '\t'
}

func trimOWS(s string) string {
	i, j := 0, len(s)
	for i < j && isOWS(s[i]) {
		i++
	}
	for j > i && isOWS(s[j-1]) {
		j--
	}
	return s[i:j]
}

// isTChar reports whether b is an RFC 9110 §5.6.2 tchar. Only ASCII is allowed;
// "!" "#" "$" "%" "&" "'" "*" "+" "-" "." "^" "_" "`" "|" "~" are the allowed
// punctuation characters.
func isTChar(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		return true
	}
	switch b {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	}
	return false
}
