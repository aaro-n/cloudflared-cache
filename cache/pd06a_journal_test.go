package cache

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// Phase D.2: the persisted invalidation journal (RFC 9111 section 4.4 via
// PD-06A). These tests prove the restart boundary that bodyRetry alone
// cannot cover: when neither the durable metadata mark, nor the metadata
// delete, nor the body salvage could be established and the process dies
// with the retry queue unconsumed, recovery still refuses to serve the old
// object as an ordinary fresh HIT.

func journalRecords(t *testing.T, st *store, layout objectLayout) map[string]uint64 {
	t.Helper()
	records, err := loadInvalidationJournal(st.fs, layout)
	if err != nil {
		t.Fatalf("load journal: %v", err)
	}
	return records
}

func requireJournalEmpty(t *testing.T, st *store, layout objectLayout) {
	t.Helper()
	if records := journalRecords(t, st, layout); len(records) != 0 {
		t.Fatalf("journal records = %v, want none", records)
	}
}

// J1 (the D.2 core): triple I/O failure leaves the journal record on disk;
// after a simulated restart the old object must never serve as a fresh HIT —
// recovery forces revalidation, persists the mark, and prunes the record.
func TestPD06AJournalProtectsRestartAfterTripleFailure(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	seed := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v1", map[string]string{"Cache-Control": "max-age=3600", "ETag": "v1-etag"}), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")
	pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")

	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	origCreateTemp := st.fs.createTemp
	origRemove := st.fs.remove
	st.fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if pattern == "meta-*.meta" {
			return nil, errT4DInjected
		}
		return origCreateTemp(dir, pattern)
	}
	st.fs.remove = func(path string) error {
		if path == paths.Metadata || path == paths.Body {
			return errT4DInjected
		}
		return origRemove(path)
	}

	unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "posted", nil), nil
	}}
	postResp, postBody, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin)
	if err != nil {
		t.Fatalf("POST roundtrip: %v", err)
	}
	if postResp.StatusCode != http.StatusOK || postBody != "posted" || postResp.Header.Get("X-Cloudflared-Cache") != "BYPASS" {
		t.Fatalf("POST status=%d body=%q cache=%q, want 200 posted BYPASS", postResp.StatusCode, postBody, postResp.Header.Get("X-Cloudflared-Cache"))
	}

	// The invalidation could not be established anywhere on disk except the
	// journal: metadata and body are both still present, and the durable
	// intent must be recorded.
	records := journalRecords(t, st, layout)
	if len(records) != 1 {
		t.Fatalf("journal records = %v, want exactly the invalidated base", records)
	}
	if _, ok := records[entry.Identity.BaseKeyHash]; !ok {
		t.Fatalf("journal record missing base %s: %v", entry.Identity.BaseKeyHash, records)
	}
	if _, err := os.Stat(paths.Metadata); err != nil {
		t.Fatalf("precondition: metadata still on disk: %v", err)
	}
	if _, err := os.Stat(paths.Body); err != nil {
		t.Fatalf("precondition: body still on disk (salvage failed): %v", err)
	}

	// In-process the old body must not be served even though the disk keeps
	// an unmarked metadata file.
	inProc := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v2", map[string]string{"Cache-Control": "max-age=3600", "ETag": "v2-etag"}), nil
	}}
	resp, body, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), inProc)
	if err != nil {
		t.Fatalf("in-process GET: %v", err)
	}
	if resp.Header.Get("X-Cloudflared-Cache") == "HIT" && body == "v1" {
		t.Fatalf("invalidated object served as fresh HIT in-process")
	}
	if body != "v2" {
		t.Fatalf("in-process GET body=%q, want v2", body)
	}

	// Simulated restart: the leftover metadata re-registers fresh-looking,
	// but the journal record must force revalidation, persist the mark, and
	// prune itself.
	st2 := t6NewStore(t, layout)
	eng2 := t6Engine(t, st2, &now)
	after := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v3", map[string]string{"Cache-Control": "max-age=3600", "ETag": "v3-etag"}), nil
	}}
	resp2, body2, err := pd06aRTT(t, eng2, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), after)
	if err != nil {
		t.Fatalf("GET after restart: %v", err)
	}
	if resp2.Header.Get("X-Cloudflared-Cache") == "HIT" && body2 == "v1" {
		t.Fatalf("journal did not protect restart: old object served as fresh HIT (RFC 9111 4.4)")
	}
	if body2 != "v3" {
		t.Fatalf("GET after restart body=%q, want v3", body2)
	}
	requireJournalEmpty(t, st2, layout)
	// The recovery-persisted mark must survive a second restart even
	// without any journal record.
	st3 := t6NewStore(t, layout)
	eng3 := t6Engine(t, st3, &now)
	resp3, body3, err := pd06aRTT(t, eng3, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), after)
	if err != nil {
		t.Fatalf("GET after second restart: %v", err)
	}
	if body3 == "v1" || (resp3.Header.Get("X-Cloudflared-Cache") == "HIT" && body3 == "v1") {
		t.Fatalf("recovery-persisted mark lost across second restart: body=%q", body3)
	}
}

