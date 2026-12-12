package cache

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"net/http"
	"net/textproto"
	"sort"
	"strings"
)

// varyOutcome classifies response Vary parsing.
type varyOutcome uint8

const (
	varySupported varyOutcome = iota
	varyNeverStore
	varyUnsupported
)

// variantKey is the pure result of variant key computation. size is the exact
// variant budget in bytes; it is not the length of the hash encoding.
type variantKey struct {
	hash [32]byte
	size int
}

// bypassReason is a static cache-bypass reason. It never contains header
// values, field names or parse fragments.
type bypassReason string

const (
	bypassReasonAEInvalid      bypassReason = "accept_encoding_invalid"
	bypassReasonBudgetExceeded bypassReason = "variant_budget_exceeded"
	bypassReasonNamesInvalid   bypassReason = "variant_names_invalid"
)

func (r bypassReason) Error() string { return string(r) }

// variantHashVersionString is the D52 AE-only variant identity version. It is
// independent of baseKeyVersion and the disk schema version.
const variantHashVersionString = "v2"

// variantHashVersion is the internal schema tag for the variant hash encoding.
var variantHashVersion = []byte(variantHashVersionString)

// parseVaryNames parses response Vary field lines into normalized explicit
// names. The implicit accept-encoding dimension is deliberately not included.
//
// This is the generic T2a primitive; production response paths must use
// parseVaryNamesAEOnly (PD-01 B / D52), which rejects every non-AE dimension.
//
// Precedence: an invalid non-empty member wins over "*"; both make the response
// unstorable. On any non-supported outcome the returned names are nil.
func parseVaryNames(fieldValues []string) ([]string, varyOutcome) {
	var names []string
	seen := make(map[string]struct{})
	hasStar := false

	for _, line := range fieldValues {
		start := 0
		for i := 0; i <= len(line); i++ {
			if i < len(line) && line[i] != ',' {
				continue
			}
			member := trimOWS(line[start:i])
			start = i + 1
			if member == "" {
				continue
			}
			if member == "*" {
				hasStar = true
				continue
			}
			// Invalid non-empty members win over "*" and must not be ignored.
			if !isVaryToken(member) {
				return nil, varyUnsupported
			}
			name := strings.ToLower(member)
			if name == acceptEncodingHeaderName {
				continue
			}
			if _, dup := seen[name]; dup {
				continue
			}
			seen[name] = struct{}{}
			names = append(names, name)
		}
	}

	if hasStar {
		return nil, varyNeverStore
	}
	sort.Strings(names)
	return names, varySupported
}

// parseVaryNamesAEOnly applies PD-01 B: v1 supports only the implicit
// Accept-Encoding dimension. Any explicit non-AE Vary field makes the response
// unstorable; explicit Accept-Encoding is deduplicated into the implicit
// dimension.
func parseVaryNamesAEOnly(fieldValues []string) ([]string, varyOutcome) {
	names, outcome := parseVaryNames(fieldValues)
	if outcome != varySupported {
		return nil, outcome
	}
	if len(names) != 0 {
		return nil, varyUnsupported
	}
	return nil, varySupported
}

// variantKeyFor computes the variant key from the request headers. It is the
// T2a pure entry point and re-parses Accept-Encoding from the header.
func variantKeyFor(h http.Header, explicitNames []string) (variantKey, error) {
	if !validExplicitNames(explicitNames) {
		return variantKey{}, bypassReasonNamesInvalid
	}

	aeValue, err := acceptEncodingValue(h)
	if err != nil {
		return variantKey{}, err
	}
	return variantKeyForValidated(h, explicitNames, aeValue)
}

// variantKeyForCanonicalAE is the T2b runtime entry. aeValue is the canonical
// Accept-Encoding value already produced by T2 request admission, so the
// request header is not parsed a second time or interpreted differently.
func variantKeyForCanonicalAE(h http.Header, explicitNames []string, aeValue string) (variantKey, error) {
	if !validExplicitNames(explicitNames) {
		return variantKey{}, bypassReasonNamesInvalid
	}
	if aeValue == "" {
		return variantKey{}, bypassReasonAEInvalid
	}
	return variantKeyForValidated(h, explicitNames, aeValue)
}

// variantKeyForValidated performs the budget and Hash phases. Callers must have
// validated explicitNames and supplied a non-empty canonical AE value.
func variantKeyForValidated(h http.Header, explicitNames []string, aeValue string) (variantKey, error) {
	aeValues := []string{aeValue}

	// Phase 1: complete budget check before any Hash encoding.
	size, err := variantBudget(h, explicitNames, aeValues)
	if err != nil {
		return variantKey{}, err
	}

	// Phase 2: Hash encoding after the whole budget passed.
	hasher := sha256.New()
	hasher.Write(variantHashVersion)
	// One implicit AE dimension is always present.
	writeUvarint(hasher, uint64(len(explicitNames)+1))
	if err := walkDimensions(h, explicitNames, aeValues, func(name string, values []string, present bool) error {
		writeVariantDim(hasher, name, values, present)
		return nil
	}); err != nil {
		return variantKey{}, err
	}

	var key variantKey
	hasher.Sum(key.hash[:0])
	key.size = size
	return key, nil
}

