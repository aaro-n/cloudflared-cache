package cache

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func t7RetryItem(t *testing.T, st *store, path string) (bodyDeletion, bool) {
	t.Helper()
	st.mu.RLock()
	defer st.mu.RUnlock()
	item, ok := st.bodyRetry[path]
	return item, ok
}

func TestT7DualReaderRetirementKeepsBodyUntilLastReader(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(40)
	pub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	ctx := context.Background()
	copyReader, _, err := st.openObjectEntry(ctx, id)
	if err != nil {
		t.Fatalf("open copy reader: %v", err)
	}
	responseReader, _, err := st.openObjectEntry(ctx, id)
	if err != nil {
		_ = copyReader.Close()
		t.Fatalf("open response reader: %v", err)
	}

	outcome, err := st.retireObjectIfGeneration(ctx, id, pub.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire outcome=%v err=%v", outcome, err)
	}
	if _, err := os.Stat(pub.BodyPath); err != nil {
		t.Fatalf("body must remain with pinned readers: %v", err)
	}

	copied, err := io.ReadAll(copyReader)
	if err != nil || string(copied) != "hello" {
		t.Fatalf("copy reader read = %q err=%v", copied, err)
	}
	if _, err := os.Stat(pub.BodyPath); err != nil {
		t.Fatalf("body must remain while response reader is pinned: %v", err)
	}
	rec, ok := t7LedgerRecord(t, st, ledgerIDFor(id, pub.Generation))
	if !ok || rec.Phase != ledgerPhaseRetired {
		t.Fatalf("ledger after copy reader EOF = %+v ok=%v", rec, ok)
	}

	served, err := io.ReadAll(responseReader)
	if err != nil || string(served) != "hello" {
		t.Fatalf("response reader after retirement = %q err=%v", served, err)
	}
	if _, err := os.Stat(pub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("last reader release must clean retired body: %v", err)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerIDFor(id, pub.Generation)); ok {
		t.Fatal("ledger must be removed after cleanup")
	}
	if got := t7Usage(t, st); got != 0 {
		t.Fatalf("usage after cleanup = %d, want 0", got)
	}
}

func TestT7RetiredCleanupDoesNotAffectNewGeneration(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(41)
	oldPub, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("old commit: %v", err)
	}
	ctx := context.Background()
	oldReader, _, err := st.openObjectEntry(ctx, id)
	if err != nil {
		t.Fatalf("open old reader: %v", err)
	}
	outcome, err := st.retireObjectIfGeneration(ctx, id, oldPub.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire old outcome=%v err=%v", outcome, err)
	}
	newPub, err := t4eTryCommit(t, st, id, "newer")
	if err != nil {
		t.Fatalf("new commit: %v", err)
	}
	if newPub.Generation <= oldPub.Generation {
		t.Fatalf("new generation = %d, old = %d", newPub.Generation, oldPub.Generation)
	}
	if newPub.BodyPath == oldPub.BodyPath {
		t.Fatal("generation body paths must differ")
	}
	beforeClose, _ := st.usageState()
	newReader, _, err := st.openObjectEntry(ctx, id)
	if err != nil {
		t.Fatalf("open new object while old cleanup pending: %v", err)
	}
	newBody, err := io.ReadAll(newReader)
	if err != nil || string(newBody) != "newer" {
		t.Fatalf("new object body = %q err=%v", newBody, err)
	}

	oldBody, err := io.ReadAll(oldReader)
	if err != nil || string(oldBody) != "old" {
		t.Fatalf("old reader body = %q err=%v", oldBody, err)
	}
	if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("old body must be cleaned: %v", err)
	}
	if _, err := os.Stat(newPub.BodyPath); err != nil {
		t.Fatalf("new body must remain: %v", err)
	}
	afterClose, _ := st.usageState()
	if afterClose != beforeClose-oldPub.BodyLength {
		t.Fatalf("usage after old cleanup = %d, want %d", afterClose, beforeClose-oldPub.BodyLength)
	}
	entry, ok := st.entry(id)
	if !ok || entry.Generation != newPub.Generation {
		t.Fatalf("new index entry = %+v ok=%v", entry, ok)
	}
}

