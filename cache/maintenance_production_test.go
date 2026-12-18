package cache

// Production lifecycle coverage for batch A:
// ordinary bodyRetry, trashRetry, and ENOSPC/EDQUOT writable recovery must
// advance from real production trigger paths without calling maintain.

import (
	"context"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestT4EBodyRetryFromProductionWrite(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	var oldBodyPath string
	failRemove := false
	fs.remove = func(path string) error {
		if failRemove && path == oldBodyPath {
			return errT4DInjected
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(70)
	first, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("commit old: %v", err)
	}
	oldBodyPath = first.BodyPath

	failRemove = true
	second, err := t4eTryCommit(t, st, id, "new")
	if err != nil {
		t.Fatalf("commit new: %v", err)
	}
	if _, err := os.Stat(first.BodyPath); err != nil {
		t.Fatalf("old body must remain after failed delete: %v", err)
	}
	wantUsage := first.BodyLength + second.BodyLength + second.MetadataLength
	if usage, _ := st.usageState(); usage != wantUsage {
		t.Fatalf("usage = %d, want %d", usage, wantUsage)
	}

	// The next production write triggers queued body deletion retry without
	// an explicit maintain call.
	failRemove = false
	id2 := t4cIdentityN(71)
	third, err := t4eTryCommit(t, st, id2, "other")
	if err != nil {
		t.Fatalf("commit other: %v", err)
	}
	if _, err := os.Stat(first.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("production write must retry old body deletion: %v", err)
	}
	wantUsage = second.BodyLength + second.MetadataLength + third.BodyLength + third.MetadataLength
	if usage, _ := st.usageState(); usage != wantUsage {
		t.Fatalf("usage after retry = %d, want %d", usage, wantUsage)
	}
	if cur, ok := st.entry(id); !ok || cur.Generation != second.Generation {
		t.Fatalf("current entry = %+v ok=%v, want generation %d", cur, ok, second.Generation)
	}
	if _, err := os.Stat(second.BodyPath); err != nil {
		t.Fatalf("current generation body must survive: %v", err)
	}
}

func TestT4ETrashRetryFromProductionWrite(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	failTrash := true
	fs.remove = func(path string) error {
		if failTrash && strings.Contains(path, string(os.PathSeparator)+"trash"+string(os.PathSeparator)) {
			return errT4DInjected
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(72)
	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := st.evict(context.Background(), id); err != nil {
		t.Fatalf("evict: %v", err)
	}
	trashPath, err := layout.trashBodyPath(id, published.Generation)
	if err != nil {
		t.Fatalf("trash path: %v", err)
	}
	if _, err := os.Stat(trashPath); err != nil {
		t.Fatalf("trash file must remain after failed delete: %v", err)
	}
	if usage, _ := st.usageState(); usage != published.BodyLength {
		t.Fatalf("usage = %d, want trash bytes %d", usage, published.BodyLength)
	}

	failTrash = false
	id2 := t4cIdentityN(73)
	second, err := t4eTryCommit(t, st, id2, "next")
	if err != nil {
		t.Fatalf("commit next: %v", err)
	}
	if _, err := os.Stat(trashPath); !os.IsNotExist(err) {
		t.Fatalf("production write must retry trash deletion: %v", err)
	}
	wantUsage := second.BodyLength + second.MetadataLength
	if usage, _ := st.usageState(); usage != wantUsage {
		t.Fatalf("usage after trash retry = %d, want %d", usage, wantUsage)
	}
}

func TestT4EENOSPCRecoveryFromProductionWrite(t *testing.T) {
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
	id := t4cIdentityN(74)

	fail = true
	if _, err := t4eTryCommit(t, st, id, "hello"); !errors.Is(err, syscall.ENOSPC) || !errors.Is(err, errStorageUnavailable) {
		t.Fatalf("commit error = %v", err)
	}
	if st.writableState() {
		t.Fatal("writes must be disabled after ENOSPC")
	}
	if _, err := t4eTryCommit(t, st, id, "hello"); !errors.Is(err, errStorageUnavailable) {
		t.Fatalf("second commit error = %v, want storage unavailable", err)
	}

	// Space recovers; the next production write must re-probe and succeed.
	fail = false
	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit after space recovery: %v", err)
	}
	if !st.writableState() {
		t.Fatal("writes must recover from production write path")
	}
	if _, err := os.Stat(published.BodyPath); err != nil {
		t.Fatalf("published body missing: %v", err)
	}
	if usage, _ := st.usageState(); usage != published.BodyLength+published.MetadataLength {
		t.Fatalf("usage = %d, want %d", usage, published.BodyLength+published.MetadataLength)
	}
}

func TestT4EEDQUOTRecoveryFromProductionWrite(t *testing.T) {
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
	id := t4cIdentityN(75)

	fail = true
	if _, err := t4eTryCommit(t, st, id, "hello"); !errors.Is(err, syscall.EDQUOT) {
		t.Fatalf("commit error = %v, want EDQUOT", err)
	}
	if st.writableState() {
		t.Fatal("writes must be disabled after EDQUOT")
	}
	// While quota is still blocked, production retry must not recover.
	if _, err := t4eTryCommit(t, st, id, "hello"); !errors.Is(err, errStorageUnavailable) {
		t.Fatalf("blocked retry error = %v, want storage unavailable", err)
	}
	if st.writableState() {
		t.Fatal("failed quota probe must keep writes disabled")
	}

	fail = false
	published, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit after quota recovery: %v", err)
	}
	if !st.writableState() {
		t.Fatal("a successful production probe must re-enable writes")
	}
	if _, err := os.Stat(published.BodyPath); err != nil {
		t.Fatalf("published body missing: %v", err)
	}
	if usage, _ := st.usageState(); usage != published.BodyLength+published.MetadataLength {
		t.Fatalf("usage = %d, want %d", usage, published.BodyLength+published.MetadataLength)
	}
}
