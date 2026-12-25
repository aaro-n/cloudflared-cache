package cache

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestPD06AStoreInvalidateBaseKeyFencesWriter(t *testing.T) {
	st, _ := t5NewStore(t, newStoreFS(), t5Limits())
	var baseBytes, variantOne, variantTwo, otherBytes, otherVariant [32]byte
	baseBytes[1] = 100
	variantOne[0] = 1
	variantTwo[0] = 2
	otherBytes[1] = 200
	otherVariant[0] = 1
	baseA := newObjectIdentity(baseBytes, variantOne)
	baseA2 := newObjectIdentity(baseBytes, variantTwo)
	otherBase := newObjectIdentity(otherBytes, otherVariant)

	// Commit one variant under baseA and one object under a different base.
	commit := func(id objectIdentity, body string) {
		t.Helper()
		meta := t4dMetadata(t, id, body)
		lease, err := st.acquireWrite(context.Background(), id)
		if err != nil {
			t.Fatalf("acquire write: %v", err)
		}
		defer lease.release()
		if _, err := st.commitObject(context.Background(), lease, meta, strings.NewReader(body), 1024, durabilityNone); err != nil {
			t.Fatalf("commit object: %v", err)
		}
	}
	commit(baseA, "variant-one")
	commit(otherBase, "other")

	// A writer for a second variant has acquired its lease but not committed.
	metaA2 := t4dMetadata(t, baseA2, "variant-two")
	inflight, err := st.acquireWrite(context.Background(), baseA2)
	if err != nil {
		t.Fatalf("acquire inflight write: %v", err)
	}
	beforeFence := st.generations[indexKeyFor(baseA2)]
	if err := st.invalidateBaseKey(context.Background(), baseA.BaseKeyHash); err != nil {
		t.Fatalf("invalidateBaseKey: %v", err)
	}
	afterFence := st.generations[indexKeyFor(baseA2)]
	if afterFence <= beforeFence {
		t.Fatalf("generation fence for inflight variant did not advance: %d -> %d", beforeFence, afterFence)
	}
	if _, err := st.commitObject(context.Background(), inflight, metaA2, strings.NewReader("variant-two"), 1024, durabilityNone); !errors.Is(err, errGenerationStale) {
		t.Fatalf("inflight commit err = %v, want errGenerationStale", err)
	}
	inflight.release()

	if got := st.objectCount(); got != 1 {
		t.Fatalf("object count = %d, want 1 (other base only)", got)
	}
	if _, ok := st.entry(otherBase); !ok {
		t.Fatal("object under another base key must survive invalidation")
	}
	if _, ok := st.entry(baseA); ok {
		t.Fatal("variant under invalidated base key must be removed")
	}
}

func pd06aVariantID(t *testing.T, baseSeed, variantSeed byte) objectIdentity {
	t.Helper()
	var b, v [32]byte
	b[1] = baseSeed
	v[0] = variantSeed
	return newObjectIdentity(b, v)
}

func TestPD06ASequenceOnlyRejectionRestoresExistingMetadata(t *testing.T) {
	st, layout := t5NewStore(t, newStoreFS(), t5Limits())
	id := pd06aVariantID(t, 152, 1)
	oldMeta := t4dMetadata(t, id, "old")
	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire write: %v", err)
	}
	if _, err := st.commitObject(context.Background(), lease, oldMeta, strings.NewReader("old"), 1024, durabilityNone); err != nil {
		t.Fatalf("commit old: %v", err)
	}
	lease.release()

	newMeta := t4dMetadata(t, id, "new")
	sw, err := st.beginStreamWithInvalidation(context.Background(), id, newMeta, 1024, durabilityNone, invalidationSnapshot{baseToken: 999})
	if err != nil {
		t.Fatalf("begin stream: %v", err)
	}
	if _, err := sw.Write([]byte("new")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := sw.finish(context.Background(), 3, true); !errors.Is(err, errGenerationStale) {
		t.Fatalf("finish err = %v, want errGenerationStale", err)
	}

	entry, ok := st.entry(id)
	if !ok || entry.Generation != 1 {
		t.Fatalf("entry after rejected replacement = %+v ok=%v, want generation 1", entry, ok)
	}
	meta, err := st.readMetadata(id)
	if err != nil {
		t.Fatalf("read restored metadata: %v", err)
	}
	if meta.BodySHA256 != oldMeta.BodySHA256 || meta.BodyLength != oldMeta.BodyLength {
		t.Fatalf("restored metadata body=%d/%s, want %d/%s", meta.BodyLength, meta.BodySHA256, oldMeta.BodyLength, oldMeta.BodySHA256)
	}
	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		t.Fatalf("open restored object: %v", err)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read restored body: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close restored body: %v", err)
	}
	if string(body) != "old" {
		t.Fatalf("restored body = %q, want old", body)
	}
	if got := st.objectCount(); got != 1 {
		t.Fatalf("object count = %d, want 1", got)
	}
	t5RequireTmpEmpty(t, layout)
}

