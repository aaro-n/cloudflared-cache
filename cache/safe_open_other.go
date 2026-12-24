//go:build !linux

package cache

import "os"

// openInputFilePlatform is the non-Linux fallback. Cache is disabled on
// non-Linux platforms (D52) before config files are read; direct callers still
// get a regular-file check through the opened fd in openRegularInput.
func openInputFilePlatform(path string) (*os.File, string) {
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
