//go:build !linux && !aix && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !solaris

package cache

import "os"

// openStoreReadFile is the fallback for platforms without O_NOFOLLOW or
// O_NONBLOCK. Callers still fstat the opened fd and reject non-regular files.
func openStoreReadFile(path string) (storeReadFile, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, &os.PathError{Op: "open", Path: path, Err: errObjectTypeInvalid}
	}
	return os.Open(path)
}
