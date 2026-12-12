package cache

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func t4eStore(t *testing.T, layout objectLayout, fs storeFS, limits storeLimits) *store {
	t.Helper()
	st := newStoreWithLimits(layout, fs, func() time.Time { return t4cNow }, limits)
	if err := st.recover(context.Background()); err != nil {
		t.Fatalf("recover: %v", err)
	}
	return st
}

func t4eTryCommit(t *testing.T, st *store, id objectIdentity, body string) (publishedObject, error) {
	t.Helper()
	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		return publishedObject{}, err
	}
	defer lease.release()
	return st.commitObject(
		context.Background(),
		lease,
		t4dMetadata(t, id, body),
		strings.NewReader(body),
		1024,
		durabilityNone,
	)
}

func t4eCommitError(t *testing.T, st *store, id objectIdentity, body string) error {
	t.Helper()
	lease, err := st.acquireWrite(context.Background(), id)
	if err != nil {
		return err
	}
	defer lease.release()
	_, err = st.commitObject(
		context.Background(),
		lease,
		t4dMetadata(t, id, body),
		strings.NewReader(body),
		1024,
		durabilityNone,
	)
	return err
}

func TestT4ESmallBudgetAccountsMetadata(t *testing.T) {
	body := "hello"
	id := t4cIdentityN(1)
	meta := t4dMetadata(t, id, body)
	estimate := estimateMetadataLength(meta, int64(len(body)))
	maxSize := int64(len(body)) + estimate

	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{MaxSize: maxSize, MaxObjectSize: int64(len(body))})
	published, err := t4eTryCommit(t, st, id, body)
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	usage, reserved := st.usageState()
	if usage != published.BodyLength+published.MetadataLength {
		t.Fatalf("usage = %d, want body+metadata %d", usage, published.BodyLength+published.MetadataLength)
	}
	if usage > maxSize {
		t.Fatalf("usage = %d exceeds MaxSize %d", usage, maxSize)
	}
	if reserved != 0 {
		t.Fatalf("reserved = %d", reserved)
	}
}

func TestT4ESmallBudgetRejectsMetadataOverflow(t *testing.T) {
	body := "hello"
	id := t4cIdentityN(1)
	meta := t4dMetadata(t, id, body)
	estimate := estimateMetadataLength(meta, int64(len(body)))
	maxSize := int64(len(body)) + estimate - 1

	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{MaxSize: maxSize, MaxObjectSize: int64(len(body))})
	if _, err := t4eTryCommit(t, st, id, body); !errors.Is(err, errCapacityExceeded) {
		t.Fatalf("commit error = %v", err)
	}
	t4cRequireCount(t, st, 0)
	if usage, _ := st.usageState(); usage != 0 {
		t.Fatalf("usage after rejection = %d", usage)
	}
	paths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cRequireMissing(t, paths.Metadata)
	t4cRequireMissing(t, paths.Body)
}

func TestT4ECommitNeverExceedsMaxSize(t *testing.T) {
	body := "hello"
	firstID := t4cIdentityN(1)
	meta := t4dMetadata(t, firstID, body)
	estimate := estimateMetadataLength(meta, int64(len(body)))
	maxSize := int64(len(body)) + estimate

	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{MaxSize: maxSize, MaxObjectSize: int64(len(body))})
	if _, err := t4eTryCommit(t, st, firstID, body); err != nil {
		t.Fatalf("first commit: %v", err)
	}
	if usage, _ := st.usageState(); usage != maxSize {
		t.Fatalf("usage = %d, want %d", usage, maxSize)
	}

	if _, err := t4eTryCommit(t, st, t4cIdentityN(2), body); !errors.Is(err, errCapacityExceeded) {
		t.Fatalf("second commit error = %v", err)
	}
	if usage, _ := st.usageState(); usage > maxSize {
		t.Fatalf("usage = %d exceeds MaxSize %d", usage, maxSize)
	}
	t4cRequireCount(t, st, 1)
}

func TestT4EConcurrentCommitsRespectMetadataBudget(t *testing.T) {
	body := "hello"
	meta := t4dMetadata(t, t4cIdentityN(1), body)
	estimate := estimateMetadataLength(meta, int64(len(body)))
	maxSize := int64(len(body)) + estimate

	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{MaxSize: maxSize, MaxObjectSize: int64(len(body))})

	const workers = 8
	start := make(chan struct{})
	results := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n byte) {
			defer wg.Done()
			<-start
			results <- t4eCommitError(t, st, t4cIdentityN(n), body)
		}(byte(i + 1))
	}
	close(start)
	wg.Wait()
	close(results)

	success := 0
	capacityErrors := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, errCapacityExceeded):
			capacityErrors++
		default:
			t.Fatalf("unexpected commit error: %v", err)
		}
	}
	if success != 1 || capacityErrors != workers-1 {
		t.Fatalf("success=%d capacityErrors=%d", success, capacityErrors)
	}
	if usage, _ := st.usageState(); usage > maxSize {
		t.Fatalf("usage = %d exceeds MaxSize %d", usage, maxSize)
	}
	t4cRequireCount(t, st, 1)
}

