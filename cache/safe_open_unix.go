//go:build (aix || darwin || dragonfly || freebsd || netbsd || openbsd || solaris) && !linux

package cache

import (
	"errors"
	"os"
	"syscall"
)

// openInputFilePlatform opens a config/rules file on non-Linux Unix systems
// without following a final symlink and without blocking on a FIFO. The caller
// still fstat-checks the opened fd and rejects non-regular files.
func openInputFilePlatform(path string) (*os.File, string) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		switch {
		case errors.Is(err, syscall.ENOENT):
			return nil, "file not found"
		case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
			return nil, "permission denied"
		case errors.Is(err, syscall.ELOOP):
			return nil, "not a regular file"
		default:
			return nil, "open failed"
		}
	}
	return os.NewFile(uintptr(fd), path), ""
}
