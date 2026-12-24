package cache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// maxRecoveryMetadataBytes bounds how much of a metadata file the scan reads.
// Metadata is a small JSON envelope; anything larger is treated as corrupt.
const maxRecoveryMetadataBytes = 1 << 20

// maxRecoveryDepth bounds directory recursion. The frozen layout is shallower;
// a deeper tree is not a valid object layout and disables the cache.
const maxRecoveryDepth = 16

var (
	errRecoveryMetadataTooLarge = errors.New("cache metadata too large")
	errRecoveryDepthExceeded    = errors.New("cache scan depth exceeded")
)

// recoverStore performs the D52 startup scan: validate metadata, pair it with
// its body, verify length and SHA-256, remove unusable files, and return a
// freshly built index. It never registers a partial index: any scan error
// aborts and the caller keeps the store not ready.
func recoverStore(ctx context.Context, fs storeFS, layout objectLayout) (*storeIndex, recoveryReport, error) {
	index := newStoreIndex()
	var report recoveryReport
	if ctx == nil {
		ctx = context.Background()
	}
	if !fs.valid() {
		return index, report, errStoreFSInvalid
	}
	if err := layout.validate(); err != nil {
		return index, report, err
	}
	if err := ctx.Err(); err != nil {
		return index, report, err
	}
	if err := prepareRecoveryDirs(fs, layout); err != nil {
		return index, report, fmt.Errorf("prepare cache dirs: %w", err)
	}
	if err := probeWritable(fs, layout); err != nil {
		return index, report, fmt.Errorf("cache root not writable: %w", err)
	}

	if err := walkStore(fs, layout.metadataRoot(), func(path string, entry os.DirEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return recoverMetadataFile(ctx, fs, layout, index, &report, path, entry)
	}); err != nil {
		return newStoreIndex(), recoveryReport{}, err
	}

	if err := walkStore(fs, layout.bodyRoot(), func(path string, entry os.DirEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return cleanupBodyFile(fs, layout, index, &report, path, entry)
	}); err != nil {
		return newStoreIndex(), recoveryReport{}, err
	}

	if err := clearStoreDir(ctx, fs, layout.tmpDir(), &report, &report.RemovedTemp, false); err != nil {
		return newStoreIndex(), recoveryReport{}, err
	}
	if err := clearStoreDir(ctx, fs, layout.trashDir(), &report, &report.RemovedTrash, true); err != nil {
		return newStoreIndex(), recoveryReport{}, err
	}

	return index, report, nil
}

func prepareRecoveryDirs(fs storeFS, layout objectLayout) error {
	for _, dir := range []string{
		layout.baseDir(),
		layout.metadataRoot(),
		layout.bodyRoot(),
		layout.tmpDir(),
		layout.trashDir(),
	} {
		if err := fs.mkdirAll(dir, 0o700); err != nil {
			return err
		}
		info, err := fs.lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: scan root is not a plain directory", errStoreFSInvalid)
		}
	}
	return nil
}

// probeWritable proves the cache root can create and remove files before the
// store is marked ready. A read-only or unavailable root therefore disables the
// cache instead of failing later on a request path.
func probeWritable(fs storeFS, layout objectLayout) error {
	file, err := fs.createTemp(layout.tmpDir(), "recover-*.probe")
	if err != nil {
		return err
	}
	name := file.Name()
	closeErr := file.Close()
	removeErr := fs.remove(name)
	if closeErr != nil {
		return closeErr
	}
	return removeErr
}

func walkStore(fs storeFS, root string, fn func(string, os.DirEntry) error) error {
	return walkStoreDepth(fs, root, 0, fn)
}

func walkStoreDepth(fs storeFS, root string, depth int, fn func(string, os.DirEntry) error) error {
	if depth > maxRecoveryDepth {
		return errRecoveryDepthExceeded
	}
	entries, err := fs.readDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		isDir, err := storeEntryIsDir(fs, path, entry)
		if err != nil {
			return err
		}
		if isDir {
			if err := walkStoreDepth(fs, path, depth+1, fn); err != nil {
				return err
			}
			continue
		}
		if err := fn(path, entry); err != nil {
			return err
		}
	}
	return nil
}

