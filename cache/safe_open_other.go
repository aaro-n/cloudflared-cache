//go:build !linux && !aix && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !solaris

package cache

import "os"

// openInputFilePlatform is the fallback for platforms without O_NOFOLLOW or
// O_NONBLOCK support in syscall. Cache is disabled on non-Linux platforms (D52)
// before config files are read; direct callers still get a pre-open lstat check
// and an opened-fd fstat check in openRegularInput.
func openInputFilePlatform(path string) (*os.File, string) {
	info, err := os.Lstat(path)
	if err != nil {
		switch {
		case os.IsNotExist(err):
			return nil, "file not found"
		case os.IsPermission(err):
			return nil, "permission denied"
		default:
			return nil, "stat failed"
		}
	}
	if !info.Mode().IsRegular() {
		return nil, "not a regular file"
	}
	f, err := os.Open(path)
	if err != nil {
		switch {
		case os.IsNotExist(err):
			return nil, "file not found"
		case os.IsPermission(err):
			return nil, "permission denied"
		default:
			return nil, "open failed"
		}
	}
	return f, ""
}