// J2: a corrupt, unreadable or invalid journal fails recovery closed; the
// engine keeps serving passthrough (tunnel continuity) instead of silently
// ignoring possibly unfinished invalidations.
func TestPD06AJournalCorruptFailsClosed(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	journalPath, err := layout.invalidationsPath()
	if err != nil {
		t.Fatalf("journal path: %v", err)
	}
	if err := os.MkdirAll(layout.tmpDir(), 0o755); err != nil {
		t.Fatalf("mkdir tmp: %v", err)
	}
	if err := os.WriteFile(journalPath, []byte("{\"version\":1,\"invalidations\":{\"zz\":1}"), 0o600); err != nil {
		t.Fatalf("write corrupt journal: %v", err)
	}

	st := newStoreWithLimits(layout, newStoreFS(), func() time.Time { return t4cNow }, t5Limits())
	if err := st.recover(context.Background()); err == nil {
		t.Fatal("recover must fail closed on a corrupt journal")
	}
	if st.ready() {
		t.Fatal("store must not be ready after a corrupt journal")
	}

	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "direct", nil), nil
	}}
	resp, body, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), origin)
	if err != nil {
		t.Fatalf("passthrough GET over failed store: %v", err)
	}
	if resp.StatusCode != http.StatusOK || body != "direct" {
		t.Fatalf("passthrough GET status=%d body=%q, want 200 direct (tunnel must continue)", resp.StatusCode, body)
	}
	if got := origin.count(); got != 1 {
		t.Fatalf("origin calls = %d, want 1", got)
	}
}

// J3: a fully successful invalidation clears its journal record; a restart
// finds an empty journal and registers nothing (the objects are gone).
func TestPD06AJournalClearsAfterSuccessfulInvalidation(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	seed := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v1", nil), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")
	pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")

	unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "posted", nil), nil
	}}
	if _, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin); err != nil {
		t.Fatalf("POST roundtrip: %v", err)
	}
	if got := st.objectCount(); got != 0 {
		t.Fatalf("object count after successful invalidation = %d, want 0", got)
	}
	requireJournalEmpty(t, st, layout)

	st2 := t6NewStore(t, layout)
	if got := st2.objectCount(); got != 0 {
		t.Fatalf("recovered object count = %d, want 0", got)
	}
	requireJournalEmpty(t, st2, layout)
}