func TestT4ECapacityRejectsBeforeWrite(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{MaxSize: 100, MaxObjectSize: 1024})
	id := t4cIdentityN(1)

	if _, err := t4eTryCommit(t, st, id, "hello"); !errors.Is(err, errCapacityExceeded) {
		t.Fatalf("commit error = %v", err)
	}
	t4cRequireCount(t, st, 0)
	paths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cRequireMissing(t, paths.Metadata)
	t4cRequireMissing(t, paths.Body)
}

func TestT4EMinFreeBytesDisabled(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fs.freeBytes = func(string) (uint64, error) { return 0, nil }
	st := t4eStore(t, layout, fs, storeLimits{MinFreeBytes: 0})
	if _, err := t4eTryCommit(t, st, t4cIdentityN(1), "hello"); err != nil {
		t.Fatalf("commit with disabled threshold: %v", err)
	}
	t4cRequireCount(t, st, 1)
}

func TestT4EMinFreeBytesRejectsLowSpace(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fs.freeBytes = func(string) (uint64, error) { return 999, nil }
	st := t4eStore(t, layout, fs, storeLimits{MinFreeBytes: 1000})
	id := t4cIdentityN(1)

	if _, err := t4eTryCommit(t, st, id, "hello"); !errors.Is(err, errFreeSpaceLow) {
		t.Fatalf("commit error = %v", err)
	}
	t4cRequireCount(t, st, 0)
	paths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cRequireMissing(t, paths.Metadata)
	t4cRequireMissing(t, paths.Body)
}

func TestT4EMinFreeBytesAllowsSufficientSpace(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fs.freeBytes = func(string) (uint64, error) { return 1 << 30, nil }
	st := t4eStore(t, layout, fs, storeLimits{MinFreeBytes: 1000})
	if _, err := t4eTryCommit(t, st, t4cIdentityN(1), "hello"); err != nil {
		t.Fatalf("commit: %v", err)
	}
	t4cRequireCount(t, st, 1)
}

func TestT4EStatfsFailureRejects(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fs.freeBytes = func(string) (uint64, error) { return 0, errT4DInjected }
	st := t4eStore(t, layout, fs, storeLimits{MinFreeBytes: 1})
	id := t4cIdentityN(1)

	if _, err := t4eTryCommit(t, st, id, "hello"); !errors.Is(err, errDiskCheckFailed) {
		t.Fatalf("commit error = %v", err)
	}
	t4cRequireCount(t, st, 0)
	paths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	t4cRequireMissing(t, paths.Metadata)
	t4cRequireMissing(t, paths.Body)
}

func TestT4EConcurrentReservationsRespectBudget(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{MaxSize: 100})
	ctx := context.Background()

	reserved, err := st.reserveCommitCapacity(ctx, 60)
	if err != nil || reserved != 60 {
		t.Fatalf("first reserve = %d, %v", reserved, err)
	}
	if _, err := st.reserveCommitCapacity(ctx, 50); !errors.Is(err, errCapacityExceeded) {
		t.Fatalf("second reserve error = %v", err)
	}
	st.settleReservation(reserved)
	if reserved, err := st.reserveCommitCapacity(ctx, 50); err != nil || reserved != 50 {
		t.Fatalf("reserve after settle = %d, %v", reserved, err)
	}
}

func TestT4EENOSPCStopsAndRecovers(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fs.freeBytes = func(string) (uint64, error) { return 1 << 30, nil }
	fail := false
	origCreate := fs.createTemp
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if fail {
			return nil, syscall.ENOSPC
		}
		return origCreate(dir, pattern)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(1)
	fail = true

	_, err := t4eTryCommit(t, st, id, "hello")
	if !errors.Is(err, syscall.ENOSPC) || !errors.Is(err, errStorageUnavailable) {
		t.Fatalf("commit error = %v", err)
	}
	if st.writableState() {
		t.Fatal("writes must be disabled after ENOSPC")
	}
	if _, err := t4eTryCommit(t, st, id, "hello"); !errors.Is(err, errStorageUnavailable) {
		t.Fatalf("second commit error = %v", err)
	}

	fail = false
	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain: %v", err)
	}
	if !st.writableState() {
		t.Fatal("writes must recover after ENOSPC clears")
	}
	if _, err := t4eTryCommit(t, st, id, "hello"); err != nil {
		t.Fatalf("commit after recovery: %v", err)
	}
}

