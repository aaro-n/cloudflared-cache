package cache

// CC-04: slow filesystem operations (statfs, metadata removal) must not hold
// store.mu, so a blocked disk operation for one key cannot stall unrelated
// reads or recovery, and accounting stays consistent when the lock is released.

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func cc04Read(t *testing.T, st *store, id objectIdentity, want string) error {
	t.Helper()
	reader, err := st.openObject(context.Background(), id)
	if err != nil {
		return err
	}
	data, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if readErr != nil {
		return readErr
	}
	if closeErr != nil {
		return closeErr
	}
	if string(data) != want {
		return errors.New("body mismatch")
	}
	return nil
}

func TestCC04BlockedFreeBytesDoesNotBlockHit(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origFree := fs.freeBytes
	block := false
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	fs.freeBytes = func(path string) (uint64, error) {
		if block {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		}
		return origFree(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{MinFreeBytes: 1})
	a := t4cIdentityN(40)
	if _, err := t4eTryCommit(t, st, a, "hello"); err != nil {
		t.Fatalf("commit a: %v", err)
	}

	block = true
	writeDone := make(chan error, 1)
	go func() {
		_, err := t4eTryCommit(t, st, t4cIdentityN(41), "world")
		writeDone <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("write did not reach statfs")
	}

	hitDone := make(chan error, 1)
	go func() { hitDone <- cc04Read(t, st, a, "hello") }()
	select {
	case err := <-hitDone:
		if err != nil {
			t.Fatalf("HIT while freeBytes blocked: %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("HIT blocked behind unrelated freeBytes statfs")
	}

	close(release)
	select {
	case err := <-writeDone:
		if err != nil {
			t.Fatalf("blocked write: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("write did not finish after statfs release")
	}
	block = false
}

func TestCC04SlowFreeBytesRecoveryDoesNotBlockHit(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	block := false
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	fs.freeBytes = func(string) (uint64, error) {
		if block {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		}
		return 1 << 30, nil
	}
	st := t4eStore(t, layout, fs, storeLimits{MinFreeBytes: 100})
	a := t4cIdentityN(44)
	if _, err := t4eTryCommit(t, st, a, "hello"); err != nil {
		t.Fatalf("commit a: %v", err)
	}

	origCreate := st.fs.createTemp
	st.fs.createTemp = func(string, string) (storeFile, error) { return nil, syscall.ENOSPC }
	if _, err := t4eTryCommit(t, st, t4cIdentityN(45), "fail"); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("commit error = %v, want ENOSPC", err)
	}
	st.fs.createTemp = origCreate
	if st.writableState() {
		t.Fatal("writes must stop after ENOSPC")
	}

	block = true
	recoverDone := make(chan struct{})
	go func() {
		st.recoverWritable(context.Background())
		close(recoverDone)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("recoverWritable did not reach statfs")
	}

	hitDone := make(chan error, 1)
	go func() { hitDone <- cc04Read(t, st, a, "hello") }()
	select {
	case err := <-hitDone:
		if err != nil {
			t.Fatalf("HIT during statfs recovery: %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("HIT blocked behind slow statfs recovery")
	}

	close(release)
	select {
	case <-recoverDone:
	case <-time.After(2 * time.Second):
		t.Fatal("recoverWritable did not finish")
	}
	block = false
	if !st.writableState() {
		t.Fatal("recoverWritable must re-enable writes after space recovers")
	}
}

func TestCC04BlockedMetadataRemoveDoesNotBlockOtherKeyHit(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	var targetMeta string
	block := false
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	fs.remove = func(path string) error {
		if block && path == targetMeta {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	a := t4cIdentityN(42)
	b := t4cIdentityN(43)
	pubA, err := t4eTryCommit(t, st, a, "aaa")
	if err != nil {
		t.Fatalf("commit a: %v", err)
	}
	if _, err := t4eTryCommit(t, st, b, "bbb"); err != nil {
		t.Fatalf("commit b: %v", err)
	}
	targetMeta = pubA.MetadataPath

	block = true
	invDone := make(chan error, 1)
	go func() { invDone <- st.invalidate(context.Background(), a) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("invalidate did not reach metadata remove")
	}

	hitDone := make(chan error, 1)
	go func() { hitDone <- cc04Read(t, st, b, "bbb") }()
	select {
	case err := <-hitDone:
		if err != nil {
			t.Fatalf("HIT other key during metadata remove: %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("HIT other key blocked behind metadata remove")
	}

	// The key being invalidated must not accept a new writer while its metadata
	// removal is in flight.
	if lease, err := st.acquireWrite(context.Background(), a); !errors.Is(err, errWriteLeaseBusy) {
		if lease != nil {
			lease.release()
		}
		t.Fatalf("acquire write during metadata removal = %v, want errWriteLeaseBusy", err)
	}

	close(release)
	select {
	case err := <-invDone:
		if err != nil {
			t.Fatalf("invalidate: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("invalidate did not finish after release")
	}
	block = false

	if _, ok := st.entry(a); ok {
		t.Fatal("invalidated entry must be removed")
	}
	t4dRequireMissing(t, pubA.MetadataPath)
	t4dRequireMissing(t, pubA.BodyPath)
	if err := cc04Read(t, st, b, "bbb"); err != nil {
		t.Fatalf("other key after invalidate: %v", err)
	}
	if usage, reserved := st.usageState(); reserved != 0 || usage <= 0 {
		t.Fatalf("usage=%d reserved=%d after invalidate", usage, reserved)
	}
}

func TestCC04MetadataRemoveFailureKeepsObjectAndReleasesKey(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	var targetMeta string
	fail := false
	fs.remove = func(path string) error {
		if fail && path == targetMeta {
			return errT4DInjected
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	a := t4cIdentityN(46)
	pub, err := t4eTryCommit(t, st, a, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	targetMeta = pub.MetadataPath

	fail = true
	if err := st.invalidate(context.Background(), a); !errors.Is(err, errT4DInjected) {
		t.Fatalf("invalidate = %v, want injected failure", err)
	}
	fail = false

	cur, ok := st.entry(a)
	if !ok || cur.Generation != pub.Generation {
		t.Fatalf("entry = %+v ok=%v, want generation %d", cur, ok, pub.Generation)
	}
	if err := cc04Read(t, st, a, "hello"); err != nil {
		t.Fatalf("open after failed invalidate: %v", err)
	}
	if got := cc03ReadMetaGeneration(t, st, a); got != pub.Generation {
		t.Fatalf("metadata generation = %d, want %d", got, pub.Generation)
	}
	if usage, _ := st.usageState(); usage != pub.BodyLength+pub.MetadataLength {
		t.Fatalf("usage = %d, want %d", usage, pub.BodyLength+pub.MetadataLength)
	}
	lease, err := st.acquireWrite(context.Background(), a)
	if err != nil {
		t.Fatalf("acquire after failed invalidate: %v", err)
	}
	lease.release()
	if err := st.invalidate(context.Background(), a); err != nil {
		t.Fatalf("retry invalidate: %v", err)
	}
	if _, ok := st.entry(a); ok {
		t.Fatal("retry invalidate must remove the entry")
	}
}

func TestCC04ConcurrentReserveAndEvictAccounting(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	fs.freeBytes = func(string) (uint64, error) {
		time.Sleep(time.Millisecond)
		return 1 << 30, nil
	}
	st := t4eStore(t, layout, fs, storeLimits{MaxSize: 2048, MinFreeBytes: 1})
	const workers = 8
	const rounds = 8
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				id := t4cIdentityN(byte((w*rounds+r)%200 + 1))
				lease, err := st.acquireWrite(context.Background(), id)
				if err != nil {
					if errors.Is(err, errWriteLeaseBusy) {
						continue
					}
					errCh <- err
					return
				}
				_, commitErr := st.commitObject(
					context.Background(),
					lease,
					t4dMetadata(t, id, "payload"),
					strings.NewReader("payload"),
					1024,
					durabilityNone,
				)
				lease.release()
				if commitErr != nil &&
					!errors.Is(commitErr, errCapacityExceeded) &&
					!errors.Is(commitErr, errGenerationStale) &&
					!errors.Is(commitErr, errWriteLeaseReleased) &&
					!errors.Is(commitErr, errFreeSpaceLow) {
					errCh <- commitErr
					return
				}
				if r%2 == 0 {
					if err := st.invalidate(context.Background(), id); err != nil &&
						!errors.Is(err, errWriteLeaseBusy) {
						errCh <- err
						return
					}
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	usage, reserved := st.usageState()
	if reserved != 0 {
		t.Fatalf("reserved = %d, want 0", reserved)
	}
	if usage < 0 {
		t.Fatalf("usage = %d", usage)
	}
	var indexed int64
	for _, entry := range st.index.snapshot() {
		indexed += entry.BodyLength + entry.MetadataLength
	}
	if usage != indexed {
		t.Fatalf("usage = %d, indexed = %d", usage, indexed)
	}
	restarted := t4eStore(t, layout, newStoreFS(), storeLimits{MaxSize: 2048, MinFreeBytes: 1})
	restartedUsage, _ := restarted.usageState()
	if restartedUsage != usage {
		t.Fatalf("restart usage = %d, want %d", restartedUsage, usage)
	}
}

func TestCC04CloseWhileMetadataRemoveBlockedIsBounded(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	var targetMeta string
	block := false
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	fs.remove = func(path string) error {
		if block && path == targetMeta {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	a := t4cIdentityN(47)
	pub, err := t4eTryCommit(t, st, a, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	targetMeta = pub.MetadataPath

	block = true
	invDone := make(chan error, 1)
	go func() { invDone <- st.invalidate(context.Background(), a) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("invalidate did not reach metadata remove")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = st.shutdown(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("shutdown took %v, want bounded", elapsed)
	}
	if st.ready() {
		t.Fatal("store must not be ready after bounded shutdown")
	}

	close(release)
	select {
	case err := <-invDone:
		if err != nil && !errors.Is(err, errStoreClosed) {
			t.Fatalf("invalidate after close = %v, want nil or errStoreClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("invalidate did not finish after release")
	}
	block = false

	// Recovery after close yields a clean state without a dangling entry.
	restarted := t4eStore(t, layout, newStoreFS(), storeLimits{})
	if got := restarted.objectCount(); got != 0 {
		t.Fatalf("recovered objects = %d, want 0", got)
	}
	if _, err := os.Stat(pub.MetadataPath); !os.IsNotExist(err) {
		t.Fatalf("metadata must stay removed after close: %v", err)
	}
}
