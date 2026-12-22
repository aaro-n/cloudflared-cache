package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// Hooks are replaced in tests to simulate write, link, unlink and directory
// fsync failures without weakening the production no-overwrite contract.
var (
	createTempFunc = func(dir, pattern string) (*os.File, error) { return os.CreateTemp(dir, pattern) }
	writeTempFunc  = func(f *os.File, data []byte) error {
		_, err := f.Write(data)
		return err
	}
	syncTempFunc  = func(f *os.File) error { return f.Sync() }
	closeTempFunc = func(f *os.File) error { return f.Close() }
	chmodFunc     = func(f *os.File, mode os.FileMode) error { return f.Chmod(mode) }
	linkFunc      = func(oldpath, newpath string) error { return os.Link(oldpath, newpath) }
	syncDirFunc   = func(dir string) error { return syncDir(dir) }
	removeFunc    = func(name string) error { return os.Remove(name) }
)

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// writeNewAtomic writes data to a brand-new target path. It fails if target
// already exists (including symlinks or concurrent creation), never overwrites
// an existing target, and follows the Linux-only link + two parent-directory
// fsync publish sequence frozen in the candidate-record design.
func writeNewAtomic(target string, data []byte) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create parent directory: %w", err)
	}
	if _, err := os.Lstat(target); err == nil {
		return fmt.Errorf("target already exists: %s", target)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat target %s: %w", target, err)
	}

	f, err := createTempFunc(dir, ".candidaterecord-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}
	tmp := f.Name()
	cleanup := func() {
		if tmp != "" {
			_ = removeFunc(tmp)
		}
	}

	if err := writeTempFunc(f, data); err != nil {
		_ = closeTempFunc(f)
		cleanup()
		return fmt.Errorf("write temporary file: %w", err)
	}
	if err := chmodFunc(f, 0o644); err != nil {
		_ = closeTempFunc(f)
		cleanup()
		return fmt.Errorf("chmod temporary file: %w", err)
	}
	if err := syncTempFunc(f); err != nil {
		_ = closeTempFunc(f)
		cleanup()
		return fmt.Errorf("sync temporary file: %w", err)
	}
	if err := closeTempFunc(f); err != nil {
		cleanup()
		return fmt.Errorf("close temporary file: %w", err)
	}

	if err := linkFunc(tmp, target); err != nil {
		cleanup()
		return fmt.Errorf("publish target: %w", err)
	}

	// The link is the immutable commit point for the final target. Failures
	// after this point must never delete, modify or overwrite the target.
	if err := syncDirFunc(dir); err != nil {
		return fmt.Errorf("sync parent directory after publish: %w", err)
	}
	if err := removeFunc(tmp); err != nil {
		return fmt.Errorf("remove temporary file after publish: %w", err)
	}
	if err := syncDirFunc(dir); err != nil {
		return fmt.Errorf("sync parent directory after temporary cleanup: %w", err)
	}
	return nil
}

func samePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA == nil && errB == nil && filepath.Clean(absA) == filepath.Clean(absB) {
		return true
	}
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}
