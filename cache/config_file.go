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

func statReadReason(err error) string {
	switch {
	case os.IsNotExist(err):
		return "file not found"
	case os.IsPermission(err):
		return "permission denied"
	default:
		return "stat failed"
	}
}

func openReadReason(err error) string {
	switch {
	case os.IsNotExist(err):
		return "file not found"
	case os.IsPermission(err):
		return "permission denied"
	default:
		return "open failed"
	}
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
// Known limitation: a path replaced by a FIFO between Stat and Open can still
// block Open. Non-regular files already identified by Stat are rejected, and
// LimitReader bounds bytes read after Open, but that replacement race is not
// solved here.
func LoadStandaloneFile(path string) (ConfigLayer, error) {
	var empty ConfigLayer
	if strings.TrimSpace(path) == "" {
		return empty, readConfigError("empty path")
	}
	info, err := os.Stat(path)
	if err != nil {
		return empty, readConfigError(statReadReason(err))
	}
	if !info.Mode().IsRegular() {
		return empty, readConfigError("not a regular file")
	}
	if info.Size() > maxRulesBytes {
		return empty, fmt.Errorf("CFG-008: YAML config is %d bytes, limit is %d", info.Size(), maxRulesBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return empty, readConfigError(openReadReason(err))
	}
	defer func() { _ = f.Close() }()
	// The limit is maxRulesBytes+1 so an oversized file is detected after the
	// read even if it grew past the Stat pre-check.
	data, err := io.ReadAll(io.LimitReader(f, maxRulesBytes+1))
	if err != nil {
		return empty, readConfigError("read failed")
	}
	if len(data) > maxRulesBytes {
		return empty, fmt.Errorf("CFG-008: YAML config is %d bytes, limit is %d", len(data), maxRulesBytes)
	}
	return ParseStandaloneFileLayer(data)
}
