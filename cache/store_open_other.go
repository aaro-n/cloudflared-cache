//go:build !linux

package cache

import "os"

func openStoreReadFile(path string) (storeReadFile, error) {
	return os.Open(path)
}