func TestT7RetiredBodyRetryTokenAndStaleItem(t *testing.T) {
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
	id := t4cIdentityN(42)
	oldPub, err := t4eTryCommit(t, st, id, "old")
	if err != nil {
		t.Fatalf("old commit: %v", err)
	}
	oldBodyPath = oldPub.BodyPath
	ctx := context.Background()
	oldReader, _, err := st.openObjectEntry(ctx, id)
	if err != nil {
		t.Fatalf("open old reader: %v", err)
	}
	outcome, err := st.retireObjectIfGeneration(ctx, id, oldPub.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire old outcome=%v err=%v", outcome, err)
	}
	newPub, err := t4eTryCommit(t, st, id, "newer")
	if err != nil {
		t.Fatalf("new commit: %v", err)
	}

	failRemove = true
	if err := oldReader.Close(); err != nil {
		t.Fatalf("close old reader: %v", err)
	}
	ledgerID := ledgerIDFor(id, oldPub.Generation)
	rec, ok := t7LedgerRecord(t, st, ledgerID)
	if !ok || rec.Phase != ledgerPhaseCleanupPending || rec.ClaimKind != claimNone || !rec.CleanupInRetry || rec.ClaimToken == 0 {
		t.Fatalf("ledger after cleanup failure = %+v ok=%v", rec, ok)
	}
	itemA, ok := t7RetryItem(t, st, oldPub.BodyPath)
	if !ok || itemA.retired == nil || itemA.retired.id != ledgerID || itemA.retired.claimKind != claimBodyCleanup {
		t.Fatalf("retry item after failure = %+v ok=%v", itemA, ok)
	}
	if itemA.retired.token != rec.ClaimToken {
		t.Fatalf("retry token = %d, ledger token = %d", itemA.retired.token, rec.ClaimToken)
	}
	staleItem := itemA
	if itemA.retired != nil {
		r := *itemA.retired
		staleItem.retired = &r
	}
	usageBefore := t7Usage(t, st)
	if _, err := os.Stat(oldPub.BodyPath); err != nil {
		t.Fatalf("old body must remain after failed cleanup: %v", err)
	}
	newReader, _, err := st.openObjectEntry(ctx, id)
	if err != nil {
		t.Fatalf("new generation must remain serviceable: %v", err)
	}
	newBody, err := io.ReadAll(newReader)
	if err != nil || string(newBody) != "newer" {
		t.Fatalf("new body = %q err=%v", newBody, err)
	}

	if err := st.maintain(ctx); err != nil {
		t.Fatalf("maintain while still failing: %v", err)
	}
	rec, _ = t7LedgerRecord(t, st, ledgerID)
	if rec.Phase != ledgerPhaseCleanupPending || rec.ClaimKind != claimNone || !rec.CleanupInRetry {
		t.Fatalf("ledger after failed re-claim = %+v", rec)
	}
	if rec.ClaimToken <= itemA.retired.token {
		t.Fatalf("re-claim token = %d, must exceed %d", rec.ClaimToken, itemA.retired.token)
	}
	itemB, ok := t7RetryItem(t, st, oldPub.BodyPath)
	if !ok || itemB.retired == nil || itemB.retired.token != rec.ClaimToken {
		t.Fatalf("retry item after maintain = %+v ok=%v", itemB, ok)
	}
	if got := t7Usage(t, st); got != usageBefore {
		t.Fatalf("usage changed across failed re-claim: %d want %d", got, usageBefore)
	}

	failRemove = false
	st.retryBodyDeletion(staleItem)
	if _, err := os.Stat(oldPub.BodyPath); err != nil {
		t.Fatalf("stale retry item must not delete body: %v", err)
	}
	if got := t7Usage(t, st); got != usageBefore {
		t.Fatalf("stale retry item changed usage: %d want %d", got, usageBefore)
	}
	if _, ok := t7RetryItem(t, st, oldPub.BodyPath); !ok {
		t.Fatal("stale retry item must not remove current retry entry")
	}

	if err := st.maintain(ctx); err != nil {
		t.Fatalf("maintain to success: %v", err)
	}
	if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("old body must be deleted after retry success: %v", err)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerID); ok {
		t.Fatal("old ledger must be removed after retry success")
	}
	if _, ok := t7RetryItem(t, st, oldPub.BodyPath); ok {
		t.Fatal("retry item must be removed after success")
	}
	if after, _ := st.usageState(); after != usageBefore-oldPub.BodyLength {
		t.Fatalf("usage after retry success = %d, want %d", after, usageBefore-oldPub.BodyLength)
	}
	if _, err := os.Stat(newPub.BodyPath); err != nil {
		t.Fatalf("new body must remain after old cleanup success: %v", err)
	}
	if entry, ok := st.entry(id); !ok || entry.Generation != newPub.Generation {
		t.Fatalf("new entry after old cleanup = %+v ok=%v", entry, ok)
	}
	newReader2, _, err := st.openObjectEntry(ctx, id)
	if err != nil {
		t.Fatalf("new object open after old cleanup: %v", err)
	}
	served, err := io.ReadAll(newReader2)
	if err != nil || string(served) != "newer" {
		t.Fatalf("new object read after old cleanup = %q err=%v", served, err)
	}
}

func TestT7RetiredBodyMaintainCleansWhenNoReaders(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(43)
	pub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	outcome, err := st.retireObjectIfGeneration(context.Background(), id, pub.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire outcome=%v err=%v", outcome, err)
	}
	if err := st.maintain(context.Background()); err != nil {
		t.Fatalf("maintain: %v", err)
	}
	if _, err := os.Stat(pub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("maintain must clean retired body with no readers: %v", err)
	}
	if got := t7Usage(t, st); got != 0 {
		t.Fatalf("usage = %d, want 0", got)
	}
	if len(st.retiredLedger) != 0 {
		t.Fatalf("ledger count = %d, want 0", len(st.retiredLedger))
	}
}

