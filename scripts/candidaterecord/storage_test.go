package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func preserveStorageHooks(t *testing.T) {
	t.Helper()
	oldCreate, oldWrite, oldSyncTemp, oldClose, oldChmod := createTempFunc, writeTempFunc, syncTempFunc, closeTempFunc, chmodFunc
	oldLink, oldSync, oldRemove := linkFunc, syncDirFunc, removeFunc
	t.Cleanup(func() {
		createTempFunc, writeTempFunc, syncTempFunc, closeTempFunc, chmodFunc = oldCreate, oldWrite, oldSyncTemp, oldClose, oldChmod
		linkFunc, syncDirFunc, removeFunc = oldLink, oldSync, oldRemove
	})
}

func TestWriteNewAtomicSuccessNoOverwrite(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "record.json")
	if err := writeNewAtomic(target, []byte("data\n")); err != nil {
		t.Fatalf("writeNewAtomic: %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "data\n" {
		t.Fatalf("target content=%q err=%v", data, err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat target: %v", err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("target mode=%v want 0644", info.Mode().Perm())
	}
	if names := listDir(t, dir); len(names) != 1 || names[0] != "record.json" {
		t.Fatalf("unexpected directory entries after success: %v", names)
	}
	if err := writeNewAtomic(target, []byte("other\n")); err == nil {
		t.Fatalf("writeNewAtomic overwrote existing target")
	}
	data, err = os.ReadFile(target)
	if err != nil || string(data) != "data\n" {
		t.Fatalf("existing target changed after failed overwrite: %q %v", data, err)
	}

	symlinkTarget := filepath.Join(dir, "link.json")
	if err := os.Symlink(filepath.Join(dir, "missing.json"), symlinkTarget); err != nil {
		t.Fatal(err)
	}
	if err := writeNewAtomic(symlinkTarget, []byte("data\n")); err == nil {
		t.Fatalf("writeNewAtomic replaced existing symlink")
	}
	if info, err := os.Lstat(symlinkTarget); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink target changed: %v %v", info, err)
	}
}

func TestWriteNewAtomicConcurrentCreate(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "record.json")
	const n = 8
	errs := make([]error, n)
	contents := make([]string, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		contents[i] = "writer-" + string(rune('a'+i)) + "\n"
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = writeNewAtomic(target, []byte(contents[i]))
		}(i)
	}
	wg.Wait()
	winner := -1
	for i, err := range errs {
		if err == nil {
			if winner != -1 {
				t.Fatalf("more than one concurrent writer succeeded")
			}
			winner = i
		}
	}
	if winner == -1 {
		t.Fatalf("no concurrent writer succeeded")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != contents[winner] {
		t.Fatalf("target content=%q err=%v want winner %d", data, err, winner)
	}
	if names := listDir(t, dir); len(names) != 1 || names[0] != "record.json" {
		t.Fatalf("temporary files left after concurrent create: %v", names)
	}
}

