package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// storeFile is the minimal file surface used by the atomic publisher. It is an
// interface so tests can inject write/sync failures without a real disk fault.
type storeFile interface {
	io.Writer
	io.Closer
	Name() string
	Sync() error
}

// storeReadFile is the read-side file surface. Stat is taken from the opened
// handle (fstat) so the length check describes the same inode the reader uses.
type storeReadFile interface {
	io.ReadCloser
	Stat() (os.FileInfo, error)
}

// storeFS is the filesystem seam for T4b. All paths must be on the same
// filesystem; the layout guarantees temp and final paths share one root.
type storeFS struct {
	mkdirAll   func(string, os.FileMode) error
	createTemp func(string, string) (storeFile, error)
	rename     func(string, string) error
	remove     func(string) error
	removeAll  func(string) error
	syncDir    func(string) error
	readDir    func(string) ([]os.DirEntry, error)
	stat       func(string) (os.FileInfo, error)
	lstat      func(string) (os.FileInfo, error)
	open       func(string) (storeReadFile, error)
	freeBytes  func(string) (uint64, error)
}

func newStoreFS() storeFS {
	return storeFS{
		mkdirAll: os.MkdirAll,
		createTemp: func(dir, pattern string) (storeFile, error) {
			return os.CreateTemp(dir, pattern)
		},
		rename:    os.Rename,
		remove:    os.Remove,
		removeAll: os.RemoveAll,
		syncDir:   syncDirectory,
		readDir:   os.ReadDir,
		stat:      os.Stat,
		lstat:     os.Lstat,
		freeBytes: statfsFreeBytes,
		open:      openStoreReadFile,
	}
}

func (fs storeFS) valid() bool {
	return fs.mkdirAll != nil && fs.createTemp != nil && fs.rename != nil &&
		fs.remove != nil && fs.removeAll != nil && fs.syncDir != nil &&
		fs.readDir != nil && fs.stat != nil && fs.lstat != nil && fs.open != nil &&
		fs.freeBytes != nil
}

// ensurePlainDirectory creates dir and requires the resulting path to be a
// plain directory (lstat, so a symlink is rejected). It is used for tmp/trash
// and object directories before creating or renaming files inside them.
func ensurePlainDirectory(fs storeFS, dir string) error {
	if err := fs.mkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := fs.lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: target is not a plain directory", errStoreFSInvalid)
	}
	return nil
}

func syncDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// durabilityMode controls the minimum crash guarantee. none only promises
// rename visibility; sync additionally fsyncs files and their parent dirs.
type durabilityMode string

const (
	durabilityNone durabilityMode = "none"
	durabilitySync durabilityMode = "sync"
)

func (d durabilityMode) valid() bool {
	return d == durabilityNone || d == durabilitySync
}

var (
	errStoreFSInvalid        = errors.New("cache store filesystem invalid")
	errPublishInvalid        = errors.New("cache publish invalid")
	errPublishObjectTooLarge = errors.New("cache object too large")
)

type publishedObject struct {
	Identity       objectIdentity
	Generation     uint64
	MetadataPath   string
	BodyPath       string
	BodyLength     int64
	BodySHA256     string
	MetadataLength int64

	// MetadataBackupPath holds a temporary snapshot of the previously published
	// metadata until the caller commits the index entry. Rollback restores it;
	// successful commit drops it.
	MetadataBackupPath string
}

// publishObject writes one complete object using the D52 order: body temp,
// optional body fsync, body rename, metadata temp, optional metadata fsync,
// metadata rename. It never registers an index entry and never serves a HIT.
//
// When an existing metadata file is replaced, a bounded snapshot is kept until
// the caller commits the index entry. Failures after the metadata rename
// restore that snapshot through onFailure when provided (store callers use it
// to check the generation fence) or directly for standalone callers.
//
// On a runtime error it rolls back the files it created. A process crash between
// body rename and metadata rename leaves an orphan body; T4c recovery owns that
// cleanup.
func publishObject(
	ctx context.Context,
	fs storeFS,
	layout objectLayout,
	meta storedMetadata,
	body io.Reader,
	maxObjectSize int64,
	durability durabilityMode,
) (publishedObject, error) {
	return publishObjectGuarded(ctx, fs, layout, meta, body, maxObjectSize, durability, nil)
}