func TestT7ShutdownSkipsQueuedRetryAndNewCleanup(t *testing.T) {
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
	id := t4cIdentityN(44)
	pub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	oldBodyPath = pub.BodyPath
	ctx := context.Background()
	reader, _, err := st.openObjectEntry(ctx, id)
	if err != nil {
		t.Fatalf("open reader: %v", err)
	}
	outcome, err := st.retireObjectIfGeneration(ctx, id, pub.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire outcome=%v err=%v", outcome, err)
	}
	failRemove = true
	if err := reader.Close(); err != nil {
		t.Fatalf("close reader: %v", err)
	}
	if _, ok := t7RetryItem(t, st, pub.BodyPath); !ok {
		t.Fatal("expected queued retry item")
	}
	usageBefore := t7Usage(t, st)

	if err := st.shutdown(ctx); err != nil {
		t.Fatalf("shutdown with queued retry: %v", err)
	}
	if _, err := os.Stat(pub.BodyPath); err != nil {
		t.Fatalf("shutdown must not complete queued retry: %v", err)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerIDFor(id, pub.Generation)); !ok {
		t.Fatal("shutdown must keep pending ledger record")
	}
	if _, ok := t7RetryItem(t, st, pub.BodyPath); !ok {
		t.Fatal("shutdown must keep queued retry item")
	}
	if got := t7Usage(t, st); got != usageBefore {
		t.Fatalf("usage after shutdown = %d want %d", got, usageBefore)
	}

	layout2 := newObjectLayout(t.TempDir())
	st2 := t4eStore(t, layout2, newStoreFS(), storeLimits{})
	id2 := t4cIdentityN(45)
	pub2, err := t4eTryCommit(t, st2, id2, "hello")
	if err != nil {
		t.Fatalf("commit2: %v", err)
	}
	reader2, _, err := st2.openObjectEntry(ctx, id2)
	if err != nil {
		t.Fatalf("open reader2: %v", err)
	}
	outcome, err = st2.retireObjectIfGeneration(ctx, id2, pub2.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire2 outcome=%v err=%v", outcome, err)
	}
	if err := st2.shutdown(ctx); err != nil {
		t.Fatalf("shutdown with open reader: %v", err)
	}
	if err := reader2.Close(); err != nil {
		t.Fatalf("close reader after shutdown: %v", err)
	}
	if _, err := os.Stat(pub2.BodyPath); err != nil {
		t.Fatalf("new cleanup after closing must not run: %v", err)
	}
	if _, ok := t7LedgerRecord(t, st2, ledgerIDFor(id2, pub2.Generation)); !ok {
		t.Fatal("closing after shutdown must keep ledger record")
	}
	if got := t7Usage(t, st2); got != pub2.BodyLength {
		t.Fatalf("usage after close post-shutdown = %d, want %d", got, pub2.BodyLength)
	}
	if st2.ready() {
		t.Fatal("store must not be ready after shutdown")
	}
}

