//go:build !linux

package cache

import "errors"

var errDiskCheckUnsupported = errors.New("cache disk check unsupported on this platform")

func statfsFreeBytes(string) (uint64, error) {
	return 0, errDiskCheckUnsupported
}

func isNoSpaceError(error) bool     { return false }
func isQuotaError(error) bool       { return false }
func isFDExhaustedError(error) bool { return false }
