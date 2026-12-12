package cache

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

var t4aNow = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

func t4aIdentity() objectIdentity {
	var base, variant [32]byte
	for i := range base {
		base[i] = byte(i + 1)
		variant[i] = byte(255 - i)
	}
	return newObjectIdentity(base, variant)
}

func t4aValidMetadata(t *testing.T) storedMetadata {
	t.Helper()
	return storedMetadata{
		Schema:          diskSchemaVersion,
		MetadataFormat:  metadataFormatVersion,
		Identity:        t4aIdentity(),
		Generation:      1,
		Revision:        1,
		Status:          http.StatusOK,
		Header:          http.Header{"Cache-Control": {"max-age=60"}, "Content-Type": {"text/css"}},
		BodyLength:      10,
		BodySHA256:      strings.Repeat("a", 64),
		ContentEncoding: "gzip",
		ETag:            `"abc"`,
		LastModified:    "Thu, 10 Dec 2026 11:00:00 GMT",
		Freshness:       storedFreshness{OriginAge: 1, FreshUntil: t4aNow.Add(time.Minute)},
		LastAccess:      t4aNow,
	}
}

func TestT4AObjectIdentityVersions(t *testing.T) {
	valid := t4aIdentity()
	if err := valid.validate(); err != nil {
		t.Fatalf("valid identity: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*objectIdentity)
	}{
		{"base key v1", func(id *objectIdentity) { id.BaseKeyVersion = "v1" }},
		{"variant hash v1", func(id *objectIdentity) { id.VariantHashVersion = "v1" }},
		{"short base hash", func(id *objectIdentity) { id.BaseKeyHash = "abcd" }},
		{"uppercase variant hash", func(id *objectIdentity) {
			id.VariantHash = strings.ToUpper(id.VariantHash)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := valid
			tc.mutate(&id)
			if err := id.validate(); err == nil {
				t.Fatal("expected identity validation error")
			}
		})
	}
}

func TestT4ADiskSchemaVersions(t *testing.T) {
	valid := t4aValidMetadata(t)
	if err := valid.validate(100); err != nil {
		t.Fatalf("valid metadata: %v", err)
	}

	cases := []struct {
		name    string
		mutate  func(*storedMetadata)
		max     int64
		wantErr error
	}{
		{"schema v2", func(m *storedMetadata) { m.Schema = "v2" }, 100, errUnsupportedSchema},
		{"metadata format v2", func(m *storedMetadata) { m.MetadataFormat = "v2" }, 100, errUnsupportedSchema},
		{"zero generation", func(m *storedMetadata) { m.Generation = 0 }, 100, errMetadataInvalid},
		{"status 201", func(m *storedMetadata) { m.Status = http.StatusCreated }, 100, errMetadataInvalid},
		{"negative body length", func(m *storedMetadata) { m.BodyLength = -1 }, 100, errMetadataInvalid},
		{"body over max", func(m *storedMetadata) { m.BodyLength = 101 }, 100, errMetadataInvalid},
		{"bad body hash", func(m *storedMetadata) { m.BodySHA256 = "abc" }, 100, errMetadataInvalid},
		{"negative origin age", func(m *storedMetadata) { m.Freshness.OriginAge = -1 }, 100, errMetadataInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := valid
			tc.mutate(&m)
			err := m.validate(tc.max)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestT4AMetadataHeaderAllowlist(t *testing.T) {
	cases := []struct {
		name    string
		header  http.Header
		wantErr bool
	}{
		{"allowed", http.Header{"Cache-Control": {"max-age=60"}, "Content-Type": {"text/css"}}, false},
		{"content encoding", http.Header{"Content-Encoding": {"gzip"}}, false},
		{"vary", http.Header{"Vary": {"Accept-Encoding"}}, false},
		{"set-cookie", http.Header{"Set-Cookie": {"a=b"}}, true},
		{"cookie", http.Header{"Cookie": {"a=b"}}, true},
		{"authorization", http.Header{"Authorization": {"Bearer x"}}, true},
		{"connection", http.Header{"Connection": {"keep-alive"}}, true},
		{"content-length", http.Header{"Content-Length": {"10"}}, true},
		{"age", http.Header{"Age": {"30"}}, true},
		{"transfer-encoding", http.Header{"Transfer-Encoding": {"chunked"}}, true},
		{"unknown", http.Header{"X-Custom": {"v"}}, true},
		{"non-canonical", http.Header{"cache-control": {"max-age=60"}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := t4aValidMetadata(t)
			m.Header = tc.header
			err := m.validate(100)
			if tc.wantErr && err == nil {
				t.Fatal("expected header validation error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestT4AMetadataFromSnapshot(t *testing.T) {
	snapshot := responseSnapshot{
		state:      snapshotReady,
		statusCode: http.StatusOK,
		header: http.Header{
			"Cache-Control":    {"max-age=60"},
			"Content-Type":     {"text/css"},
			"Content-Encoding": {"gzip"},
			"Etag":             {`"abc"`},
			"Last-Modified":    {"Thu, 10 Dec 2026 11:00:00 GMT"},
			"Set-Cookie":       {"a=b"},
			"X-Custom":         {"v"},
		},
		bodyLength: 10,
		freshness: freshnessDecision{
			state:        freshnessFresh,
			ageSeconds:   3,
			staleAllowed: true,
		},
	}

	m, err := metadataFromSnapshot(snapshot, t4aIdentity(), 1, 2, strings.Repeat("b", 64), t4aNow)
	if err != nil {
		t.Fatalf("metadataFromSnapshot: %v", err)
	}
	if m.BodyLength != 10 || m.Generation != 1 || m.Revision != 2 {
		t.Fatalf("identity fields: %+v", m)
	}
	if m.ContentEncoding != "gzip" || m.ETag != `"abc"` || m.LastModified == "" {
		t.Fatalf("representation fields: %+v", m)
	}
	if _, ok := m.Header["Set-Cookie"]; ok {
		t.Fatal("Set-Cookie must not be persisted")
	}
	if _, ok := m.Header["X-Custom"]; ok {
		t.Fatal("non-allowlisted header must not be persisted")
	}
	if _, ok := m.Header["Cache-Control"]; !ok {
		t.Fatal("allowlisted header missing")
	}
	if err := m.validate(100); err != nil {
		t.Fatalf("built metadata invalid: %v", err)
	}

	if _, err := metadataFromSnapshot(responseSnapshot{state: snapshotUndecidable}, t4aIdentity(), 1, 1, strings.Repeat("b", 64), t4aNow); !errors.Is(err, errMetadataNotReady) {
		t.Fatalf("not-ready snapshot error = %v", err)
	}
	if _, err := metadataFromSnapshot(snapshot, t4aIdentity(), 1, 1, "bad", t4aNow); !errors.Is(err, errMetadataInvalid) {
		t.Fatalf("bad body hash error = %v", err)
	}
}

func TestT4AMetadataJSONPrivacy(t *testing.T) {
	m := t4aValidMetadata(t)
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	text := string(raw)
	for _, forbidden := range []string{"http://", "https://", "/private", "?token=", "Authorization", "Cookie"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("metadata JSON contains %q: %s", forbidden, text)
		}
	}
}

func TestT4AStorageEligibility(t *testing.T) {
	cases := []struct {
		name        string
		admission   responseDecision
		freshness   freshnessDecision
		storable    bool
		serviceable bool
		reason      storageReason
	}{
		{
			name:      "not admissible",
			admission: responseDecision{admission: responseNotAdmissible},
			reason:    storageReasonAdmissionNotAdmissible,
		},
		{
			name:      "admission undecidable",
			admission: responseDecision{admission: responseUndecidable},
			reason:    storageReasonAdmissionUndecidable,
		},
		{
			name:      "candidate is not a commit permit",
			admission: responseDecision{admission: responseAdmissible},
			reason:    storageReasonFreshnessUndecidable,
		},
		{
			name:        "fresh",
			admission:   responseDecision{admission: responseAdmissible},
			freshness:   freshnessDecision{state: freshnessFresh},
			storable:    true,
			serviceable: true,
			reason:      storageReasonStorable,
		},
		{
			name:      "no-cache/revalidate",
			admission: responseDecision{admission: responseAdmissible},
			freshness: freshnessDecision{state: freshnessFresh, revalidate: true},
			storable:  true,
			reason:    storageReasonRevalidate,
		},
		{
			name:      "stale",
			admission: responseDecision{admission: responseAdmissible},
			freshness: freshnessDecision{state: freshnessStale},
			storable:  true,
			reason:    storageReasonStale,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := storageEligibilityFor(tc.admission, tc.freshness)
			if got.Storable != tc.storable || got.Serviceable != tc.serviceable || got.Reason != tc.reason {
				t.Fatalf("eligibility = %+v, want storable=%v serviceable=%v reason=%s", got, tc.storable, tc.serviceable, tc.reason)
			}
		})
	}
}

func TestT4AMetadataServiceable(t *testing.T) {
	m := t4aValidMetadata(t)
	if !m.serviceable(t4aNow) {
		t.Fatal("future FreshUntil should be serviceable")
	}
	m.Freshness.FreshUntil = t4aNow
	if m.serviceable(t4aNow) {
		t.Fatal("expired FreshUntil must not be serviceable")
	}
	m = t4aValidMetadata(t)
	m.Freshness.Revalidate = true
	if m.serviceable(t4aNow) {
		t.Fatal("revalidate metadata must not be directly serviceable")
	}
	m = t4aValidMetadata(t)
	m.Freshness.FreshUntil = time.Time{}
	if m.serviceable(t4aNow) {
		t.Fatal("zero FreshUntil must not be serviceable")
	}
}