func TestT7ShutdownWaitsForActiveCleanup(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	var oldBodyPath string
	block := false
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	fs.remove = func(path string) error {
		if block && path == oldBodyPath {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	id := t4cIdentityN(46)
	pub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	oldBodyPath = pub.BodyPath
	ctx := context.Background()
	reader, _, err := st.openObjectEntry(ctx, id)
	if err != nil {
		t.Fatalf("open reader: %v", err)
	}
	outcome, err := st.retireObjectIfGeneration(ctx, id, pub.Generation)
	if err != nil || outcome != retireOutcomeRetired {
		t.Fatalf("retire outcome=%v err=%v", outcome, err)
	}

	block = true
	readerDone := make(chan error, 1)
	go func() { readerDone <- reader.Close() }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("cleanup did not enter remove")
	}
	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- st.shutdown(ctx) }()
	deadline := time.Now().Add(time.Second)
	for {
		st.mu.RLock()
		closing := st.closing
		active := st.activeRemovals
		st.mu.RUnlock()
		if closing {
			if active == 0 {
				t.Fatal("active cleanup must be registered in activeRemovals")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("shutdown did not start")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-shutdownDone:
		t.Fatalf("shutdown returned while cleanup active: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-shutdownDone:
		if err != nil {
			t.Fatalf("shutdown after release: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown did not finish after cleanup release")
	}
	select {
	case err := <-readerDone:
		if err != nil {
			t.Fatalf("reader close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reader close did not finish")
	}
	if _, err := os.Stat(pub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("active cleanup must complete before shutdown: %v", err)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerIDFor(id, pub.Generation)); ok {
		t.Fatal("ledger must be removed by completed cleanup")
	}
	if got := t7Usage(t, st); got != 0 {
		t.Fatalf("usage after active cleanup = %d, want 0", got)
	}
}

func TestT7RefreshPublishesVerifiedGeneration(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(50)
	oldPub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	oldMeta, err := st.readMetadata(id)
	if err != nil {
		t.Fatalf("read old metadata: %v", err)
	}
	ctx := context.Background()
	sw, copyReader, err := st.beginRefreshStream(ctx, id, oldMeta, oldMeta, 1024, durabilityNone)
	if err != nil {
		t.Fatalf("begin refresh stream: %v", err)
	}
	if _, err := io.Copy(sw, copyReader); err != nil {
		sw.abort()
		t.Fatalf("copy old body: %v", err)
	}
	_ = copyReader.Close()
	if err := sw.finish(ctx, -1, true); err != nil {
		t.Fatalf("finish refresh: %v", err)
	}

	entry, ok := st.entry(id)
	if !ok || entry.Generation != oldMeta.Generation+1 {
		t.Fatalf("entry after refresh = %+v ok=%v, want generation %d", entry, ok, oldMeta.Generation+1)
	}
	newMeta, err := st.readMetadata(id)
	if err != nil {
		t.Fatalf("read new metadata: %v", err)
	}
	if newMeta.Generation != oldMeta.Generation+1 || newMeta.BodyLength != oldMeta.BodyLength || newMeta.BodySHA256 != oldMeta.BodySHA256 {
		t.Fatalf("new metadata = %+v, old = %+v", newMeta, oldMeta)
	}
	if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("old body must be replaced: %v", err)
	}
	newBodyPath, err := layout.bodyPath(id, newMeta.Generation)
	if err != nil {
		t.Fatalf("new body path: %v", err)
	}
	if _, err := os.Stat(newBodyPath); err != nil {
		t.Fatalf("new body must exist: %v", err)
	}
	metaInfo, err := os.Stat(oldPub.MetadataPath)
	if err != nil {
		t.Fatalf("new metadata stat: %v", err)
	}
	if got := t7Usage(t, st); got != oldMeta.BodyLength+metaInfo.Size() {
		t.Fatalf("usage after refresh = %d, want %d", got, oldMeta.BodyLength+metaInfo.Size())
	}
	st.mu.RLock()
	writers := len(st.writers)
	reserved := st.reserved
	st.mu.RUnlock()
	if writers != 0 || reserved != 0 {
		t.Fatalf("after refresh writers=%d reserved=%d", writers, reserved)
	}
}

func TestT7RefreshMismatchAbortsWithoutPublishing(t *testing.T) {
	t.Run("hash mismatch", func(t *testing.T) {
		layout := newObjectLayout(t.TempDir())
		st := t4eStore(t, layout, newStoreFS(), storeLimits{})
		id := t4cIdentityN(51)
		oldPub, err := t4eTryCommit(t, st, id, "hello")
		if err != nil {
			t.Fatalf("commit: %v", err)
		}
		oldMeta, err := st.readMetadata(id)
		if err != nil {
			t.Fatalf("read metadata: %v", err)
		}
		if err := os.WriteFile(oldPub.BodyPath, []byte("HELLO"), 0o600); err != nil {
			t.Fatalf("corrupt body: %v", err)
		}
		beforeUsage := t7Usage(t, st)
		ctx := context.Background()
		sw, copyReader, err := st.beginRefreshStream(ctx, id, oldMeta, oldMeta, 1024, durabilityNone)
		if err != nil {
			t.Fatalf("begin refresh stream: %v", err)
		}
		if _, err := io.Copy(sw, copyReader); err != nil {
			sw.abort()
			t.Fatalf("copy: %v", err)
		}
		_ = copyReader.Close()
		err = sw.finish(ctx, -1, true)
		if !errors.Is(err, errRefreshBodyMismatch) {
			t.Fatalf("finish error = %v, want errRefreshBodyMismatch", err)
		}
		entry, ok := st.entry(id)
		if !ok || entry.Generation != oldMeta.Generation {
			t.Fatalf("entry after mismatch = %+v ok=%v", entry, ok)
		}
		metaAfter, err := st.readMetadata(id)
		if err != nil || metaAfter.Generation != oldMeta.Generation || metaAfter.BodySHA256 != oldMeta.BodySHA256 {
			t.Fatalf("metadata changed after mismatch: %+v err=%v", metaAfter, err)
		}
		if got := t7Usage(t, st); got != beforeUsage {
			t.Fatalf("usage changed after mismatch: %d want %d", got, beforeUsage)
		}
		if _, err := os.Stat(oldPub.BodyPath); err != nil {
			t.Fatalf("old body must remain: %v", err)
		}
		nextBody, _ := layout.bodyPath(id, oldMeta.Generation+1)
		if _, err := os.Stat(nextBody); !os.IsNotExist(err) {
			t.Fatalf("mismatch must not publish new body: %v", err)
		}
		tmpEntries, _ := os.ReadDir(layout.tmpDir())
		if len(tmpEntries) != 0 {
			t.Fatalf("temp files left after mismatch: %d", len(tmpEntries))
		}
		st.mu.RLock()
		writers := len(st.writers)
		reserved := st.reserved
		st.mu.RUnlock()
		if writers != 0 || reserved != 0 {
			t.Fatalf("after mismatch writers=%d reserved=%d", writers, reserved)
		}
	})

	t.Run("length mismatch", func(t *testing.T) {
		layout := newObjectLayout(t.TempDir())
		st := t4eStore(t, layout, newStoreFS(), storeLimits{})
		id := t4cIdentityN(52)
		if _, err := t4eTryCommit(t, st, id, "hello"); err != nil {
			t.Fatalf("commit: %v", err)
		}
		oldMeta, err := st.readMetadata(id)
		if err != nil {
			t.Fatalf("read metadata: %v", err)
		}
		beforeUsage := t7Usage(t, st)
		ctx := context.Background()
		sw, copyReader, err := st.beginRefreshStream(ctx, id, oldMeta, oldMeta, 1024, durabilityNone)
		if err != nil {
			t.Fatalf("begin refresh stream: %v", err)
		}
		if _, err := sw.Write([]byte("hi")); err != nil {
			_ = copyReader.Close()
			sw.abort()
			t.Fatalf("write short body: %v", err)
		}
		if err := sw.finish(ctx, -1, true); !errors.Is(err, errRefreshBodyMismatch) {
			_ = copyReader.Close()
			t.Fatalf("finish error = %v, want errRefreshBodyMismatch", err)
		}
		_ = copyReader.Close()
		if entry, ok := st.entry(id); !ok || entry.Generation != oldMeta.Generation {
			t.Fatalf("entry after length mismatch = %+v ok=%v", entry, ok)
		}
		if got := t7Usage(t, st); got != beforeUsage {
			t.Fatalf("usage changed after length mismatch: %d want %d", got, beforeUsage)
		}
		nextBody, _ := layout.bodyPath(id, oldMeta.Generation+1)
		if _, err := os.Stat(nextBody); !os.IsNotExist(err) {
			t.Fatalf("length mismatch must not publish new body: %v", err)
		}
		tmpEntries, _ := os.ReadDir(layout.tmpDir())
		if len(tmpEntries) != 0 {
			t.Fatalf("temp files left after length mismatch: %d", len(tmpEntries))
		}
		st.mu.RLock()
		writers := len(st.writers)
		reserved := st.reserved
		readRefs := len(st.readRefs)
		st.mu.RUnlock()
		if writers != 0 || reserved != 0 || readRefs != 0 {
			t.Fatalf("after length mismatch writers=%d reserved=%d readRefs=%d", writers, reserved, readRefs)
		}
	})
}

func TestT7RefreshCapacityExcludesCurrentKey(t *testing.T) {
	t.Run("only self remains is rejected without self eviction", func(t *testing.T) {
		layout := newObjectLayout(t.TempDir())
		st := t4eStore(t, layout, newStoreFS(), storeLimits{})
		id := t4cIdentityN(53)
		pub, err := t4eTryCommit(t, st, id, "hello")
		if err != nil {
			t.Fatalf("commit: %v", err)
		}
		oldMeta, err := st.readMetadata(id)
		if err != nil {
			t.Fatalf("read metadata: %v", err)
		}
		usageBefore := t7Usage(t, st)
		st.mu.Lock()
		st.limits.MaxObjectSize = 5
		st.limits.MaxSize = usageBefore
		st.mu.Unlock()

		_, _, err = st.beginRefreshStream(context.Background(), id, oldMeta, oldMeta, 1024, durabilityNone)
		if !errors.Is(err, errCapacityExceeded) {
			t.Fatalf("begin refresh error = %v, want errCapacityExceeded", err)
		}
		if entry, ok := st.entry(id); !ok || entry.Generation != oldMeta.Generation {
			t.Fatalf("self evicted or changed: %+v ok=%v", entry, ok)
		}
		if _, err := os.Stat(pub.BodyPath); err != nil {
			t.Fatalf("self body evicted: %v", err)
		}
		if _, err := os.Stat(pub.MetadataPath); err != nil {
			t.Fatalf("self metadata evicted: %v", err)
		}
		if got := t7Usage(t, st); got != usageBefore {
			t.Fatalf("usage changed: %d want %d", got, usageBefore)
		}
		st.mu.RLock()
		writers := len(st.writers)
		reserved := st.reserved
		readRefs := len(st.readRefs)
		st.mu.RUnlock()
		if writers != 0 || reserved != 0 || readRefs != 0 {
			t.Fatalf("failed refresh leaked writers=%d reserved=%d readRefs=%d", writers, reserved, readRefs)
		}
	})

	t.Run("other candidate is evicted and refresh succeeds", func(t *testing.T) {
		layout := newObjectLayout(t.TempDir())
		st := t4eStore(t, layout, newStoreFS(), storeLimits{})
		id := t4cIdentityN(54)
		oldPub, err := t4eTryCommit(t, st, id, "hello")
		if err != nil {
			t.Fatalf("commit old: %v", err)
		}
		usageOld := t7Usage(t, st)
		otherID := t4cIdentityN(55)
		otherPub, err := t4eTryCommit(t, st, otherID, strings.Repeat("o", 256))
		if err != nil {
			t.Fatalf("commit other: %v", err)
		}
		sizeOther := t7Usage(t, st) - usageOld
		oldMeta, err := st.readMetadata(id)
		if err != nil {
			t.Fatalf("read metadata: %v", err)
		}
		estMeta := oldMeta
		estMeta.Schema = diskSchemaVersion
		estMeta.MetadataFormat = metadataFormatVersion
		estMeta.Identity = id
		estMeta.Generation = oldMeta.Generation + 1
		needed := int64(5) + estimateMetadataLength(estMeta, 5)
		if sizeOther <= needed {
			t.Fatalf("test setup: sizeOther %d must exceed needed %d", sizeOther, needed)
		}
		maxSize := usageOld + sizeOther - 1
		if maxSize < usageOld+needed {
			t.Fatalf("test setup: maxSize %d cannot fit refresh %d", maxSize, usageOld+needed)
		}
		st.mu.Lock()
		st.limits.MaxObjectSize = 5
		st.limits.MaxSize = maxSize
		st.mu.Unlock()

		ctx := context.Background()
		sw, copyReader, err := st.beginRefreshStream(ctx, id, oldMeta, oldMeta, 1024, durabilityNone)
		if err != nil {
			t.Fatalf("begin refresh: %v", err)
		}
		if _, ok := st.entry(otherID); ok {
			t.Fatal("other candidate must be evicted to make room")
		}
		if _, err := os.Stat(otherPub.BodyPath); !os.IsNotExist(err) {
			t.Fatalf("other body must be removed: %v", err)
		}
		if _, err := io.Copy(sw, copyReader); err != nil {
			sw.abort()
			t.Fatalf("copy old body: %v", err)
		}
		_ = copyReader.Close()
		if err := sw.finish(ctx, -1, true); err != nil {
			t.Fatalf("finish refresh: %v", err)
		}
		if entry, ok := st.entry(id); !ok || entry.Generation != oldMeta.Generation+1 {
			t.Fatalf("refreshed entry = %+v ok=%v", entry, ok)
		}
		if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
			t.Fatalf("old body must be replaced: %v", err)
		}
	})
}

func TestT7RefreshGenerationStaleRollsBack(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	st := t4eStore(t, layout, newStoreFS(), storeLimits{})
	id := t4cIdentityN(56)
	oldPub, err := t4eTryCommit(t, st, id, "hello")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	oldMeta, err := st.readMetadata(id)
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	ctx := context.Background()
	sw, copyReader, err := st.beginRefreshStream(ctx, id, oldMeta, oldMeta, 1024, durabilityNone)
	if err != nil {
		t.Fatalf("begin refresh: %v", err)
	}
	if err := st.invalidate(ctx, id); err != nil {
		sw.abort()
		_ = copyReader.Close()
		t.Fatalf("invalidate during refresh: %v", err)
	}
	if _, err := io.Copy(sw, copyReader); err != nil {
		sw.abort()
		t.Fatalf("copy old body: %v", err)
	}
	_ = copyReader.Close()
	if err := sw.finish(ctx, -1, true); !errors.Is(err, errGenerationStale) {
		t.Fatalf("finish error = %v, want errGenerationStale", err)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("index entry must stay absent after stale rollback")
	}
	nextBody, _ := layout.bodyPath(id, oldMeta.Generation+1)
	if _, err := os.Stat(nextBody); !os.IsNotExist(err) {
		t.Fatalf("stale rollback must remove published body: %v", err)
	}
	if _, err := os.Stat(oldPub.MetadataPath); !os.IsNotExist(err) {
		t.Fatalf("metadata must be gone: %v", err)
	}
	if got := t7Usage(t, st); got != 0 {
		t.Fatalf("usage after stale rollback = %d, want 0", got)
	}
	tmpEntries, _ := os.ReadDir(layout.tmpDir())
	if len(tmpEntries) != 0 {
		t.Fatalf("temp files left after stale rollback: %d", len(tmpEntries))
	}
	st.mu.RLock()
	writers := len(st.writers)
	reserved := st.reserved
	st.mu.RUnlock()
	if writers != 0 || reserved != 0 {
		t.Fatalf("after stale rollback writers=%d reserved=%d", writers, reserved)
	}
}

func t7Fix2EngineWithStore(t *testing.T, layout objectLayout, st *store) (*Engine, time.Time) {
	t.Helper()
	cfg := t7EngineConfig()
	cfg.DiskPath = layout.root
	eng := newTestEngine(t, cfg)
	engineNow := t4cNow.Add(time.Hour)
	eng.now = func() time.Time { return engineNow }
	eng.attachStore(st)
	return eng, engineNow
}

func TestT7Fix2VerifiedCommitFailureRetirementRollbackServesOldBody(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origCreateTemp := fs.createTemp
	origRemove := fs.remove
	failMetaTemp := false
	failMetaRemove := false
	var metaPath string
	metaRemoveAttempts := 0
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if failMetaTemp && strings.HasPrefix(pattern, "meta-") {
			return nil, errT4DInjected
		}
		return origCreateTemp(dir, pattern)
	}
	fs.remove = func(path string) error {
		if path == metaPath {
			metaRemoveAttempts++
			if failMetaRemove {
				return errT4DInjected
			}
		}
		return origRemove(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	eng, _ := t7Fix2EngineWithStore(t, layout, st)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	metaPath = oldPub.MetadataPath
	failMetaTemp = true
	failMetaRemove = true
	origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		resp := t7NotModifiedResponse()
		resp.Header = t7NotModifiedHeader("max-age=120")
		return resp, nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); got != "max-age=120" {
		t.Fatalf("merged header = %q, want max-age=120", got)
	}
	if body := t7ReadBody(t, resp); body != "old" {
		t.Fatalf("body = %q, want verified old body", body)
	}
	if origin.calls != 1 {
		t.Fatalf("origin calls = %d, want 1", origin.calls)
	}
	if metaRemoveAttempts == 0 {
		t.Fatal("verified commit failure must attempt retirement")
	}
	entry, ok := st.entry(id)
	if !ok || entry.Generation != oldPub.Generation {
		t.Fatalf("rolled-back retirement must restore old entry: entry=%+v ok=%v", entry, ok)
	}
	if _, err := os.Stat(oldPub.MetadataPath); err != nil {
		t.Fatalf("rolled-back metadata must remain: %v", err)
	}
	if _, err := os.Stat(oldPub.BodyPath); err != nil {
		t.Fatalf("rolled-back body must remain: %v", err)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerIDFor(id, oldPub.Generation)); ok {
		t.Fatal("rolled-back retirement must remove ledger record")
	}
	if !st.ready() {
		t.Fatal("rolled-back retirement must leave store ready")
	}
}

func TestT7Fix2VerifiedCommitFailureRetirementUncertainServesOldBody(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origCreateTemp := fs.createTemp
	origRemove := fs.remove
	origOpen := fs.open
	failMetaTemp := false
	failMetaRemove := false
	failMetaRead := false
	var metaPath string
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if failMetaTemp && strings.HasPrefix(pattern, "meta-") {
			return nil, errT4DInjected
		}
		return origCreateTemp(dir, pattern)
	}
	fs.remove = func(path string) error {
		if failMetaRemove && path == metaPath {
			return errT4DInjected
		}
		return origRemove(path)
	}
	fs.open = func(path string) (storeReadFile, error) {
		if failMetaRead && path == metaPath {
			return nil, errT4DInjected
		}
		return origOpen(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	eng, _ := t7Fix2EngineWithStore(t, layout, st)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	metaPath = oldPub.MetadataPath
	failMetaTemp = true
	origin := &t7Origin{respond: func(int, *http.Request) (*http.Response, error) {
		failMetaRead = true
		failMetaRemove = true
		resp := t7NotModifiedResponse()
		resp.Header = t7NotModifiedHeader("max-age=120")
		return resp, nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); got != "max-age=120" {
		t.Fatalf("merged header = %q, want max-age=120", got)
	}
	if body := t7ReadBody(t, resp); body != "old" {
		t.Fatalf("body = %q, want verified old body", body)
	}
	if origin.calls != 1 {
		t.Fatalf("origin calls = %d, want 1", origin.calls)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("old object must leave index on uncertain retirement")
	}
	rec, ok := t7LedgerRecord(t, st, ledgerIDFor(id, oldPub.Generation))
	if !ok || rec.Phase != ledgerPhaseRetiring || !rec.MetaStateUncertain {
		t.Fatalf("uncertain retirement ledger = %+v ok=%v", rec, ok)
	}
	if _, err := os.Stat(oldPub.MetadataPath); err != nil {
		t.Fatalf("uncertain metadata must remain: %v", err)
	}
	if _, err := os.Stat(oldPub.BodyPath); err != nil {
		t.Fatalf("uncertain retired body must remain: %v", err)
	}
	if st.ready() {
		t.Fatal("uncertain retirement must keep store fail-closed")
	}
}

func TestT7Fix2VerifiedCommitFailureGenerationChangedDoesNotUseOldBody(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origCreateTemp := fs.createTemp
	failMetaTemp := false
	var st *store
	var id objectIdentity
	fs.createTemp = func(dir, pattern string) (storeFile, error) {
		if failMetaTemp && strings.HasPrefix(pattern, "meta-") {
			failMetaTemp = false
			if err := st.invalidate(context.Background(), id); err != nil {
				t.Fatalf("invalidate during failing commit: %v", err)
			}
			return nil, errT4DInjected
		}
		return origCreateTemp(dir, pattern)
	}
	st = t4eStore(t, layout, fs, storeLimits{})
	eng, _ := t7Fix2EngineWithStore(t, layout, st)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id = t7Identity(t, eng, req)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	failMetaTemp = true
	origin := &t7Origin{respond: func(call int, r *http.Request) (*http.Response, error) {
		if call == 1 {
			resp := t7NotModifiedResponse()
			resp.Header = t7NotModifiedHeader("max-age=120")
			return resp, nil
		}
		return t7Response(http.StatusOK, t7CacheableHeader(), "recovery"), nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if body := t7ReadBody(t, resp); body != "recovery" {
		t.Fatalf("body = %q, want unconditional recovery", body)
	}
	if origin.calls != 2 {
		t.Fatalf("origin calls = %d, want 2", origin.calls)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerIDFor(id, oldPub.Generation)); ok {
		t.Fatal("generation change must not retire old generation")
	}
	if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("old body must be cleaned after stale reader close: %v", err)
	}
	entry, ok := st.entry(id)
	if !ok || entry.Generation <= oldPub.Generation {
		t.Fatalf("current entry after recovery = %+v ok=%v", entry, ok)
	}
}

func TestT7Fix3Revalidate304BodyLengthMismatchRetiresAndFallsBack(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	if err := os.WriteFile(oldPub.BodyPath, []byte("OLDD"), 0o600); err != nil {
		t.Fatalf("corrupt old body: %v", err)
	}
	origin := &t7Origin{respond: func(call int, r *http.Request) (*http.Response, error) {
		if call == 1 {
			return t7NotModifiedResponse(), nil
		}
		return t7Response(http.StatusOK, t7CacheableHeader(), "fresh"), nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if body := t7ReadBody(t, resp); body != "fresh" {
		t.Fatalf("body = %q, want fresh fallback", body)
	}
	if origin.calls != 2 {
		t.Fatalf("origin calls = %d, want 2", origin.calls)
	}
	if rec, ok := t7LedgerRecord(t, st, ledgerIDFor(id, oldPub.Generation)); ok {
		t.Fatalf("length mismatch retirement must be cleaned synchronously: rec=%+v", rec)
	}
	if _, err := os.Stat(oldPub.BodyPath); !os.IsNotExist(err) {
		t.Fatalf("old corrupt body must be removed: %v", err)
	}
	entry, ok := st.entry(id)
	if !ok || entry.Generation <= oldPub.Generation {
		t.Fatalf("fallback entry = %+v ok=%v, old=%d", entry, ok, oldPub.Generation)
	}
}

func TestT7Fix3Revalidate304OpenGenerationChangedDoesNotRetireNewObject(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	var newer publishedObject
	origin := &t7Origin{respond: func(call int, r *http.Request) (*http.Response, error) {
		newer = t7CommitOldObject(t, st, id, "newer", http.StatusOK, func(meta *storedMetadata) {
			meta.Freshness.FreshUntil = engineNow.Add(time.Minute)
			meta.Freshness.Revalidate = false
		})
		return t7NotModifiedResponse(), nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if body := t7ReadBody(t, resp); body != "newer" {
		t.Fatalf("body = %q, want newer current object", body)
	}
	if origin.calls != 1 {
		t.Fatalf("origin calls = %d, want 1", origin.calls)
	}
	entry, ok := st.entry(id)
	if !ok || entry.Generation != newer.Generation {
		t.Fatalf("newer entry changed: entry=%+v ok=%v newer=%d", entry, ok, newer.Generation)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerIDFor(id, oldPub.Generation)); ok {
		t.Fatal("replaced old generation must not be retired as corrupt")
	}
	if _, ok := t7LedgerRecord(t, st, ledgerIDFor(id, newer.Generation)); ok {
		t.Fatal("newer generation must not be retired")
	}
}

func TestT7Fix3Revalidate304ObjectGoneIsNotTreatedAsCorrupt(t *testing.T) {
	engineNow := t4cNow.Add(time.Hour)
	eng, st, _ := t7EngineStore(t, engineNow)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	origin := &t7Origin{respond: func(call int, r *http.Request) (*http.Response, error) {
		if call == 1 {
			if err := st.invalidate(context.Background(), id); err != nil {
				t.Fatalf("invalidate old: %v", err)
			}
			return t7NotModifiedResponse(), nil
		}
		return t7Response(http.StatusOK, t7CacheableHeader(), "fresh"), nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if body := t7ReadBody(t, resp); body != "fresh" {
		t.Fatalf("body = %q, want fresh fallback", body)
	}
	if origin.calls != 2 {
		t.Fatalf("origin calls = %d, want 2", origin.calls)
	}
	if _, ok := t7LedgerRecord(t, st, ledgerIDFor(id, oldPub.Generation)); ok {
		t.Fatal("object-not-found must not be retired as corrupt")
	}
	entry, ok := st.entry(id)
	if !ok || entry.Generation <= oldPub.Generation {
		t.Fatalf("fallback entry = %+v ok=%v, old=%d", entry, ok, oldPub.Generation)
	}
}

func TestT7Fix3CorruptRetirementMetadataFailureFailsClosed(t *testing.T) {
	layout := newObjectLayout(t.TempDir())
	fs := newStoreFS()
	origRemove := fs.remove
	origOpen := fs.open
	failMetaRemove := false
	failMetaRead := false
	var metaPath string
	fs.remove = func(path string) error {
		if failMetaRemove && path == metaPath {
			return errT4DInjected
		}
		return origRemove(path)
	}
	fs.open = func(path string) (storeReadFile, error) {
		if failMetaRead && path == metaPath {
			return nil, errT4DInjected
		}
		return origOpen(path)
	}
	st := t4eStore(t, layout, fs, storeLimits{})
	eng, _ := t7Fix2EngineWithStore(t, layout, st)
	req := t7Request(t, http.MethodGet, "/assets/a.css")
	id := t7Identity(t, eng, req)
	oldPub := t7CommitOldObject(t, st, id, "old", http.StatusOK, nil)
	metaPath = oldPub.MetadataPath
	if err := os.WriteFile(oldPub.BodyPath, []byte("OLDD"), 0o600); err != nil {
		t.Fatalf("corrupt old body: %v", err)
	}
	origin := &t7Origin{respond: func(call int, r *http.Request) (*http.Response, error) {
		if call == 1 {
			failMetaRead = true
			failMetaRemove = true
			return t7NotModifiedResponse(), nil
		}
		return t7Response(http.StatusOK, t7CacheableHeader(), "fresh"), nil
	}}
	resp, err := eng.RoundTrip(req, origin)
	if err != nil {
		t.Fatalf("roundtrip: %v", err)
	}
	if body := t7ReadBody(t, resp); body != "fresh" {
		t.Fatalf("body = %q, want fresh fallback", body)
	}
	if origin.calls != 2 {
		t.Fatalf("origin calls = %d, want 2", origin.calls)
	}
	if _, ok := st.entry(id); ok {
		t.Fatal("corrupt object must leave index on uncertain retirement")
	}
	rec, ok := t7LedgerRecord(t, st, ledgerIDFor(id, oldPub.Generation))
	if !ok || rec.Phase != ledgerPhaseRetiring || !rec.MetaStateUncertain {
		t.Fatalf("uncertain corrupt retirement ledger = %+v ok=%v", rec, ok)
	}
	if _, err := os.Stat(oldPub.MetadataPath); err != nil {
		t.Fatalf("uncertain metadata must remain: %v", err)
	}
	if st.ready() {
		t.Fatal("uncertain corrupt retirement must fail closed")
	}
}

var _ = errors.Is