// J4 (concurrent/generation boundary): a new generation published after the
// invalidation fence is not deleted by the pass, and after a restart the
// leftover journal record only costs it one conditional revalidation — it
// still serves its own NEW content, never the invalidated one.
func TestPD06AJournalNewGenerationRevalidatesOnceNotWrongContent(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	seed := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v1", map[string]string{"Cache-Control": "max-age=3600", "ETag": "e1"}), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")
	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}

	// Make the invalidation of the old generation restart-unsafe.
	origCreateTemp := st.fs.createTemp
	origRemove := st.fs.remove
	st.fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if pattern == "meta-*.meta" {
			return nil, errT4DInjected
		}
		return origCreateTemp(dir, pattern)
	}
	st.fs.remove = func(path string) error {
		if path == paths.Metadata || path == paths.Body {
			return errT4DInjected
		}
		return origRemove(path)
	}
	unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "posted", nil), nil
	}}
	if _, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin); err != nil {
		t.Fatalf("POST roundtrip: %v", err)
	}
	if records := journalRecords(t, st, layout); len(records) != 1 {
		t.Fatalf("journal records = %v, want the unsafe base kept", records)
	}
	st.fs.createTemp = origCreateTemp
	st.fs.remove = origRemove

	// Post-invalidation traffic refreshes the object. The first GET's
	// revalidation is fenced by design (an invalidated generation must not
	// be replaced through the old-generation retire path), so it drops the
	// leftover generation and serves the new body; the second GET stores the
	// new generation through a plain MISS fill.
	replace := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
		if call == 1 && req.Header.Get("If-None-Match") != "e1" {
			t.Errorf("first revalidation must carry the stored validator, got %q", req.Header.Get("If-None-Match"))
		}
		return pd06aResp(http.StatusOK, "v2", map[string]string{"Cache-Control": "max-age=3600", "ETag": "e2"}), nil
	}}
	_, first, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), replace)
	if err != nil {
		t.Fatalf("fenced revalidation GET: %v", err)
	}
	if first != "v2" {
		t.Fatalf("fenced revalidation GET body=%q, want v2", first)
	}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), replace, "v2")
	pd06aCacheHit(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), replace, "v2")

	// Restart: the new generation survives and serves its own content, but
	// the leftover record forces exactly one conditional validation first.
	st2 := t6NewStore(t, layout)
	eng2 := t6Engine(t, st2, &now)
	validated := &pd06aOrigin{fn: func(req *http.Request, call int) (*http.Response, error) {
		if call == 1 {
			if got := req.Header.Get("If-None-Match"); got != "e2" {
				t.Errorf("journal-forced revalidation must carry e2, got %q", got)
			}
			return pd06aResp(http.StatusNotModified, "", map[string]string{"ETag": "e2"}), nil
		}
		t.Errorf("unexpected origin call %d", call)
		return pd06aResp(http.StatusInternalServerError, "boom", nil), nil
	}}
	resp2, body2, err := pd06aRTT(t, eng2, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), validated)
	if err != nil {
		t.Fatalf("GET after restart: %v", err)
	}
	if body2 != "v2" || resp2.Header.Get("X-Cloudflared-Cache") != "HIT" {
		t.Fatalf("GET after restart body=%q cache=%q, want v2 HIT via 304 (new generation content, validated)", body2, resp2.Header.Get("X-Cloudflared-Cache"))
	}
	if got := validated.count(); got != 1 {
		t.Fatalf("origin calls = %d, want exactly one conditional validation", got)
	}
	requireJournalEmpty(t, st2, layout)
}

// J5 (degradation): when the journal itself cannot be written, the
// in-memory invalidation still completes, and the store degrades closed —
// cache ops bypass to the origin while the tunnel keeps running.
func TestPD06AJournalWriteFailureDegradesCache(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	seed := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v1", nil), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")
	origCreateTemp := st.fs.createTemp
	st.fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if pattern == "inv-*.json" {
			return nil, errT4DInjected
		}
		return origCreateTemp(dir, pattern)
	}

	unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "posted", nil), nil
	}}
	postResp, postBody, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin)
	if err != nil {
		t.Fatalf("POST roundtrip: %v", err)
	}
	if postResp.StatusCode != http.StatusOK || postBody != "posted" {
		t.Fatalf("POST status=%d body=%q, want 200 posted (tunnel unaffected)", postResp.StatusCode, postBody)
	}
	// The in-memory invalidation still removed the objects; nothing was
	// durably recorded, and the store degraded instead of pretending.
	if got := st.objectCount(); got != 0 {
		t.Fatalf("object count after unwritable journal = %d, want 0 (in-memory pass still ran)", got)
	}
	if st.ready() {
		t.Fatal("store must degrade after an unwritable invalidation journal")
	}
	requireJournalEmpty(t, st, layout)

	// Degraded cache still serves clients through the origin.
	after := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "direct", nil), nil
	}}
	degradedResp, degradedBody, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), after)
	if err != nil {
		t.Fatalf("GET over degraded store: %v", err)
	}
	if degradedResp.StatusCode != http.StatusOK || degradedBody != "direct" {
		t.Fatalf("GET over degraded store status=%d body=%q, want 200 direct", degradedResp.StatusCode, degradedBody)
	}
}

