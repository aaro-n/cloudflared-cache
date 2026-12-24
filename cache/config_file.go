package cache

// Stage-A standalone cache file selection and loading (CFG-006 §2.1, B-2).
// The CLI --cache-config flag only selects a file; it is not a field layer.

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// SelectConfigFile applies the stage-A selector order: a non-empty
// --cache-config value wins over CLOUDFLARED_CACHE_CONFIG. Values are trimmed
// and whitespace-only values count as unset (CFG6-11). It does not touch the
// filesystem and reports no errors.
func SelectConfigFile(cliPath, envPath string) (path string, selected bool) {
	if v := strings.TrimSpace(cliPath); v != "" {
		return v, true
	}
	if v := strings.TrimSpace(envPath); v != "" {
		return v, true
	}
	return "", false
}

func readConfigError(reason string) error {
	return fmt.Errorf("CFG-007: read standalone cache config: %s", reason)
}

// openRegularInput opens path safely, then fstat checks the opened fd so the
// type and size belong to the same inode that is read. Linux uses O_NOFOLLOW
// and O_NONBLOCK to reject symlinks without following and FIFOs without
// blocking (nginx/Varnish open-then-fstat pattern).
func openRegularInput(path string) (*os.File, os.FileInfo, string) {
	f, reason := openInputFilePlatform(path)
	if reason != "" {
		return nil, nil, reason
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, "stat failed"
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, "not a regular file"
	}
	return f, info, ""
}

// LoadStandaloneFile reads and strictly parses the single standalone cache
// config file selected in stage A. It never falls back to another candidate.
//
// Error contract:
//   - unreadable path -> "CFG-007: read standalone cache config: <reason>",
//     which ClassifyConfigError maps to config_unreadable;
//   - more than maxRulesBytes -> CFG-008 (config_too_large);
//   - content errors are returned unchanged from ParseStandaloneFileLayer
//     (CFG-005/CFG-007), never prefixed with "read ".
//
// Error text never includes the file path or any config value.
//
// On Linux the path is opened with O_NOFOLLOW|O_NONBLOCK and classified from
// fstat on the opened fd: symlinks are rejected with ELOOP, a FIFO returns
// immediately and is rejected as non-regular, and the size check describes the
// same inode that is read. On non-Linux the fallback still fstat-checks the fd;
// cache setup disables the cache before reading these files (D52).
func LoadStandaloneFile(path string) (ConfigLayer, error) {
	var empty ConfigLayer
	if strings.TrimSpace(path) == "" {
		return empty, readConfigError("empty path")
	}
	f, info, reason := openRegularInput(path)
	if reason != "" {
		return empty, readConfigError(reason)
	}
	defer func() { _ = f.Close() }()
	if info.Size() > maxRulesBytes {
		return empty, fmt.Errorf("CFG-008: YAML config is %d bytes, limit is %d", info.Size(), maxRulesBytes)
	}
	// The limit is maxRulesBytes+1 so an oversized file is detected after the
	// read even if it grew past the fstat pre-check.
	data, err := io.ReadAll(io.LimitReader(f, maxRulesBytes+1))
	if err != nil {
		return empty, readConfigError("read failed")
	}
	if len(data) > maxRulesBytes {
		return empty, fmt.Errorf("CFG-008: YAML config is %d bytes, limit is %d", len(data), maxRulesBytes)
	}
	return ParseStandaloneFileLayer(data)
}