// storeEntryIsDir resolves DT_UNKNOWN directory entries with lstat (Envoy
// directory iterator pattern) so an unknown type is never treated as a plain
// file. A symlink to a directory is not followed.
func storeEntryIsDir(fs storeFS, path string, entry os.DirEntry) (bool, error) {
	if t := entry.Type(); t != 0 {
		return t.IsDir(), nil
	}
	info, err := fs.lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return info.IsDir(), nil
}

// storeEntryIsRegular resolves DT_UNKNOWN entries with lstat before the caller
// decides to read or remove them.
func storeEntryIsRegular(fs storeFS, path string, entry os.DirEntry) (bool, error) {
	if t := entry.Type(); t != 0 {
		return t.IsRegular(), nil
	}
	info, err := fs.lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

func recoverMetadataFile(
	ctx context.Context,
	fs storeFS,
	layout objectLayout,
	index *storeIndex,
	report *recoveryReport,
	path string,
	entry os.DirEntry,
) error {
	regular, err := storeEntryIsRegular(fs, path, entry)
	if err != nil {
		return err
	}
	if !regular || !strings.HasSuffix(entry.Name(), ".json") {
		return removeStorePath(fs, path, report, &report.RemovedMetadata)
	}

	meta, err := readStoredMetadata(fs, path)
	if err != nil {
		if isInvalidStoredMetadata(err) {
			return removeStorePath(fs, path, report, &report.RemovedMetadata)
		}
		return fmt.Errorf("read metadata: %w", err)
	}

	expected, err := layout.metadataPath(meta.Identity)
	if err != nil || filepath.Clean(expected) != filepath.Clean(path) {
		return removeStorePath(fs, path, report, &report.RemovedMetadata)
	}
	paths, err := layout.paths(meta.Identity, meta.Generation)
	if err != nil {
		return removeStorePath(fs, path, report, &report.RemovedMetadata)
	}

	info, err := fs.lstat(paths.Body)
	if err != nil {
		if os.IsNotExist(err) {
			return removeStorePath(fs, path, report, &report.RemovedMetadata)
		}
		return fmt.Errorf("stat body: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() != meta.BodyLength {
		if err := removeStorePath(fs, path, report, &report.RemovedMetadata); err != nil {
			return err
		}
		return removeStorePath(fs, paths.Body, report, &report.RemovedBodies)
	}

	sum, size, err := hashStoreFile(ctx, fs, paths.Body)
	if err != nil {
		if os.IsNotExist(err) {
			return removeStorePath(fs, path, report, &report.RemovedMetadata)
		}
		return fmt.Errorf("hash body: %w", err)
	}
	if size != meta.BodyLength || hex.EncodeToString(sum[:]) != meta.BodySHA256 {
		if err := removeStorePath(fs, path, report, &report.RemovedMetadata); err != nil {
			return err
		}
		return removeStorePath(fs, paths.Body, report, &report.RemovedBodies)
	}

	metaInfo, statErr := fs.stat(path)
	if statErr != nil {
		return fmt.Errorf("stat metadata: %w", statErr)
	}
	lastAccess := meta.LastAccess
	if lastAccess.IsZero() {
		lastAccess = metaInfo.ModTime()
	}

	index.upsert(indexEntry{
		Identity:       meta.Identity,
		Generation:     meta.Generation,
		Revision:       meta.Revision,
		Status:         meta.Status,
		BodyLength:     meta.BodyLength,
		MetadataLength: metaInfo.Size(),
		Freshness:      meta.Freshness,
		LastAccess:     lastAccess,
	})
	report.Registered++
	return nil
}

func cleanupBodyFile(
	fs storeFS,
	layout objectLayout,
	index *storeIndex,
	report *recoveryReport,
	path string,
	entry os.DirEntry,
) error {
	regular, err := storeEntryIsRegular(fs, path, entry)
	if err != nil {
		return err
	}
	if !regular || !strings.HasSuffix(entry.Name(), ".body") {
		return removeStorePath(fs, path, report, &report.RemovedBodies)
	}
	rel, err := filepath.Rel(layout.bodyRoot(), path)
	if err != nil {
		return removeStorePath(fs, path, report, &report.RemovedBodies)
	}
	id, generation, ok := parseBodyRelativePath(rel)
	if !ok {
		return removeStorePath(fs, path, report, &report.RemovedBodies)
	}
	paths, err := layout.paths(id, generation)
	if err != nil || filepath.Clean(paths.Body) != filepath.Clean(path) {
		return removeStorePath(fs, path, report, &report.RemovedBodies)
	}
	stored, ok := index.lookup(id)
	if !ok || stored.Generation != generation {
		return removeStorePath(fs, path, report, &report.RemovedBodies)
	}
	return nil
}

func parseBodyRelativePath(rel string) (objectIdentity, uint64, bool) {
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 5 {
		return objectIdentity{}, 0, false
	}
	baseHash, variantHash, file := parts[2], parts[3], parts[4]
	if !validHashHex(baseHash) || !validHashHex(variantHash) {
		return objectIdentity{}, 0, false
	}
	if parts[0] != baseHash[0:2] || parts[1] != baseHash[2:4] {
		return objectIdentity{}, 0, false
	}
	if !strings.HasSuffix(file, ".body") {
		return objectIdentity{}, 0, false
	}
	generation, err := strconv.ParseUint(strings.TrimSuffix(file, ".body"), 10, 64)
	if err != nil || generation == 0 {
		return objectIdentity{}, 0, false
	}
	id := objectIdentity{
		BaseKeyVersion:     baseKeyVersion,
		BaseKeyHash:        baseHash,
		VariantHashVersion: variantHashVersionString,
		VariantHash:        variantHash,
	}
	if err := id.validate(); err != nil {
		return objectIdentity{}, 0, false
	}
	return id, generation, true
}

func readStoredMetadata(fs storeFS, path string) (storedMetadata, error) {
	file, err := fs.open(path)
	if err != nil {
		return storedMetadata{}, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return storedMetadata{}, err
	}
	if !info.Mode().IsRegular() {
		return storedMetadata{}, fmt.Errorf("%w: metadata is not a regular file", errMetadataInvalid)
	}

	data, err := io.ReadAll(io.LimitReader(file, maxRecoveryMetadataBytes+1))
	if err != nil {
		return storedMetadata{}, err
	}
	if len(data) > maxRecoveryMetadataBytes {
		return storedMetadata{}, errRecoveryMetadataTooLarge
	}
	var meta storedMetadata
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&meta); err != nil {
		return storedMetadata{}, fmt.Errorf("%w: json", errMetadataInvalid)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return storedMetadata{}, fmt.Errorf("%w: trailing json", errMetadataInvalid)
	}
	if err := meta.validate(0); err != nil {
		return storedMetadata{}, err
	}
	return meta, nil
}

func isInvalidStoredMetadata(err error) bool {
	return errors.Is(err, errMetadataInvalid) ||
		errors.Is(err, errUnsupportedSchema) ||
		errors.Is(err, errUnsupportedIdentity) ||
		errors.Is(err, errMetadataHeaderInvalid) ||
		errors.Is(err, errRecoveryMetadataTooLarge)
}

// hashStoreFile streams SHA-256 without loading the body into memory.
func hashStoreFile(ctx context.Context, fs storeFS, path string) ([32]byte, int64, error) {
	file, err := fs.open(path)
	if err != nil {
		return [32]byte{}, 0, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return [32]byte{}, 0, err
	}
	if !info.Mode().IsRegular() {
		return [32]byte{}, 0, fmt.Errorf("%w: body is not a regular file", errStoreFSInvalid)
	}

	hash := sha256.New()
	buf := make([]byte, 32*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return [32]byte{}, 0, err
		}
		n, readErr := file.Read(buf)
		if n > 0 {
			_, _ = hash.Write(buf[:n])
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
	copy(sum[:], hash.Sum(nil))
	return sum, total, nil
}

func clearStoreDir(ctx context.Context, fs storeFS, dir string, report *recoveryReport, counter *int, bestEffort bool) error {
	entries, err := fs.readDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := removeStorePath(fs, filepath.Join(dir, entry.Name()), report, counter); err != nil {
			if !bestEffort {
				return err
			}
		}
	}
	return nil
}

func removeStorePath(fs storeFS, path string, report *recoveryReport, counter *int) error {
	if err := fs.removeAll(path); err != nil {
		report.CleanupFailures++
		return fmt.Errorf("remove cache file: %w", err)
	}
	*counter = *counter + 1
	return nil
}
