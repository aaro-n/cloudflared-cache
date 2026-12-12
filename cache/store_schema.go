package cache

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// D52 freezes three independent version spaces. They must never share a
// migration or compatibility decision.
const (
	// diskSchemaVersion is the on-disk layout/schema version (<root>/v1/).
	diskSchemaVersion = "v1"
	// metadataFormatVersion is the JSON metadata envelope version.
	metadataFormatVersion = "v1"
)

var (
	errMetadataNotReady      = errors.New("metadata snapshot not ready")
	errMetadataInvalid       = errors.New("metadata invalid")
	errUnsupportedSchema     = errors.New("unsupported disk schema")
	errUnsupportedIdentity   = errors.New("unsupported object identity")
	errMetadataHeaderInvalid = errors.New("metadata header not allowlisted")
)

// objectIdentity is the storage identity of one variant object. It contains
// only versions and hashes; it must never contain a raw URL, path or query.
type objectIdentity struct {
	BaseKeyVersion     string `json:"base_key_version"`
	BaseKeyHash        string `json:"base_key_hash"`
	VariantHashVersion string `json:"variant_hash_version"`
	VariantHash        string `json:"variant_hash"`
}

func newObjectIdentity(base [32]byte, variant [32]byte) objectIdentity {
	return objectIdentity{
		BaseKeyVersion:     baseKeyVersion,
		BaseKeyHash:        hex.EncodeToString(base[:]),
		VariantHashVersion: variantHashVersionString,
		VariantHash:        hex.EncodeToString(variant[:]),
	}
}

func (id objectIdentity) validate() error {
	if id.BaseKeyVersion != baseKeyVersion {
		return fmt.Errorf("%w: base key version %q", errUnsupportedIdentity, id.BaseKeyVersion)
	}
	if id.VariantHashVersion != variantHashVersionString {
		return fmt.Errorf("%w: variant hash version %q", errUnsupportedIdentity, id.VariantHashVersion)
	}
	if !validHashHex(id.BaseKeyHash) {
		return fmt.Errorf("%w: base key hash", errMetadataInvalid)
	}
	if !validHashHex(id.VariantHash) {
		return fmt.Errorf("%w: variant hash", errMetadataInvalid)
	}
	return nil
}

// storedFreshness carries the absolute timestamps needed to restore freshness
// without re-reading the origin response. T4a defines the schema; T5/T6 fill
// the absolute times.
type storedFreshness struct {
	RequestTime  time.Time `json:"request_time,omitempty"`
	ResponseTime time.Time `json:"response_time,omitempty"`
	OriginDate   time.Time `json:"origin_date,omitempty"`
	OriginAge    int64     `json:"origin_age"`
	FreshUntil   time.Time `json:"fresh_until,omitempty"`
	GraceUntil   time.Time `json:"grace_until,omitempty"`
	KeepUntil    time.Time `json:"keep_until,omitempty"`

	Revalidate   bool `json:"revalidate"`
	StaleAllowed bool `json:"stale_allowed"`
	Immutable    bool `json:"immutable"`
}

// storedMetadata is the D52 metadata allowlist. It intentionally has no fields
// for raw URL/path/query, request headers, Cookie, Authorization, Signature or
// raw Accept-Encoding.
type storedMetadata struct {
	Schema          string          `json:"schema"`
	MetadataFormat  string          `json:"metadata_format"`
	Identity        objectIdentity  `json:"identity"`
	Generation      uint64          `json:"generation"`
	Revision        uint64          `json:"revision"`
	Status          int             `json:"status"`
	Header          http.Header     `json:"header"`
	BodyLength      int64           `json:"body_length"`
	BodySHA256      string          `json:"body_sha256"`
	ContentEncoding string          `json:"content_encoding,omitempty"`
	ETag            string          `json:"etag,omitempty"`
	LastModified    string          `json:"last_modified,omitempty"`
	Freshness       storedFreshness `json:"freshness"`
	LastAccess      time.Time       `json:"last_access"`
}

// metadataHeaderAllowlist is deliberately small. Headers outside this set are
// dropped when building metadata and rejected when validating stored metadata.
var metadataHeaderAllowlist = map[string]struct{}{
	"Cache-Control":    {},
	"Content-Encoding": {},
	"Content-Language": {},
	"Content-Type":     {},
	"Date":             {},
	"Etag":             {},
	"Expires":          {},
	"Last-Modified":    {},
	"Vary":             {},
}

var metadataHeaderForbidden = map[string]struct{}{
	"Age":               {},
	"Authorization":     {},
	"Connection":        {},
	"Content-Length":    {},
	"Cookie":            {},
	"Keep-Alive":        {},
	"Proxy-Connection":  {},
	"Set-Cookie":        {},
	"Signature":         {},
	"Trailer":           {},
	"Transfer-Encoding": {},
	"Upgrade":           {},
}