func publishObjectGuarded(
	ctx context.Context,
	fs storeFS,
	layout objectLayout,
	meta storedMetadata,
	body io.Reader,
	maxObjectSize int64,
	durability durabilityMode,
	onFailure func(publishedObject) error,
) (publishedObject, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !fs.valid() {
		return publishedObject{}, errStoreFSInvalid
	}
	if !durability.valid() {
		return publishedObject{}, fmt.Errorf("%w: durability %q", errPublishInvalid, durability)
	}
	if body == nil {
		return publishedObject{}, fmt.Errorf("%w: nil body", errPublishInvalid)
	}
	if err := ctx.Err(); err != nil {
		return publishedObject{}, err
	}

	paths, err := layout.paths(meta.Identity, meta.Generation)
	if err != nil {
		return publishedObject{}, err
	}
	metaDir, err := layout.metadataDir(meta.Identity)
	if err != nil {
		return publishedObject{}, err
	}
	bodyDir, err := layout.bodyDir(meta.Identity)
	if err != nil {
		return publishedObject{}, err
	}
	for _, dir := range []string{layout.tmpDir(), metaDir, bodyDir} {
		if err := fs.mkdirAll(dir, 0o700); err != nil {
			return publishedObject{}, err
		}
		info, err := fs.lstat(dir)
		if err != nil {
			return publishedObject{}, err
		}
		if !info.IsDir() {
			return publishedObject{}, fmt.Errorf("%w: target is not a plain directory", errStoreFSInvalid)
		}
	}

	bodyFile, err := fs.createTemp(layout.tmpDir(), "body-*.body")
	if err != nil {
		return publishedObject{}, err
	}
	bodyTemp := bodyFile.Name()
	bodyPublished := false
	defer func() {
		_ = bodyFile.Close()
		if !bodyPublished {
			_ = fs.remove(bodyTemp)
		}
	}()

	sum, size, err := copyBody(ctx, bodyFile, body, maxObjectSize)
	if err != nil {
		return publishedObject{}, err
	}
	meta.BodyLength = size
	meta.BodySHA256 = hex.EncodeToString(sum[:])
	if err := meta.validate(maxObjectSize); err != nil {
		return publishedObject{}, err
	}

	if durability == durabilitySync {
		if err := bodyFile.Sync(); err != nil {
			return publishedObject{}, err
		}
	}
	if err := bodyFile.Close(); err != nil {
		return publishedObject{}, err
	}
	if err := ctx.Err(); err != nil {
		return publishedObject{}, err
	}
	if err := fs.rename(bodyTemp, paths.Body); err != nil {
		return publishedObject{}, err
	}
	bodyPublished = true
	if durability == durabilitySync {
		if err := fs.syncDir(filepath.Dir(paths.Body)); err != nil {
			_ = fs.remove(paths.Body)
			bodyPublished = false
			return publishedObject{}, err
		}
	}

	metaBytes, err := json.Marshal(meta)
	if err != nil {
		_ = fs.remove(paths.Body)
		bodyPublished = false
		return publishedObject{}, err
	}
	metaFile, err := fs.createTemp(layout.tmpDir(), "meta-*.meta")
	if err != nil {
		_ = fs.remove(paths.Body)
		bodyPublished = false
		return publishedObject{}, err
	}
	metaTemp := metaFile.Name()
	metaPublished := false
	defer func() {
		_ = metaFile.Close()
		if !metaPublished {
			_ = fs.remove(metaTemp)
		}
	}()

	if _, err := metaFile.Write(metaBytes); err != nil {
		_ = fs.remove(paths.Body)
		bodyPublished = false
		return publishedObject{}, err
	}
	if durability == durabilitySync {
		if err := metaFile.Sync(); err != nil {
			_ = fs.remove(paths.Body)
			bodyPublished = false
			return publishedObject{}, err
		}
	}
	if err := metaFile.Close(); err != nil {
		_ = fs.remove(paths.Body)
		bodyPublished = false
		return publishedObject{}, err
	}
	if err := ctx.Err(); err != nil {
		_ = fs.remove(paths.Body)
		bodyPublished = false
		return publishedObject{}, err
	}
	backupPath, err := metadataBackupPath(fs, layout, paths.Metadata)
	if err != nil {
		_ = fs.remove(paths.Body)
		bodyPublished = false
		return publishedObject{}, err
	}
	published := publishedObject{
		Identity:           meta.Identity,
		Generation:         meta.Generation,
		MetadataPath:       paths.Metadata,
		BodyPath:           paths.Body,
		BodyLength:         meta.BodyLength,
		BodySHA256:         meta.BodySHA256,
		MetadataLength:     int64(len(metaBytes)),
		MetadataBackupPath: backupPath,
	}
	if err := fs.rename(metaTemp, paths.Metadata); err != nil {
		if backupPath != "" {
			_ = fs.remove(backupPath)
		}
		_ = fs.remove(paths.Body)
		bodyPublished = false
		return publishedObject{}, err
	}
	metaPublished = true
	if durability == durabilitySync {
		if err := fs.syncDir(filepath.Dir(paths.Metadata)); err != nil {
			if onFailure != nil {
				_ = onFailure(published)
			} else {
				_ = rollbackPublishedFiles(fs, published, true)
			}
			metaPublished = false
			bodyPublished = false
			return publishedObject{}, err
		}
	}

	return published, nil
}

func copyBody(ctx context.Context, w io.Writer, r io.Reader, maxObjectSize int64) ([32]byte, int64, error) {
	h := sha256.New()
	buf := make([]byte, 32*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return [32]byte{}, 0, err
		}
		n, readErr := r.Read(buf)
		if n > 0 {
			if maxObjectSize > 0 && int64(n) > maxObjectSize-total {
				return [32]byte{}, 0, errPublishObjectTooLarge
			}
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return [32]byte{}, 0, writeErr
			}
			_, _ = h.Write(buf[:n])
			total += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return [32]byte{}, 0, readErr
		}
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum, total, nil
}