// variantBudget computes the full variant budget without writing any Hash.
// Every addition checks the remaining budget first, so the accumulator cannot
// overflow and an oversized field stops the scan immediately.
func variantBudget(h http.Header, explicitNames []string, aeValues []string) (int, error) {
	size := 0
	err := walkDimensions(h, explicitNames, aeValues, func(name string, values []string, present bool) error {
		if err := addBudget(&size, len(name)); err != nil {
			return err
		}
		if err := addBudget(&size, 1); err != nil { // '=' after the name
			return err
		}
		if !present || len(values) == 0 {
			// Missing and present-empty both contribute name= only.
			return nil
		}
		for i, v := range values {
			if i > 0 {
				if err := addBudget(&size, 1); err != nil { // field-line separator
					return err
				}
			}
			if err := addBudget(&size, len(v)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return size, nil
}

// addBudget adds n to size only if the result stays within maxVariantSize.
// Checking before the addition avoids integer overflow on unbounded input.
func addBudget(size *int, n int) error {
	if n < 0 || n > maxVariantSize-*size {
		return bypassReasonBudgetExceeded
	}
	*size += n
	return nil
}

// walkDimensions visits dimensions in sorted name order, inserting the implicit
// accept-encoding dimension exactly once.
func walkDimensions(h http.Header, explicitNames []string, aeValues []string, fn func(name string, values []string, present bool) error) error {
	aeInserted := false
	for _, name := range explicitNames {
		if !aeInserted && acceptEncodingHeaderName < name {
			if err := fn(acceptEncodingHeaderName, aeValues, true); err != nil {
				return err
			}
			aeInserted = true
		}
		values, present := headerField(h, name)
		if err := fn(name, values, present); err != nil {
			return err
		}
	}
	if !aeInserted {
		if err := fn(acceptEncodingHeaderName, aeValues, true); err != nil {
			return err
		}
	}
	return nil
}

// acceptEncodingValue parses the single request Accept-Encoding field value and
// maps P3 errors onto static bypass reasons.
func acceptEncodingValue(h http.Header) (string, error) {
	values, present := h[textproto.CanonicalMIMEHeaderKey(acceptEncodingHeaderName)]
	if !present || len(values) != 1 {
		return "", bypassReasonAEInvalid
	}
	ae, err := parseAcceptEncoding(values)
	if err != nil {
		if errors.Is(err, errAcceptEncodingTooLarge) {
			return "", bypassReasonBudgetExceeded
		}
		return "", bypassReasonAEInvalid
	}
	return canonicalAcceptEncoding(ae), nil
}

// validExplicitNames enforces the parseVaryNames output contract. It does not
// repair invalid input.
func validExplicitNames(names []string) bool {
	prev := ""
	for i, name := range names {
		if name == "" || name == "*" || name == acceptEncodingHeaderName {
			return false
		}
		if !isVaryToken(name) {
			return false
		}
		for i := 0; i < len(name); i++ {
			if name[i] >= 'A' && name[i] <= 'Z' {
				return false
			}
		}
		if i > 0 && name <= prev {
			return false
		}
		prev = name
	}
	return true
}

func isVaryToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isTChar(s[i]) {
			return false
		}
	}
	return true
}

// headerField returns the raw field-line values and whether the header is
// present. Absent and present-empty are distinct.
func headerField(h http.Header, name string) ([]string, bool) {
	values, present := h[textproto.CanonicalMIMEHeaderKey(name)]
	return values, present
}

// writeVariantDim encodes one dimension: LP(name) || presence || count ||
// sum(LP(value)). Field-line order is preserved.
func writeVariantDim(hasher hash.Hash, name string, values []string, present bool) {
	writeLP(hasher, name)
	var presence [1]byte
	if present {
		presence[0] = 1
	}
	hasher.Write(presence[:])
	if !present {
		writeUvarint(hasher, 0)
		return
	}
	if len(values) == 0 {
		// present with a zero-length slice is present-empty.
		writeUvarint(hasher, 1)
		writeLP(hasher, "")
		return
	}
	writeUvarint(hasher, uint64(len(values)))
	for _, v := range values {
		writeLP(hasher, v)
	}
}

func writeLP(hasher hash.Hash, s string) {
	writeUvarint(hasher, uint64(len(s)))
	// The conversion is bounded by the variant budget: oversized values are
	// rejected before this point, so total copied bytes per request stay small.
	hasher.Write([]byte(s))
}

func writeUvarint(hasher hash.Hash, n uint64) {
	var buf [binary.MaxVarintLen64]byte
	written := binary.PutUvarint(buf[:], n)
	hasher.Write(buf[:written])
}
