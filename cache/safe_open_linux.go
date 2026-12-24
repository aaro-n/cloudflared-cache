//go:build linux

package cache

import (
	"errors"
	"os"
	"syscall"
)

// openInputFilePlatform opens a config/rules file without following a final
// symlink and without blocking on a FIFO. The caller must still fstat the fd
// and reject non-regular files; O_NONBLOCK only prevents open() from waiting
// for a FIFO writer (regular file reads are unaffected).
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
