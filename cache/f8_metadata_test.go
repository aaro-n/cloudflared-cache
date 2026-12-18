package cache

// F8 coverage for missing bodies, corrupt metadata, normal concurrent
// replacement, static corruption logs, and generation-safe invalidation.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func f8CorruptLogEngine(t *testing.T, st *store, buf *bytes.Buffer) *Engine {
	t.Helper()
	now := t4cNow
	eng := t6Engine(t, st, &now)
	eng.log = zerolog.New(buf).With().Str("component", "cache").Logger()
	return eng
}

func TestF8OpenMissingBodyIsInvalidatingObjectOpenError(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	now := t4cNow
	eng := t6Engine(t, st, &now)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if err := os.Remove(paths.Body); err != nil {
		t.Fatalf("remove body: %v", err)
	}

	_, gotEntry, err := st.openObjectEntry(t.Context(), entry.Identity)
	if !errors.Is(err, errObjectBodyMissing) {
		t.Fatalf("err = %v, want errObjectBodyMissing", err)
	}
	var ge f8GenerationError
	if !errors.As(err, &ge) {
		t.Fatalf("error must carry generation: %v", err)
	}
	if ge.Generation() != entry.Generation || !ge.Invalidate() {
		t.Fatalf("generation=%d invalidate=%v, want %d/true", ge.Generation(), ge.Invalidate(), entry.Generation)
	}
	if gotEntry.Generation != entry.Generation {
		t.Fatalf("returned entry generation = %d, want %d", gotEntry.Generation, entry.Generation)
	}
	f8RequireNoReadRefs(t, st, entry.Identity)
	if _, ok := st.entry(entry.Identity); !ok {
		t.Fatal("open must not delete before invalidation")
	}
}

func TestF8ServeHitMissingBodyInvalidatesAndLogsStatic(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	var buf bytes.Buffer
	eng := f8CorruptLogEngine(t, st, &buf)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if err := os.Remove(paths.Body); err != nil {
		t.Fatalf("remove body: %v", err)
	}

	req, decision, id := f8HitRequest(t, eng)
	if resp, ok := eng.serveHit(req, decision, id); ok || resp != nil {
		t.Fatalf("serveHit = (%v, %v), want miss", resp, ok)
	}
	if _, found := st.entry(id); found {
		t.Fatal("missing body must invalidate the pinned generation")
	}
	t4dRequireMissing(t, paths.Metadata)
	if usage, _ := st.usageState(); usage != 0 {
		t.Fatalf("usage after missing-body invalidation = %d, want 0", usage)
	}
	out := buf.String()
	if !strings.Contains(out, "cache_object_corrupt") {
		t.Fatalf("missing static corrupt log: %s", out)
	}
	if strings.Contains(out, layout.root) || strings.Contains(out, paths.Body) || strings.Contains(out, paths.Metadata) {
		t.Fatalf("log leaked path: %s", out)
	}
}

func TestF8ServeHitCorruptMetadataInvalidatesAndRecaches(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	var buf bytes.Buffer
	eng := f8CorruptLogEngine(t, st, &buf)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if err := os.WriteFile(paths.Metadata, []byte("{not-json"), 0o600); err != nil {
		t.Fatalf("corrupt metadata: %v", err)
	}

	origin2 := &t6Origin{build: func() *http.Response { return t5Response("fresh", nil) }}
	resp, body := t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin2)
	if resp.StatusCode != http.StatusOK || body != "fresh" {
		t.Fatalf("response = %d %q, want fresh origin", resp.StatusCode, body)
	}
	if origin2.count() != 1 {
		t.Fatalf("origin calls = %d, want 1", origin2.count())
	}
	newEntry, ok := st.entry(entry.Identity)
	if !ok || newEntry.Generation <= entry.Generation {
		t.Fatalf("entry after recache = %+v ok=%v, old gen %d", newEntry, ok, entry.Generation)
	}
	if !st.ready() {
		t.Fatal("store must stay ready after corrupt metadata invalidation")
	}
	if !strings.Contains(buf.String(), "cache_object_corrupt") {
		t.Fatalf("missing static corrupt log: %s", buf.String())
	}
}

func TestF8ServeHitSameGenerationMetadataLengthMismatchInvalidates(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	var buf bytes.Buffer
	eng := f8CorruptLogEngine(t, st, &buf)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	raw, err := os.ReadFile(paths.Metadata)
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	var meta storedMetadata
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	meta.BodyLength++
	raw, err = json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}
	if err := os.WriteFile(paths.Metadata, raw, 0o600); err != nil {
		t.Fatalf("write mismatched metadata: %v", err)
	}

	req, decision, id := f8HitRequest(t, eng)
	if resp, ok := eng.serveHit(req, decision, id); ok || resp != nil {
		t.Fatalf("serveHit = (%v, %v), want miss", resp, ok)
	}
	if _, found := st.entry(id); found {
		t.Fatal("same-generation metadata mismatch must invalidate")
	}
	t4dRequireMissing(t, paths.Metadata)
	t4dRequireMissing(t, paths.Body)
	if !strings.Contains(buf.String(), "cache_object_corrupt") {
		t.Fatalf("missing static corrupt log: %s", buf.String())
	}
}

