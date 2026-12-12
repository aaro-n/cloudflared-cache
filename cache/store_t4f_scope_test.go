package cache

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestT4FMetadataNeverPersistsHopByHop proves the persistence layer drops
// hop-by-hop/proxy headers even if a snapshot carried them (T4-050 / HTTP-004).
func TestT4FMetadataNeverPersistsHopByHop(t *testing.T) {
	hopByHop := []string{"Connection", "Keep-Alive", "Proxy-Connection", "Transfer-Encoding", "Upgrade"}
	snapshot := responseSnapshot{
		state:      snapshotReady,
		statusCode: http.StatusOK,
		header: http.Header{
			"Connection":        {"X-Hop"},
			"X-Hop":             {"1"},
			"Keep-Alive":        {"timeout=5"},
			"Proxy-Connection":  {"keep-alive"},
			"Transfer-Encoding": {"chunked"},
			"Upgrade":           {"h2c"},
			"Cache-Control":     {"max-age=60"},
			"Content-Type":      {"text/css"},
		},
		bodyLength: 5,
		freshness:  freshnessDecision{state: freshnessFresh, ageSeconds: 1},
	}

	meta, err := metadataFromSnapshot(snapshot, t4cIdentityN(1), 1, 1, strings.Repeat("c", 64), t4aNow)
	if err != nil {
		t.Fatalf("metadataFromSnapshot: %v", err)
	}
	if _, ok := meta.Header["Cache-Control"]; !ok {
		t.Fatal("allowlisted header missing")
	}
	for _, name := range append(hopByHop, "X-Hop") {
		if _, ok := meta.Header[name]; ok {
			t.Fatalf("%s must not be persisted", name)
		}
	}

	// Round-trip through disk recovery keeps the same guarantee.
	layout := newObjectLayout(t.TempDir())
	pub, err := publishObject(context.Background(), newStoreFS(), layout, meta, strings.NewReader("hello"), 1024, durabilityNone)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	recovered, err := readStoredMetadata(newStoreFS(), pub.MetadataPath)
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	for _, name := range append(hopByHop, "X-Hop") {
		if _, ok := recovered.Header[name]; ok {
			t.Fatalf("%s must not survive recovery", name)
		}
	}
}

// TestT4FTrailerDecisionStaysOutOfStorage is a scope guard: T4 must not resolve
// the T5 trailer decision. A nil and an empty trailer map are treated the same,
// and stored metadata carries no trailer guidance (T4-040).
func TestT4FTrailerDecisionStaysOutOfStorage(t *testing.T) {
	base := func(trailer http.Header) *http.Response {
		return &http.Response{
			StatusCode:    http.StatusOK,
			Header:        http.Header{"Cache-Control": {"max-age=60"}, "Content-Type": {"text/css"}},
			ContentLength: 5,
			ProtoMajor:    2,
			ProtoMinor:    0,
			Body:          http.NoBody,
			Trailer:       trailer,
		}
	}
	nilTrailer := buildResponseSnapshot(snapshotTestAdmission(), snapshotTestFreshness(), base(nil))
	emptyTrailer := buildResponseSnapshot(snapshotTestAdmission(), snapshotTestFreshness(), base(http.Header{}))
	if !nilTrailer.ready() || !emptyTrailer.ready() {
		t.Fatalf("both snapshots must be ready: nil=%v empty=%v", nilTrailer.ready(), emptyTrailer.ready())
	}
	if !nilTrailer.trailerPending || !emptyTrailer.trailerPending {
		t.Fatal("HTTP/2 trailers must stay pending for T5")
	}

	meta, err := metadataFromSnapshot(emptyTrailer, t4cIdentityN(2), 1, 1, strings.Repeat("d", 64), t4aNow)
	if err != nil {
		t.Fatalf("metadataFromSnapshot: %v", err)
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), "trailer") {
		t.Fatalf("stored metadata carries trailer guidance: %s", raw)
	}
}