func TestPD06AInvalidationDuringRetireSuccessPath(t *testing.T) {
	id := pd06aVariantID(t, 150, 1)
	baseFS := newStoreFS()
	layout := newObjectLayout(t.TempDir())
	metaPath, err := layout.metadataPath(id)
	if err != nil {
		t.Fatalf("metadataPath: %v", err)
	}
	origRemove := baseFS.remove
	removeStarted := make(chan struct{})
	releaseRemove := make(chan struct{})
	var once sync.Once
	fs := baseFS
	fs.remove = func(path string) error {
		if path == metaPath {
			once.Do(func() {
				close(removeStarted)
				<-releaseRemove
			})
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})

	meta := t4dMetadata(t, id, "old")
	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire write: %v", err)
	}
	if _, err := st.commitObject(context.Background(), lease, meta, strings.NewReader("old"), 1024, durabilityNone); err != nil {
		t.Fatalf("commit: %v", err)
	}
	lease.release()

	type retireResult struct {
		outcome retireOutcome
		err     error
	}
	retired := make(chan retireResult, 1)
	go func() {
		outcome, err := st.retireObjectIfGeneration(context.Background(), id, 1)
		retired <- retireResult{outcome: outcome, err: err}
	}()
	<-removeStarted
	if err := st.invalidateBaseKey(context.Background(), id.BaseKeyHash); err != nil {
		t.Fatalf("invalidateBaseKey: %v", err)
	}
	close(releaseRemove)
	res := <-retired
	if res.err != nil || res.outcome != retireOutcomeRetired {
		t.Fatalf("retire outcome=%v err=%v, want retired/nil", res.outcome, res.err)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("retired object must remain absent from the index")
	}
	if !st.ready() {
		t.Fatalf("store must remain ready after coordinated retirement/invalidation, fault=%q", st.storeFault)
	}
	if got := st.generations[indexKeyFor(id)]; got != 2 {
		t.Fatalf("generation fence = %d, want 2", got)
	}
}

func TestPD06AInvalidationDuringRetireRollbackNeverResurrects(t *testing.T) {
	id := pd06aVariantID(t, 151, 1)
	baseFS := newStoreFS()
	layout := newObjectLayout(t.TempDir())
	metaPath, err := layout.metadataPath(id)
	if err != nil {
		t.Fatalf("metadataPath: %v", err)
	}
	origRemove := baseFS.remove
	removeStarted := make(chan struct{})
	releaseRemove := make(chan struct{})
	var once sync.Once
	failMetaRemove := int32(1)
	fs := baseFS
	fs.remove = func(path string) error {
		if path == metaPath && atomic.LoadInt32(&failMetaRemove) == 1 {
			once.Do(func() {
				close(removeStarted)
				<-releaseRemove
				atomic.StoreInt32(&failMetaRemove, 0)
			})
			return errT4DInjected
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})

	meta := t4dMetadata(t, id, "old")
	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire write: %v", err)
	}
	if _, err := st.commitObject(context.Background(), lease, meta, strings.NewReader("old"), 1024, durabilityNone); err != nil {
		t.Fatalf("commit: %v", err)
	}
	lease.release()

	type retireResult struct {
		outcome retireOutcome
		err     error
	}
	retired := make(chan retireResult, 1)
	go func() {
		outcome, err := st.retireObjectIfGeneration(context.Background(), id, 1)
		retired <- retireResult{outcome: outcome, err: err}
	}()
	<-removeStarted
	if err := st.invalidateBaseKey(context.Background(), id.BaseKeyHash); err != nil {
		t.Fatalf("invalidateBaseKey: %v", err)
	}
	close(releaseRemove)
	res := <-retired
	if res.outcome != retireOutcomeUncertain {
		t.Fatalf("retire outcome=%v err=%v, want uncertain", res.outcome, res.err)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("rolled-back retirement must not resurrect an invalidated index entry")
	}
	if st.ready() {
		t.Fatalf("uncertain metadata retirement must fail closed, fault=%q", st.storeFault)
	}

	// Maintenance retries the metadata delete; once it succeeds the store
	// returns to ready and the object stays absent.
	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain: %v", err)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("maintenance must not resurrect the invalidated object")
	}
	if !st.ready() {
		t.Fatalf("store must recover after metadata retry, fault=%q", st.storeFault)
	}
	if got := st.generations[indexKeyFor(id)]; got != 2 {
		t.Fatalf("generation fence after retry = %d, want 2", got)
	}
}