// J6 (pre-seeded and duplicate records): a journal written before a restart
// applies its intent to matching entries, persists the marks, prunes itself,
// and duplicate records for one base collapse into a single protection.
func TestPD06AJournalPreSeededRecordAppliesAndPrunes(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	id := t4cIdentityN(3)
	t4cObject(t, layout, id, 1, "seeded", nil)

	journalPath, err := layout.invalidationsPath()
	if err != nil {
		t.Fatalf("journal path: %v", err)
	}
	duplicate := "{\"version\":1,\"invalidations\":{\"" + id.BaseKeyHash + "\":5,\"" + id.BaseKeyHash + "\":9}}"
	if err := os.WriteFile(journalPath, []byte(duplicate), 0o600); err != nil {
		t.Fatalf("write journal: %v", err)
	}

	st := newStoreWithLimits(layout, newStoreFS(), func() time.Time { return t4cNow }, t5Limits())
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if !st.ready() {
		t.Fatal("store must be ready after applying a valid journal")
	}
	entry, ok := st.entry(id)
	if !ok {
		t.Fatal("seeded object must be registered")
	}
	if !entry.Freshness.Revalidate {
		t.Fatal("journal record must force the entry to must-revalidate")
	}
	meta, err := st.readMetadata(id)
	if err != nil || !meta.Freshness.Revalidate {
		t.Fatalf("recovery must persist the mark durably: meta=%v err=%v", meta.Freshness.Revalidate, err)
	}
	requireJournalEmpty(t, st, layout)

	// A second restart keeps the protection through the persisted mark even
	// though the journal is now empty.
	st2 := newStoreWithLimits(layout, newStoreFS(), func() time.Time { return t4cNow }, t5Limits())
	if err := st2.recover(context.Background()); err != nil {
		t.Fatalf("second recover: %v", err)
	}
	entry2, ok := st2.entry(id)
	if !ok || !entry2.Freshness.Revalidate {
		t.Fatalf("persisted mark lost across restart: ok=%v entry=%+v", ok, entry2.Freshness)
	}
}

// J7 (crash during clear): when the completion write fails, the record stays
// on disk and keeps protecting; a later recovery prunes it once the objects
// are gone.
func TestPD06AJournalClearFailureKeepsRecord(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)

	seed := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "v1", nil), nil
	}}
	pd06aCacheGET(t, eng, pd06aReq(t, http.MethodGet, "example.com", "/assets/app.css", "gzip"), seed, "v1")
	entry := f8SingleEntry(t, st)

	// Allow the intent write, fail the completion write.
	invWrites := 0
	origCreateTemp := st.fs.createTemp
	st.fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if pattern == "inv-*.json" {
			invWrites++
			if invWrites > 1 {
				return nil, errT4DInjected
			}
		}
		return origCreateTemp(dir, pattern)
	}
	unsafeOrigin := &pd06aOrigin{fn: func(_ *http.Request, _ int) (*http.Response, error) {
		return pd06aResp(http.StatusOK, "posted", nil), nil
	}}
	if _, _, err := pd06aRTT(t, eng, pd06aReq(t, http.MethodPost, "example.com", "/assets/app.css", "gzip"), unsafeOrigin); err != nil {
		t.Fatalf("POST roundtrip: %v", err)
	}
	if got := st.objectCount(); got != 0 {
		t.Fatalf("object count = %d, want 0 (pass itself succeeded)", got)
	}
	records := journalRecords(t, st, layout)
	if len(records) != 1 {
		t.Fatalf("journal records = %v, want the record kept after a failed clear", records)
	}
	if _, ok := records[entry.Identity.BaseKeyHash]; !ok {
		t.Fatalf("kept record missing base %s: %v", entry.Identity.BaseKeyHash, records)
	}

	// The kept record only over-protects: recovery prunes it because the
	// objects are gone.
	st2 := t6NewStore(t, layout)
	if got := st2.objectCount(); got != 0 {
		t.Fatalf("recovered object count = %d, want 0", got)
	}
	requireJournalEmpty(t, st2, layout)
}

// Guard against regressions in the strict parser: oversized, wrong-version
// and invalid-record journals all fail closed instead of loading.
func TestPD06AJournalRejectsInvalidFiles(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{"wrong version", `{"version":2,"invalidations":{}}`},
		{"invalid base", `{"version":1,"invalidations":{"zz":1}}`},
		{"zero seq", `{"version":1,"invalidations":{"` + strings.Repeat("ab", 32) + `":0}}`},
		{"not json", `nonsense`},
		{"empty file", ``},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layout := newObjectLayout(t.TempDir())
			if err := os.MkdirAll(layout.tmpDir(), 0o755); err != nil {
				t.Fatalf("mkdir tmp: %v", err)
			}
			journalPath, err := layout.invalidationsPath()
			if err != nil {
				t.Fatalf("journal path: %v", err)
			}
			if err := os.WriteFile(journalPath, []byte(tc.content), 0o600); err != nil {
				t.Fatalf("write journal: %v", err)
			}
			if _, err := loadInvalidationJournal(newStoreFS(), layout); err == nil {
				t.Fatalf("invalid journal must fail closed: %q", tc.content)
			}
		})
	}
}
