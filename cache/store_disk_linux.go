//go:build linux

package cache

import (
	"errors"
	"syscall"
)

// statfsFreeBytes reports the unprivileged free bytes on the filesystem that
// contains path. Linux is the only supported v1 platform (PD-18).
func statfsFreeBytes(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

func isNoSpaceError(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}

func isQuotaError(err error) bool {
	return errors.Is(err, syscall.EDQUOT)
}

func isFDExhaustedError(err error) bool {
	return errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE)
}