// metadataFromSnapshot builds a metadata record from a ready T3c snapshot. The
// body hash is supplied by the caller because T5 computes it while streaming.
func metadataFromSnapshot(
	snapshot responseSnapshot,
	identity objectIdentity,
	generation, revision uint64,
	bodySHA256 string,
	lastAccess time.Time,
) (storedMetadata, error) {
	if !snapshot.ready() {
		return storedMetadata{}, errMetadataNotReady
	}
	if !validHashHex(bodySHA256) {
		return storedMetadata{}, fmt.Errorf("%w: body sha256", errMetadataInvalid)
	}

	h := make(http.Header)
	for name := range metadataHeaderAllowlist {
		key := http.CanonicalHeaderKey(name)
		if values, ok := snapshot.header[key]; ok {
			h[key] = append([]string(nil), values...)
		}
	}

	m := storedMetadata{
		Schema:          diskSchemaVersion,
		MetadataFormat:  metadataFormatVersion,
		Identity:        identity,
		Generation:      generation,
		Revision:        revision,
		Status:          snapshot.statusCode,
		Header:          h,
		BodyLength:      snapshot.bodyLength,
		BodySHA256:      bodySHA256,
		ContentEncoding: snapshot.header.Get("Content-Encoding"),
		ETag:            snapshot.header.Get("ETag"),
		LastModified:    snapshot.header.Get("Last-Modified"),
		Freshness: storedFreshness{
			OriginAge:    snapshot.freshness.ageSeconds,
			Revalidate:   snapshot.freshness.revalidate,
			StaleAllowed: snapshot.freshness.staleAllowed,
			Immutable:    snapshot.freshness.immutable,
		},
		LastAccess: lastAccess,
	}
	if err := m.validate(0); err != nil {
		return storedMetadata{}, err
	}
	return m, nil
}

// validate enforces the D52 schema. maxObjectSize <= 0 means the caller has no
// capacity limit to apply at this layer.
func (m storedMetadata) validate(maxObjectSize int64) error {
	if m.Schema != diskSchemaVersion {
		return fmt.Errorf("%w: %q", errUnsupportedSchema, m.Schema)
	}
	if m.MetadataFormat != metadataFormatVersion {
		return fmt.Errorf("%w: metadata format %q", errUnsupportedSchema, m.MetadataFormat)
	}
	if err := m.Identity.validate(); err != nil {
		return err
	}
	if m.Generation == 0 {
		return fmt.Errorf("%w: generation", errMetadataInvalid)
	}
	switch m.Status {
	case http.StatusOK, http.StatusNonAuthoritativeInfo, http.StatusNoContent:
	default:
		return fmt.Errorf("%w: status %d", errMetadataInvalid, m.Status)
	}
	if m.BodyLength < 0 {
		return fmt.Errorf("%w: body length", errMetadataInvalid)
	}
	if maxObjectSize > 0 && m.BodyLength > maxObjectSize {
		return fmt.Errorf("%w: body length %d exceeds %d", errMetadataInvalid, m.BodyLength, maxObjectSize)
	}
	if !validHashHex(m.BodySHA256) {
		return fmt.Errorf("%w: body sha256", errMetadataInvalid)
	}
	if m.Freshness.OriginAge < 0 {
		return fmt.Errorf("%w: origin age", errMetadataInvalid)
	}

	for name := range m.Header {
		canonical := http.CanonicalHeaderKey(name)
		if canonical == "" || canonical != name {
			return fmt.Errorf("%w: non-canonical header %q", errMetadataInvalid, name)
		}
		if _, forbidden := metadataHeaderForbidden[canonical]; forbidden {
			return fmt.Errorf("%w: %s", errMetadataHeaderInvalid, canonical)
		}
		if _, allowed := metadataHeaderAllowlist[canonical]; !allowed {
			return fmt.Errorf("%w: %s", errMetadataHeaderInvalid, canonical)
		}
	}
	return nil
}

// serviceable reports whether the stored object may be served without a
// revalidation/refresh. A zero FreshUntil is deliberately not serviceable.
func (m storedMetadata) serviceable(now time.Time) bool {
	return !m.Freshness.Revalidate && !m.Freshness.FreshUntil.IsZero() && now.Before(m.Freshness.FreshUntil)
}

type storageReason string

const (
	storageReasonStorable               storageReason = "storable"
	storageReasonAdmissionNotAdmissible storageReason = "admission_not_admissible"
	storageReasonAdmissionUndecidable   storageReason = "admission_undecidable"
	storageReasonFreshnessUndecidable   storageReason = "freshness_undecidable"
	storageReasonRevalidate             storageReason = "revalidate"
	storageReasonStale                  storageReason = "stale"
)

// storageEligibility is a T4a pure guard. It never commits an object and never
// authorizes serving; it only separates "may be stored" from "may be served".
type storageEligibility struct {
	Storable    bool
	Serviceable bool
	Reason      storageReason
}

// storageEligibilityFor applies D52 without widening T3a/T3b. A candidate alone
// is not a commit permit: a zero/undecidable freshness decision is rejected.
func storageEligibilityFor(admission responseDecision, freshness freshnessDecision) storageEligibility {
	if !admission.candidate() {
		reason := storageReasonAdmissionUndecidable
		if admission.admission == responseNotAdmissible {
			reason = storageReasonAdmissionNotAdmissible
		}
		return storageEligibility{Reason: reason}
	}
	switch freshness.state {
	case freshnessUndecidable:
		return storageEligibility{Reason: storageReasonFreshnessUndecidable}
	case freshnessStale:
		return storageEligibility{Storable: true, Reason: storageReasonStale}
	case freshnessFresh:
		if freshness.revalidate {
			return storageEligibility{Storable: true, Reason: storageReasonRevalidate}
		}
		return storageEligibility{Storable: true, Serviceable: true, Reason: storageReasonStorable}
	default:
		return storageEligibility{Reason: storageReasonFreshnessUndecidable}
	}
}

func validHashHex(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