func TestT4EEDQUOTRequiresProbe(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fs.freeBytes = func(string) (uint64, error) { return 1 << 30, nil }
	fail := false
	origCreate := fs.createTemp
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if fail {
			return nil, syscall.EDQUOT
		}
		return origCreate(dir, pattern)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(1)
	fail = true

	if _, err := t4eTryCommit(t, st, id, "hello"); !errors.Is(err, syscall.EDQUOT) {
		t.Fatalf("commit error = %v", err)
	}
	if st.writableState() {
		t.Fatal("writes must be disabled after EDQUOT")
	}

	// Statfs looks healthy, but quota is still blocked: probe must fail.
	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain: %v", err)
	}
	if st.writableState() {
		t.Fatal("EDQUOT must not recover from Statfs alone")
	}

	fail = false
	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain after quota recovery: %v", err)
	}
	if !st.writableState() {
		t.Fatal("writes must recover after a successful quota probe")
	}
	if _, err := t4eTryCommit(t, st, id, "hello"); err != nil {
		t.Fatalf("commit after quota recovery: %v", err)
	}
}

func TestT4EEDQUOTProbeCleanupFailure(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fs.freeBytes = func(string) (uint64, error) { return 1 << 30, nil }
	failCreate := false
	origCreate := fs.createTemp
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if failCreate {
			return nil, syscall.EDQUOT
		}
		return origCreate(dir, pattern)
	}
	origRemove := fs.remove
	failProbeRemove := false
	fs.remove = func(path string) error {
		if failProbeRemove && strings.Contains(path, "probe-") {
			return errT4DInjected
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(1)
	failCreate = true

	if _, err := t4eTryCommit(t, st, id, "hello"); !errors.Is(err, syscall.EDQUOT) {
		t.Fatalf("commit error = %v", err)
	}
	failCreate = false
	failProbeRemove = true
	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain: %v", err)
	}
	if st.writableState() {
		t.Fatal("probe cleanup failure must not recover writes")
	}

	failProbeRemove = false
	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain after cleanup fix: %v", err)
	}
	if !st.writableState() {
		t.Fatal("writes must recover once probe cleanup succeeds")
	}
}

func TestT4ERecoveredWriteFailureReDisables(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fs.freeBytes = func(string) (uint64, error) { return 1 << 30, nil }
	fail := false
	origCreate := fs.createTemp
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if fail {
			return nil, syscall.EDQUOT
		}
		return origCreate(dir, pattern)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(1)

	fail = true
	if _, err := t4eTryCommit(t, st, id, "hello"); !errors.Is(err, syscall.EDQUOT) {
		t.Fatalf("commit error = %v", err)
	}
	fail = false
	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain: %v", err)
	}
	if !st.writableState() {
		t.Fatal("writes must recover")
	}

	fail = true
	if _, err := t4eTryCommit(t, st, id, "hello"); !errors.Is(err, syscall.EDQUOT) {
		t.Fatalf("commit after recovery error = %v", err)
	}
	if st.writableState() {
		t.Fatal("a failed post-recovery write must disable writes again")
	}
}

func TestT4EEMFILEOnlyFailsCurrentOperation(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fail := false
	origCreate := fs.createTemp
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if fail {
			return nil, syscall.EMFILE
		}
		return origCreate(dir, pattern)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(1)
	fail = true

	if _, err := t4eTryCommit(t, st, id, "hello"); !errors.Is(err, syscall.EMFILE) {
		t.Fatalf("commit error = %v", err)
	}
	if !st.writableState() {
		t.Fatal("EMFILE must not disable writes")
	}
	fail = false
	if _, err := t4eTryCommit(t, st, id, "hello"); err != nil {
		t.Fatalf("commit after EMFILE clears: %v", err)
	}
}

func TestT4ERejectionLeavesReadsWorking(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	st := t4eStore(t, layout, fs, storeLimits{})
	first := t4cIdentityN(1)
	if _, err := t4eTryCommit(t, st, first, "hello"); err != nil {
		t.Fatalf("commit: %v", err)
	}

	fs.freeBytes = func(string) (uint64, error) { return 0, nil }
	st.mu.Lock()
	st.limits.MinFreeBytes = 1 << 40
	st.mu.Unlock()
	if _, err := t4eTryCommit(t, st, t4cIdentityN(2), "second"); !errors.Is(err, errFreeSpaceLow) {
		t.Fatalf("commit error = %v", err)
	}

	reader, err := st.openObject(context.Background(), first)
	if err != nil {
		t.Fatalf("open existing: %v", err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read existing: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("body = %q", got)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}

func TestT4ECommitUsageAccounting(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(1)

	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	usage, reserved := st.usageState()
	if usage != published.BodyLength+published.MetadataLength {
		t.Fatalf("usage = %d, want %d", usage, published.BodyLength+published.MetadataLength)
	}
	if reserved != 0 {
		t.Fatalf("reserved = %d", reserved)
	}
	if err := st.invalidate(context.Background(), id); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	usage, _ = st.usageState()
	if usage != 0 {
		t.Fatalf("usage after invalidate = %d", usage)
	}
}
