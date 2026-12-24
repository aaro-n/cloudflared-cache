//go:build (aix || darwin || dragonfly || freebsd || netbsd || openbsd || solaris) && !linux

package cache

import (
	"errors"
	"os"
	"syscall"
)

// openStoreReadFile opens a store body/metadata file without following a final
// symlink and without blocking if the path was swapped to a FIFO. Callers
// verify the opened fd is a regular file via Stat.
func openStoreReadFile(path string) (storeReadFile, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) {
			return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}
