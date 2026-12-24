// Command filesize enforces the single-file size policy in
// scripts/file-size.policy. It is stdlib-only so it can run without a module.
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type policy struct {
	roots      []string
	exclude    []string
	exts       []string
	warnSource int
	maxSource  int
	warnTest   int
	maxTest    int
}

func main() {
	pol, err := loadPolicy("scripts/file-size.policy")
	if err != nil {
		fmt.Fprintln(os.Stderr, "file-size:", err)
		os.Exit(2)
	}
	var failures, warnings, scanned int
	for _, root := range pol.roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, relErr := filepath.Rel(".", path)
			if relErr != nil {
				rel = path
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if rel == "." {
					return nil
				}
				if pol.excluded(rel) {
					return fs.SkipDir
				}
				return nil
			}
			if pol.excluded(rel) {
				return nil
			}
			ext := strings.TrimPrefix(filepath.Ext(path), ".")
			if !pol.hasExt(ext) {
				return nil
			}
			scanned++
			lines, err := countLines(path)
			if err != nil {
				return err
			}
			if exempt(path) {
				return nil
			}
			isTest := strings.HasSuffix(path, "_test.go")
			warn, max := pol.warnSource, pol.maxSource
			if isTest {
				warn, max = pol.warnTest, pol.maxTest
			}
			switch {
			case lines > max:
				failures++
				fmt.Printf("FAIL %s: %d lines > %d\n", rel, lines, max)
			case lines > warn:
				warnings++
				if os.Getenv("GITHUB_ACTIONS") == "true" {
					fmt.Printf("::warning file=%s::WARN %s: %d lines > %d\n", rel, rel, lines, warn)
				} else {
					fmt.Printf("WARN %s: %d lines > %d\n", rel, lines, warn)
				}
			}
			return nil
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "file-size:", err)
			os.Exit(2)
		}
	}
	if failures > 0 {
		fmt.Printf("file-size FAILED: %d failure(s), %d warning(s)\n", failures, warnings)
		os.Exit(1)
	}
	if scanned == 0 {
		fmt.Fprintln(os.Stderr, "file-size: no files matched policy; check extensions/exclude_dirs")
		os.Exit(2)
	}
	fmt.Printf("file-size OK: source warn/max %d/%d, test warn/max %d/%d (%d warning(s))\n",
		pol.warnSource, pol.maxSource, pol.warnTest, pol.maxTest, warnings)
}

func loadPolicy(path string) (policy, error) {
	f, err := os.Open(path)
	if err != nil {
		return policy{}, err
	}
	defer f.Close()
	var pol policy
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return policy{}, fmt.Errorf("invalid policy line %q", line)
		}
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		if seen[key] {
			return policy{}, fmt.Errorf("duplicate policy key %q", key)
		}
		seen[key] = true
		switch key {
		case "scan_roots":
			pol.roots = splitCSV(val)
		case "exclude_dirs":
			pol.exclude = splitCSV(val)
		case "extensions":
			pol.exts = splitCSV(val)
		case "warn_source_lines":
			if pol.warnSource, err = atoi(key, val); err != nil {
				return policy{}, err
			}
		case "max_source_lines":
			if pol.maxSource, err = atoi(key, val); err != nil {
				return policy{}, err
			}
		case "warn_test_lines":
			if pol.warnTest, err = atoi(key, val); err != nil {
				return policy{}, err
			}
		case "max_test_lines":
			if pol.maxTest, err = atoi(key, val); err != nil {
				return policy{}, err
			}
		default:
			return policy{}, fmt.Errorf("unknown policy key %q", key)
		}
	}
	if err := sc.Err(); err != nil {
		return policy{}, err
	}
	for _, key := range []string{
		"scan_roots", "exclude_dirs", "extensions",
		"warn_source_lines", "max_source_lines", "warn_test_lines", "max_test_lines",
	} {
		if !seen[key] {
			return policy{}, fmt.Errorf("missing policy key %q", key)
		}
	}
	if len(pol.roots) == 0 {
		return policy{}, fmt.Errorf("scan_roots is empty")
	}
	if len(pol.exts) == 0 {
		return policy{}, fmt.Errorf("extensions is empty")
	}
	for _, e := range pol.exts {
		if strings.HasPrefix(e, ".") {
			return policy{}, fmt.Errorf("extensions must not include a leading dot: %q", e)
		}
	}
	if pol.warnSource > pol.maxSource || pol.warnTest > pol.maxTest {
		return policy{}, fmt.Errorf("warn threshold must be <= max threshold")
	}
	return pol, nil
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, filepath.ToSlash(p))
		}
	}
	return out
}

func atoi(key, s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid %s %q", key, s)
	}
	return n, nil
}

func (p policy) excluded(rel string) bool {
	for _, ex := range p.exclude {
		if rel == ex || strings.HasPrefix(rel, ex+"/") {
			return true
		}
	}
	return false
}

func (p policy) hasExt(ext string) bool {
	for _, e := range p.exts {
		if ext == e {
			return true
		}
	}
	return false
}

// countLines matches `wc -l`: the number of newline bytes. A final line
// without a trailing newline is not counted.
func countLines(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return bytes.Count(data, []byte("\n")), nil
}

func exempt(path string) bool {
	head, err := os.Open(path)
	if err != nil {
		return false
	}
	defer head.Close()
	sc := bufio.NewScanner(head)
	line := 0
	for sc.Scan() && line < 5 {
		text := sc.Text()
		if line < 3 && strings.Contains(text, "filesize:allow") {
			return true
		}
		if strings.Contains(text, "Code generated") && strings.Contains(text, "DO NOT EDIT") {
			return true
		}
		line++
	}
	return false
}