func TestF8ServeHitNewerMetadataGenerationDoesNotInvalidatePinned(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	var buf bytes.Buffer
	eng := f8CorruptLogEngine(t, st, &buf)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	raw, err := os.ReadFile(paths.Metadata)
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	var meta storedMetadata
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	meta.Generation++
	raw, err = json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}
	if err := os.WriteFile(paths.Metadata, raw, 0o600); err != nil {
		t.Fatalf("write newer metadata: %v", err)
	}

	req, decision, id := f8HitRequest(t, eng)
	if resp, ok := eng.serveHit(req, decision, id); ok || resp != nil {
		t.Fatalf("serveHit = (%v, %v), want miss", resp, ok)
	}
	if cur, ok := st.entry(id); !ok || cur.Generation != entry.Generation {
		t.Fatalf("concurrent replacement must not invalidate pinned entry: %+v ok=%v", cur, ok)
	}
	if _, err := os.Stat(paths.Body); err != nil {
		t.Fatalf("pinned body must survive generation drift: %v", err)
	}
	if _, err := os.Stat(paths.Metadata); err != nil {
		t.Fatalf("newer metadata must survive generation drift: %v", err)
	}
	if strings.Contains(buf.String(), "cache_object_corrupt") {
		t.Fatalf("generation drift must not be logged as corruption: %s", buf.String())
	}
}

func TestF8ShortReadInvalidationLogsStaticReason(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	var buf bytes.Buffer
	eng := f8CorruptLogEngine(t, st, &buf)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	t6RoundTrip(t, eng, t6Req(http.MethodGet, "/assets/app.css", "gzip"), origin)

	entry := f8SingleEntry(t, st)
	paths, err := layout.paths(entry.Identity, entry.Generation)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	origOpen := st.fs.open
	st.fs.open = func(path string) (storeReadFile, error) {
		f, err := origOpen(path)
		if err != nil {
			return nil, err
		}
		if path != paths.Body {
			return f, nil
		}
		return &f8ShortReadFile{storeReadFile: f, limit: 2}, nil
	}
	defer func() { st.fs.open = origOpen }()

	req, decision, id := f8HitRequest(t, eng)
	resp, ok := eng.serveHit(req, decision, id)
	if !ok || resp == nil {
		t.Fatal("expected HIT for short-read injection")
	}
	if _, err := io.ReadAll(resp.Body); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("read err = %v, want io.ErrUnexpectedEOF", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "cache_object_corrupt") {
		t.Fatalf("short-read invalidation must log static event: %s", out)
	}
	if strings.Contains(out, layout.root) || strings.Contains(out, paths.Body) || strings.Contains(out, paths.Metadata) {
		t.Fatalf("short-read log leaked path: %s", out)
	}
}

func TestF8CorruptInvalidationDoesNotDeleteNewerGeneration(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	var buf bytes.Buffer
	eng := f8CorruptLogEngine(t, st, &buf)
	origin := &t6Origin{build: func() *http.Response { return t5Response("hello", nil) }}
	req := t6Req(http.MethodGet, "/assets/app.css", "gzip")
	t6RoundTrip(t, eng, req, origin)
	oldEntry := f8SingleEntry(t, st)
	id := oldEntry.Identity

	// Commit a newer generation, as a concurrent refresh would.
	newPub, err := t4eTryCommit(t, st, id, "newer")
	if err != nil {
		t.Fatalf("commit newer: %v", err)
	}
	usageBefore := t7Usage(t, st)

	eng.invalidateCorruptObject(id, oldEntry.Generation)
	cur, ok := st.entry(id)
	if !ok || cur.Generation != newPub.Generation {
		t.Fatalf("newer generation removed: entry=%+v ok=%v", cur, ok)
	}
	if _, err := os.Stat(newPub.BodyPath); err != nil {
		t.Fatalf("newer body removed: %v", err)
	}
	if _, err := os.Stat(newPub.MetadataPath); err != nil {
		t.Fatalf("newer metadata removed: %v", err)
	}
	if got := t7Usage(t, st); got != usageBefore {
		t.Fatalf("usage changed: %d want %d", got, usageBefore)
	}
	if strings.Contains(buf.String(), "cache_object_corrupt") {
		t.Fatalf("stale invalidation must not log corruption: %s", buf.String())
	}
}