func TestWriteNewAtomicFailureInjection(t *testing.T) {
	t.Run("write-failure-cleans-temp", func(t *testing.T) {
		preserveStorageHooks(t)
		writeTempFunc = func(f *os.File, data []byte) error { return errors.New("injected write failure") }
		dir := t.TempDir()
		target := filepath.Join(dir, "record.json")
		if err := writeNewAtomic(target, []byte("data\n")); err == nil {
			t.Fatalf("write failure was not reported")
		}
		if fileExists(target) {
			t.Fatalf("target created after write failure")
		}
		if names := listDir(t, dir); len(names) != 0 {
			t.Fatalf("temporary file left after write failure: %v", names)
		}
	})

	t.Run("chmod-failure-cleans-temp", func(t *testing.T) {
		preserveStorageHooks(t)
		syncCalled := false
		chmodFunc = func(f *os.File, mode os.FileMode) error { return errors.New("injected chmod failure") }
		syncTempFunc = func(f *os.File) error {
			syncCalled = true
			return f.Sync()
		}
		dir := t.TempDir()
		target := filepath.Join(dir, "record.json")
		if err := writeNewAtomic(target, []byte("data\n")); err == nil {
			t.Fatalf("chmod failure was not reported")
		}
		if syncCalled {
			t.Fatalf("file sync ran after chmod failure")
		}
		if fileExists(target) {
			t.Fatalf("target created after chmod failure")
		}
		if names := listDir(t, dir); len(names) != 0 {
			t.Fatalf("temporary file left after chmod failure: %v", names)
		}
	})

	t.Run("chmod-before-file-sync", func(t *testing.T) {
		preserveStorageHooks(t)
		var events []string
		chmodFunc = func(f *os.File, mode os.FileMode) error {
			events = append(events, "chmod")
			return f.Chmod(mode)
		}
		syncTempFunc = func(f *os.File) error {
			events = append(events, "sync")
			return f.Sync()
		}
		dir := t.TempDir()
		target := filepath.Join(dir, "record.json")
		if err := writeNewAtomic(target, []byte("data\n")); err != nil {
			t.Fatalf("writeNewAtomic: %v", err)
		}
		if !reflect.DeepEqual(events, []string{"chmod", "sync"}) {
			t.Fatalf("hook order=%v want [chmod sync]", events)
		}
		if info, err := os.Stat(target); err != nil {
			t.Fatalf("stat target: %v", err)
		} else if info.Mode().Perm() != 0o644 {
			t.Fatalf("target mode=%v want 0644", info.Mode().Perm())
		}
	})

	t.Run("sync-failure-cleans-temp", func(t *testing.T) {
		preserveStorageHooks(t)
		syncTempFunc = func(f *os.File) error { return errors.New("injected file sync failure") }
		dir := t.TempDir()
		target := filepath.Join(dir, "record.json")
		if err := writeNewAtomic(target, []byte("data\n")); err == nil {
			t.Fatalf("file sync failure was not reported")
		}
		if fileExists(target) {
			t.Fatalf("target created after file sync failure")
		}
		if names := listDir(t, dir); len(names) != 0 {
			t.Fatalf("temporary file left after file sync failure: %v", names)
		}
	})

	t.Run("link-failure-cleans-temp", func(t *testing.T) {
		preserveStorageHooks(t)
		linkFunc = func(oldpath, newpath string) error { return errors.New("injected link failure") }
		dir := t.TempDir()
		target := filepath.Join(dir, "record.json")
		if err := writeNewAtomic(target, []byte("data\n")); err == nil {
			t.Fatalf("link failure was not reported")
		}
		if fileExists(target) {
			t.Fatalf("target created after link failure")
		}
		if names := listDir(t, dir); len(names) != 0 {
			t.Fatalf("temporary file left after link failure: %v", names)
		}
	})

	t.Run("first-dir-sync-failure-keeps-final", func(t *testing.T) {
		preserveStorageHooks(t)
		calls := 0
		syncDirFunc = func(dir string) error {
			calls++
			return errors.New("injected first directory sync failure")
		}
		dir := t.TempDir()
		target := filepath.Join(dir, "record.json")
		if err := writeNewAtomic(target, []byte("data\n")); err == nil {
			t.Fatalf("first directory sync failure was not reported")
		}
		if calls != 1 {
			t.Fatalf("directory sync calls=%d want 1", calls)
		}
		data, err := os.ReadFile(target)
		if err != nil || string(data) != "data\n" {
			t.Fatalf("final target missing or modified after first sync failure: %q %v", data, err)
		}
		names := listDir(t, dir)
		if len(names) < 1 || names[0] != "record.json" && !strings.HasPrefix(names[0], ".candidaterecord-") {
			t.Fatalf("unexpected directory entries after first sync failure: %v", names)
		}
		for _, name := range names {
			if name != "record.json" && !(strings.HasPrefix(name, ".candidaterecord-") && strings.HasSuffix(name, ".tmp")) {
				t.Fatalf("unexpected leftover file %q after first sync failure", name)
			}
		}
	})

	t.Run("second-dir-sync-failure-keeps-final", func(t *testing.T) {
		preserveStorageHooks(t)
		calls := 0
		syncDirFunc = func(dir string) error {
			calls++
			if calls == 2 {
				return errors.New("injected second directory sync failure")
			}
			return syncDir(dir)
		}
		dir := t.TempDir()
		target := filepath.Join(dir, "record.json")
		if err := writeNewAtomic(target, []byte("data\n")); err == nil {
			t.Fatalf("second directory sync failure was not reported")
		}
		if calls != 2 {
			t.Fatalf("directory sync calls=%d want 2", calls)
		}
		data, err := os.ReadFile(target)
		if err != nil || string(data) != "data\n" {
			t.Fatalf("final target missing or modified after second sync failure: %q %v", data, err)
		}
		if names := listDir(t, dir); len(names) != 1 || names[0] != "record.json" {
			t.Fatalf("temporary file left after second sync failure: %v", names)
		}
	})

	t.Run("temp-remove-failure-keeps-final", func(t *testing.T) {
		preserveStorageHooks(t)
		calls := 0
		syncDirFunc = func(dir string) error {
			calls++
			return syncDir(dir)
		}
		removeFunc = func(name string) error {
			if strings.HasPrefix(filepath.Base(name), ".candidaterecord-") {
				return errors.New("injected temp remove failure")
			}
			return os.Remove(name)
		}
		dir := t.TempDir()
		target := filepath.Join(dir, "record.json")
		if err := writeNewAtomic(target, []byte("data\n")); err == nil {
			t.Fatalf("temporary remove failure was not reported")
		}
		if calls != 1 {
			t.Fatalf("directory sync calls=%d want 1", calls)
		}
		data, err := os.ReadFile(target)
		if err != nil || string(data) != "data\n" {
			t.Fatalf("final target missing or modified after remove failure: %q %v", data, err)
		}
	})
}

func TestWriteNewAtomicLeftoverTempDoesNotAffectRecord(t *testing.T) {
	preserveStorageHooks(t)
	f := newFixture(t)
	source := filepath.Join(f.dir, "source.json")
	f.createRecord(t, source)
	recordBytes, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}

	syncDirFunc = func(dir string) error { return errors.New("injected first sync failure") }
	outDir := t.TempDir()
	target := filepath.Join(outDir, "record.json")
	if err := writeNewAtomic(target, recordBytes); err == nil {
		t.Fatalf("first sync failure was not reported")
	}
	names := listDir(t, outDir)
	hasTemp := false
	for _, name := range names {
		if strings.HasPrefix(name, ".candidaterecord-") && strings.HasSuffix(name, ".tmp") {
			hasTemp = true
		}
		if name != "record.json" && !(strings.HasPrefix(name, ".candidaterecord-") && strings.HasSuffix(name, ".tmp")) {
			t.Fatalf("unexpected file %q after first sync failure", name)
		}
	}
	if !hasTemp {
		t.Fatalf("expected leftover temporary file after first sync failure, entries=%v", names)
	}
	rec, _, err := readCandidateRecordV2(target)
	if err != nil {
		t.Fatalf("final record unreadable after first sync failure: %v", err)
	}
	if rec.RecordVersion != candidateRecordVersionV2 || rec.Verification.Result != "passed" {
		t.Fatalf("final record version=%q verification=%+v", rec.RecordVersion, rec.Verification)
	}
	mustOK(t, "verify", "-record", target)
}
