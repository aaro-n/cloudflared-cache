// Command buildmanifest manages the ACC-2B-2 build input manifest lifecycle.
// Stdlib-only; run without a module via:
//
//	go run ./scripts/buildmanifest/main.go ./scripts/buildmanifest/strictjson.go <write|finalize|verify> [flags]
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	manifestVersion         = "build-input-manifest-v2"
	legacyManifestVersionV1 = "build-input-manifest-v1"
	statePending            = "pending"
	stateFinal              = "final"
	targetPackage           = "./cmd/cloudflared"
)

var fixedExclusions = []string{".git", "dist"}
var projectVersionRe = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

type Manifest struct {
	ManifestVersion string        `json:"manifest_version"`
	ManifestState   string        `json:"manifest_state"`
	GeneratedAt     string        `json:"generated_at"`
	RunID           string        `json:"run_id"`
	BuildID         string        `json:"build_id"`
	Project         ProjectInfo   `json:"project"`
	Upstream        UpstreamInfo  `json:"upstream"`
	Patches         PatchesInfo   `json:"patches"`
	Inputs          InputsInfo    `json:"inputs"`
	Toolchain       ToolchainInfo `json:"toolchain"`
	Build           BuildInfo     `json:"build"`
	BaseImage       BaseImageInfo `json:"base_image"`
	Output          *OutputInfo   `json:"output,omitempty"`
}
type ProjectInfo struct {
	Version              string `json:"version"`
	Repository           string `json:"repository"`
	Commit               string `json:"commit"`
	WorktreeClean        bool   `json:"worktree_clean"`
	WorktreeStatusSHA256 string `json:"worktree_status_sha256"`
}
type UpstreamInfo struct {
	Tag           string `json:"tag"`
	Commit        string `json:"commit"`
	LockSHA256    string `json:"lock_sha256"`
	AssembledHead string `json:"assembled_head"`
}
type PatchFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}
type PatchesInfo struct {
	Files            []PatchFile `json:"files"`
	SeriesSHA256     string      `json:"series_sha256"`
	SeriesFileSHA256 string      `json:"series_file_sha256"`
}
type InputsInfo struct {
	BuildDir            string   `json:"build_dir"`
	AssembledDiffSHA256 string   `json:"assembled_diff_sha256"`
	CacheTreeSHA256     string   `json:"cache_tree_sha256"`
	CacheFileCount      int      `json:"cache_file_count"`
	BuildTreeSHA256     string   `json:"build_tree_sha256"`
	BuildTreeExclusions []string `json:"build_tree_exclusions"`
}
type ToolchainInfo struct {
	GoVersionOutput string `json:"go_version_output"`
	GOVERSION       string `json:"goversion"`
	GOOS            string `json:"goos"`
	GOARCH          string `json:"goarch"`
	CGOEnabled      string `json:"cgo_enabled"`
	GOTOOLCHAIN     string `json:"gotoolchain"`
}
type BuildInfo struct {
	Target     string   `json:"target"`
	GOOS       string   `json:"goos"`
	GOARCH     string   `json:"goarch"`
	CGOEnabled string   `json:"cgo_enabled"`
	GOAMD64    string   `json:"goamd64,omitempty"`
	GoVersion  string   `json:"go_version"`
	GOFLAGS    string   `json:"goflags"`
	GOWORK     string   `json:"gowork"`
	Trimpath   bool     `json:"trimpath"`
	Buildvcs   bool     `json:"buildvcs"`
	LDFlags    []string `json:"ldflags"`
}
type BaseImageInfo struct {
	Reference string `json:"reference"`
	Digest    string `json:"digest"`
	Platform  string `json:"platform"`
}
type OutputInfo struct {
	Binary  string `json:"binary"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	BuiltAt string `json:"built_at"`
}
type options struct {
	root, buildDir, pending, out, binary string
	repository, runID, buildID           string
	upstreamTag, upstreamCommit          string
	baseImage, basePlatform, ldflags     string
	expectGoVersion, target              string
	trimpath, buildvcs                   bool
}
type resolved struct {
	root, out, pending, binary string
	buildDir, buildDirRel      string
}
type manifestErr struct{ err error }

func main() { os.Exit(run(os.Args[1:], os.Stderr)) }
func guard(fn func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if me, ok := r.(manifestErr); ok {
				err = me.err
				return
			}
			panic(r)
		}
	}()
	fn()
	return nil
}
func must(err error) {
	if err != nil {
		panic(manifestErr{err})
	}
}
func fail(format string, args ...any) { panic(manifestErr{fmt.Errorf(format, args...)}) }
func require(cond bool, format string, args ...any) {
	if !cond {
		fail(format, args...)
	}
}
func val[T any](v T, err error) T { must(err); return v }
func run(args []string, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: buildmanifest <write|finalize|verify> [flags]")
		return 2
	}
	var err error
	switch args[0] {
	case "write":
		err = runWrite(args[1:], stderr)
	case "finalize":
		err = runFinalize(args[1:], stderr)
	case "verify":
		err = runVerify(args[1:], stderr)
	default:
		fmt.Fprintf(stderr, "buildmanifest: unknown command %q\n", args[0])
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "buildmanifest:", err)
		return 1
	}
	return 0
}
func newFlagSet(name string, o *options, withBinary bool, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.root, "root", ".", "project root")
	fs.StringVar(&o.buildDir, "build-dir", "", "build tree relative to project root")
	fs.StringVar(&o.pending, "pending", "dist/build-input.pending.json", "pending manifest path")
	fs.StringVar(&o.out, "out", "dist/build-manifest.json", "final manifest path")
	fs.StringVar(&o.repository, "repository", os.Getenv("GITHUB_REPOSITORY"), "project repository")
	fs.StringVar(&o.runID, "run-id", envOr("GITHUB_RUN_ID", "local"), "run id")
	fs.StringVar(&o.buildID, "build-id", envOr("GITHUB_RUN_ID", "local"), "build id")
	fs.StringVar(&o.upstreamTag, "upstream-tag", os.Getenv("UPSTREAM_TAG"), "upstream release tag")
	fs.StringVar(&o.upstreamCommit, "upstream-commit", os.Getenv("UPSTREAM_COMMIT"), "upstream commit")
	fs.StringVar(&o.baseImage, "base-image", "", "official base image reference with @sha256: digest")
	fs.StringVar(&o.basePlatform, "base-platform", "linux/amd64", "base image platform")
	fs.StringVar(&o.ldflags, "ldflags", "", "go build -ldflags value")
	fs.StringVar(&o.expectGoVersion, "expect-go-version", "", "expected GOVERSION (default from upstream.lock)")
	fs.StringVar(&o.target, "target", targetPackage, "build target package")
	fs.BoolVar(&o.trimpath, "trimpath", true, "build uses -trimpath")
	fs.BoolVar(&o.buildvcs, "buildvcs", false, "build uses -buildvcs value")
	if withBinary {
		fs.StringVar(&o.binary, "binary", "", "built binary path")
	}
	return fs
}
func runWrite(args []string, stderr io.Writer) error {
	return guard(func() {
		var o options
		must(newFlagSet("write", &o, false, stderr).Parse(args))
		r := resolveOptions(&o)
		require(r.out != r.pending, "out and pending paths must differ")
		removeIfExists(r.out)
		removeIfExists(r.pending)
		m := computeManifest(&o, r)
		m.ManifestState, m.GeneratedAt, m.Output = statePending, time.Now().UTC().Format(time.RFC3339), nil
		validateManifestShape(m, statePending)
		writeJSONAtomic(r.pending, m)
	})
}
func runFinalize(args []string, stderr io.Writer) error {
	return guard(func() {
		var o options
		must(newFlagSet("finalize", &o, true, stderr).Parse(args))
		require(o.binary != "", "finalize requires -binary")
		r := resolveOptions(&o)
		require(r.out != r.pending, "out and pending paths must differ")
		// A failed finalize must never leave an older final manifest behind.
		removeIfExists(r.out)
		pending := readManifest(r.pending)
		require(pending.ManifestState == statePending, "pending manifest state is %q, want %q", pending.ManifestState, statePending)
		validateManifestShape(pending, statePending)
		current := computeManifest(&o, r)
		require(sameInputs(pending, current), "build inputs changed since write: pending snapshot does not match current inputs")
		sum, size := hashFile(r.binary)
		require(size > 0, "binary is empty")
		now := time.Now().UTC().Format(time.RFC3339)
		final := pending
		final.ManifestState, final.GeneratedAt = stateFinal, now
		final.Output = &OutputInfo{Binary: filepath.Base(r.binary), SHA256: sum, Size: size, BuiltAt: now}
		validateManifestShape(final, stateFinal)
		writeJSONAtomic(r.out, final)
		removeIfExists(r.pending)
	})
}
func runVerify(args []string, stderr io.Writer) error {
	return guard(func() {
		var o options
		must(newFlagSet("verify", &o, true, stderr).Parse(args))
		require(o.binary != "", "verify requires -binary")
		r := resolveOptions(&o)
		require(r.out != r.pending, "out and pending paths must differ")
		_, statErr := os.Lstat(r.pending)
		require(errors.Is(statErr, os.ErrNotExist), "pending manifest must not exist during verify: %s", r.pending)
		final := readManifest(r.out)
		require(final.ManifestState == stateFinal, "final manifest state is %q, want %q", final.ManifestState, stateFinal)
		validateManifestShape(final, stateFinal)
		current := computeManifest(&o, r)
		require(sameInputs(final, current), "manifest inputs do not match current inputs")
		sum, size := hashFile(r.binary)
		require(sum == final.Output.SHA256 && size == final.Output.Size &&
			filepath.Base(r.binary) == final.Output.Binary, "binary does not match final manifest output")
	})
}
func resolveOptions(o *options) resolved {
	root := val(filepath.Abs(o.root))
	root = filepath.Clean(root)
	require(o.buildDir != "", "-build-dir is required")
	bd := filepath.ToSlash(filepath.Clean(o.buildDir))
	require(!filepath.IsAbs(o.buildDir) && isCleanRel(bd), "invalid -build-dir %q", o.buildDir)
	return resolved{root: root, out: absJoin(root, o.out), pending: absJoin(root, o.pending),
		binary: absJoin(root, o.binary), buildDir: filepath.Join(root, filepath.FromSlash(bd)), buildDirRel: bd}
}
func absJoin(root, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(root, p))
}
func computeManifest(o *options, r resolved) Manifest {
	require(o.repository != "" && o.runID != "" && o.buildID != "", "-repository, -run-id and -build-id are required")
	require(o.target == targetPackage && o.trimpath && !o.buildvcs,
		"formal build requires target ./cmd/cloudflared, -trimpath and -buildvcs=false")
	ldflags := splitFields(o.ldflags)
	require(len(ldflags) > 0, "-ldflags is required")
	base := parseBaseImage(o.baseImage, o.basePlatform)
	lockRaw, lock := parseLock(filepath.Join(r.root, "upstream.lock"))
	tag, commit := firstNonEmpty(o.upstreamTag, lock["upstream_tag"]), firstNonEmpty(o.upstreamCommit, lock["upstream_commit"])
	require(validateTag(tag) == nil, "invalid upstream tag %q", tag)
	require(isCommit(commit), "upstream commit %q is not a full lowercase hex commit", commit)
	expectGo := o.expectGoVersion
	if expectGo == "" {
		lockGo := lock["go_version"]
		require(lockGo != "", "upstream.lock has no go_version; pass -expect-go-version")
		expectGo = lockGo
		if !strings.HasPrefix(expectGo, "go") {
			expectGo = "go" + expectGo
		}
	}
	projCommit := gitOut(r.root, "rev-parse", "HEAD")
	require(isCommit(projCommit), "project HEAD %q is not a full lowercase hex commit", projCommit)
	clean, statusHash := worktreeState(r.root, excludedRels(r.root, r.pending, r.out))
	require(clean, "project worktree is not clean")
	patches, allowedPaths := collectPatches(r.root)
	head := gitOut(r.buildDir, "rev-parse", "HEAD")
	require(head == commit, "assembled HEAD %s does not match upstream commit %s", head, commit)
	require(gitOut(r.buildDir, "cat-file", "-t", head) == "commit", "assembled HEAD %s is not a commit object", head)
	checkTrackedPaths(r.buildDir, allowedPaths)
	checkUntrackedPaths(r.buildDir)
	diffOut := git(r.buildDir, "diff", "--binary", "--no-color", "--no-ext-diff", "HEAD", "--")
	cacheHash, cacheCount := hashTree(filepath.Join(r.buildDir, "cache"), nil)
	require(cacheCount > 0, "assembled cache/ tree has no regular files")
	buildHash, _ := hashTree(r.buildDir, fixedExclusions)
	goVersionOut := runGoVersion(r.buildDir)
	goEnv := runGoEnv(r.buildDir)
	require(goEnv["GOVERSION"] == expectGo, "toolchain GOVERSION %q does not match expected %q", goEnv["GOVERSION"], expectGo)
	for _, c := range []struct{ key, want string }{
		{"GOOS", "linux"}, {"GOARCH", "amd64"}, {"CGO_ENABLED", "0"}, {"GOTOOLCHAIN", "local"}, {"GOWORK", "off"}, {"GOFLAGS", ""},
	} {
		require(goEnv[c.key] == c.want, "toolchain/env %s=%q, want %q", c.key, goEnv[c.key], c.want)
	}
	require(base.Platform == goEnv["GOOS"]+"/"+goEnv["GOARCH"],
		"base image platform %q does not match build platform %s/%s", base.Platform, goEnv["GOOS"], goEnv["GOARCH"])
	goamd64 := goEnv["GOAMD64"]
	require(goamd64 != "", "go env GOAMD64 is empty")
	return Manifest{
		ManifestVersion: manifestVersion, RunID: o.runID, BuildID: o.buildID,
		Project: ProjectInfo{Version: readProjectVersion(r.root), Repository: o.repository, Commit: projCommit,
			WorktreeClean: clean, WorktreeStatusSHA256: statusHash},
		Upstream: UpstreamInfo{Tag: tag, Commit: commit, LockSHA256: sha256Hex(lockRaw), AssembledHead: head},
		Patches:  patches,
		Inputs: InputsInfo{BuildDir: r.buildDirRel, AssembledDiffSHA256: sha256Hex(diffOut),
			CacheTreeSHA256: cacheHash, CacheFileCount: cacheCount, BuildTreeSHA256: buildHash,
			BuildTreeExclusions: append([]string(nil), fixedExclusions...)},
		Toolchain: ToolchainInfo{GoVersionOutput: goVersionOut, GOVERSION: goEnv["GOVERSION"], GOOS: goEnv["GOOS"],
			GOARCH: goEnv["GOARCH"], CGOEnabled: goEnv["CGO_ENABLED"], GOTOOLCHAIN: goEnv["GOTOOLCHAIN"]},
		Build: BuildInfo{Target: o.target, GOOS: goEnv["GOOS"], GOARCH: goEnv["GOARCH"], CGOEnabled: goEnv["CGO_ENABLED"],
			GOAMD64: goamd64, GoVersion: goEnv["GOVERSION"], GOFLAGS: goEnv["GOFLAGS"], GOWORK: goEnv["GOWORK"],
			Trimpath: o.trimpath, Buildvcs: o.buildvcs, LDFlags: ldflags},
		BaseImage: base,
	}
}
func parseLock(path string) ([]byte, map[string]string) {
	raw := val(os.ReadFile(path))
	out := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = trimASCII(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, ":"); ok {
			out[trimASCII(k)] = trimASCII(v)
		}
	}
	return raw, out
}
func collectPatches(root string) (PatchesInfo, map[string]bool) {
	rawSeries := val(os.ReadFile(filepath.Join(root, "patches", "series")))
	var names []string
	seen := map[string]bool{}
	for i, raw := range strings.Split(string(rawSeries), "\n") {
		name := trimASCII(raw)
		if name == "" || strings.HasPrefix(name, "#") {
			continue
		}
		require(isValidSeriesName(name), "patches/series:%d: invalid entry %q", i+1, name)
		require(!seen[name], "patches/series:%d: duplicate entry %q", i+1, name)
		seen[name] = true
		names = append(names, name)
	}
	require(len(names) > 0, "patches/series has no entries")
	files := make([]PatchFile, 0, len(names))
	allowed := map[string]bool{}
	var seriesInput strings.Builder
	for _, name := range names {
		p := filepath.Join(root, "patches", name)
		info := val(os.Stat(p))
		require(info.Mode().IsRegular(), "patch %s is not a regular file", name)
		data := val(os.ReadFile(p))
		for _, path := range patchPaths(data) {
			allowed[path] = true
		}
		sum := sha256Hex(data)
		files = append(files, PatchFile{Name: name, SHA256: sum, Size: int64(len(data))})
		fmt.Fprintf(&seriesInput, "%s  %s\n", sum, name)
	}
	patchesDir := filepath.Join(root, "patches")
	must(filepath.WalkDir(patchesDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".patch") {
			return err
		}
		rel, err := filepath.Rel(patchesDir, path)
		if err != nil {
			return err
		}
		if rel = filepath.ToSlash(rel); !seen[rel] {
			return fmt.Errorf("patch not listed in patches/series: %s", rel)
		}
		return nil
	}))
	return PatchesInfo{Files: files, SeriesSHA256: sha256Hex([]byte(seriesInput.String())),
		SeriesFileSHA256: sha256Hex(rawSeries)}, allowed
}
func patchPaths(data []byte) []string {
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "diff --git ") {
			continue
		}
		fields := strings.Fields(line)
		require(len(fields) == 4, "malformed diff header %q", line)
		a, b := fields[2], fields[3]
		require(strings.HasPrefix(a, "a/") && strings.HasPrefix(b, "b/"), "unexpected diff paths %q %q", a, b)
		ap, bp := strings.TrimPrefix(a, "a/"), strings.TrimPrefix(b, "b/")
		require(ap == bp, "rename patches are not supported: %q -> %q", ap, bp)
		require(isCleanRel(ap), "invalid patch path %q", ap)
		out = append(out, ap)
	}
	require(len(out) > 0, "no diff --git header found")
	return out
}
func checkTrackedPaths(buildDir string, allowed map[string]bool) {
	changed := map[string]bool{}
	for _, p := range splitNUL(git(buildDir, "diff", "--name-only", "-z", "HEAD", "--")) {
		changed[p] = true
	}
	for p := range changed {
		require(allowed[p], "assembled tree has tracked change outside patch boundary: %s", p)
	}
	for p := range allowed {
		require(changed[p], "expected patch path not present in assembled tree: %s", p)
	}
}
func checkUntrackedPaths(buildDir string) {
	for _, p := range splitNUL(git(buildDir, "ls-files", "--others", "--exclude-standard", "-z")) {
		require(strings.HasPrefix(p, "cache/"), "unexpected untracked file in build tree: %s", p)
	}
}
func worktreeState(root string, excludeRels []string) (bool, string) {
	out := git(root, "status", "--porcelain=v1", "--untracked-files=all")
	var kept []string
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		p := ""
		if len(line) >= 4 {
			p = line[3:]
			if i := strings.Index(p, " -> "); i >= 0 {
				p = p[i+4:]
			}
			p = filepath.ToSlash(strings.Trim(p, "\""))
		}
		skip := false
		for _, ex := range excludeRels {
			if p == ex {
				skip = true
				break
			}
		}
		if !skip {
			kept = append(kept, line)
		}
	}
	data := ""
	if len(kept) > 0 {
		data = strings.Join(kept, "\n") + "\n"
	}
	return len(kept) == 0, sha256Hex([]byte(data))
}
func excludedRels(root string, paths ...string) []string {
	var out []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(filepath.Clean(rel))
		if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || filepath.IsAbs(rel) {
			continue
		}
		out = append(out, rel)
	}
	return out
}

type treeEntry struct{ rel, line string }

func hashTree(root string, exclusions []string) (string, int) {
	var entries []treeEntry
	fileCount := 0
	must(filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if excludedTreePath(rel, exclusions) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		typ := d.Type()
		switch {
		case d.IsDir():
			entries = append(entries, treeEntry{rel, "d " + rel + "\n"})
		case typ.IsRegular():
			sum, size := hashFile(path)
			entries = append(entries, treeEntry{rel, fmt.Sprintf("f %s %d %s\n", rel, size, sum)})
			fileCount++
		case typ&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			sum := sha256.Sum256([]byte(target))
			entries = append(entries, treeEntry{rel, fmt.Sprintf("l %s %s\n", rel, hex.EncodeToString(sum[:]))})
		default:
			return fmt.Errorf("unsupported file type at %s", rel)
		}
		return nil
	}))
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })
	h := sha256.New()
	for _, e := range entries {
		_, _ = io.WriteString(h, e.line)
	}
	return hex.EncodeToString(h.Sum(nil)), fileCount
}
func excludedTreePath(rel string, exclusions []string) bool {
	for _, ex := range exclusions {
		if rel == ex || strings.HasPrefix(rel, ex+"/") {
			return true
		}
	}
	return false
}
func hashFile(path string) (string, int64) {
	info := val(os.Stat(path))
	require(info.Mode().IsRegular(), "%s is not a regular file", path)
	f := val(os.Open(path))
	defer f.Close()
	h := sha256.New()
	n := val(io.Copy(h, f))
	require(n == info.Size(), "%s changed while hashing", path)
	return hex.EncodeToString(h.Sum(nil)), n
}
func sha256Hex(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
func splitNUL(b []byte) []string {
	var out []string
	for _, p := range strings.Split(string(b), "\x00") {
		if p != "" {
			out = append(out, filepath.ToSlash(p))
		}
	}
	return out
}
func splitFields(s string) []string {
	var out []string
	isSpace := func(c byte) bool { return strings.IndexByte(" \t\n\r\v\f", c) >= 0 }
	for i := 0; i < len(s); {
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i >= len(s) {
			break
		}
		var b strings.Builder
		quote := byte(0)
		for ; i < len(s); i++ {
			c := s[i]
			if quote != 0 {
				if c == quote {
					quote = 0
				} else if c == '\\' && quote == '"' && i+1 < len(s) {
					i++
					b.WriteByte(s[i])
				} else {
					b.WriteByte(c)
				}
				continue
			}
			if isSpace(c) {
				break
			}
			if c == '"' || c == '\'' {
				quote = c
				continue
			}
			if c == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
				continue
			}
			b.WriteByte(c)
		}
		require(quote == 0, "unterminated quote in ldflags")
		out = append(out, b.String())
	}
	return out
}
func parseBaseImage(ref, platform string) BaseImageInfo {
	ref = strings.TrimSpace(ref)
	require(ref != "" && !strings.ContainsAny(ref, " \t\r\n") && strings.Count(ref, "@") == 1, "base image reference must be <name>@sha256:<digest>")
	name, digest, _ := strings.Cut(ref, "@")
	hexPart := strings.TrimPrefix(digest, "sha256:")
	require(isCleanRel(name) && !strings.Contains(name, "..") && strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._/-") == "" && strings.HasPrefix(digest, "sha256:") && len(hexPart) == 64 && isLowerHex(hexPart),
		"base image reference must be <name>@sha256:<64 lowercase hex>")
	require(platform != "" && !strings.ContainsAny(platform, " \t\r\n"), "base image platform is required")
	parts := strings.Split(platform, "/")
	require(len(parts) == 2 && parts[0] != "" && parts[1] != "", "invalid base image platform %q", platform)
	return BaseImageInfo{Reference: ref, Digest: digest, Platform: platform}
}
func validateManifestShape(m Manifest, wantState string) {
	require(m.ManifestVersion != legacyManifestVersionV1, "legacy %s is not accepted for new builds", legacyManifestVersionV1)
	require(m.ManifestVersion == manifestVersion && m.ManifestState == wantState, "manifest version or state mismatch")
	_, err := time.Parse(time.RFC3339, m.GeneratedAt)
	require(err == nil, "generated_at is not RFC3339")
	require(validProjectVersion(m.Project.Version), "manifest project version is invalid")
	require(m.RunID != "" && m.BuildID != "" && m.Project.Repository != "" && isCommit(m.Project.Commit) &&
		m.Project.WorktreeClean && isSHA(m.Project.WorktreeStatusSHA256),
		"manifest run/project identity is invalid")
	require(validateTag(m.Upstream.Tag) == nil && isCommit(m.Upstream.Commit) &&
		m.Upstream.AssembledHead == m.Upstream.Commit && isSHA(m.Upstream.LockSHA256),
		"manifest upstream identity is invalid")
	require(len(m.Patches.Files) > 0 && isSHA(m.Patches.SeriesSHA256) && isSHA(m.Patches.SeriesFileSHA256),
		"manifest patches are incomplete")
	for _, pf := range m.Patches.Files {
		require(isValidSeriesName(pf.Name) && isSHA(pf.SHA256) && pf.Size > 0, "invalid patch entry %q", pf.Name)
	}
	in := m.Inputs
	require(isCleanRel(in.BuildDir) && isSHA(in.AssembledDiffSHA256) && isSHA(in.CacheTreeSHA256) &&
		in.CacheFileCount > 0 && isSHA(in.BuildTreeSHA256) &&
		reflect.DeepEqual(in.BuildTreeExclusions, fixedExclusions),
		"manifest inputs are incomplete or exclusions changed")
	tc, bd := m.Toolchain, m.Build
	require(tc.GoVersionOutput != "" && tc.GOVERSION != "" && tc.GOOS != "" && tc.GOARCH != "" &&
		tc.CGOEnabled != "" && tc.GOTOOLCHAIN == "local", "manifest toolchain is incomplete")
	require(bd.Target == targetPackage && bd.GOOS == "linux" && bd.GOARCH == "amd64" &&
		bd.CGOEnabled == "0" && bd.GoVersion != "" && bd.GOFLAGS == "" && bd.GOWORK == "off" &&
		bd.Trimpath && !bd.Buildvcs && len(bd.LDFlags) > 0,
		"manifest build settings violate frozen rules")
	for _, lf := range bd.LDFlags {
		require(lf != "", "manifest ldflags contains an empty entry")
	}
	require(parseBaseImage(m.BaseImage.Reference, m.BaseImage.Platform) == m.BaseImage,
		"manifest base_image is invalid")
	if wantState == statePending {
		require(m.Output == nil, "pending manifest must not contain output")
		return
	}
	out := m.Output
	require(out != nil && out.Binary != "" && !strings.ContainsAny(out.Binary, "/\\") &&
		isSHA(out.SHA256) && out.Size > 0, "final manifest output is incomplete")
	_, err = time.Parse(time.RFC3339, out.BuiltAt)
	require(err == nil, "final manifest built_at is not RFC3339")
}
func sameInputs(a, b Manifest) bool {
	a.ManifestState, a.GeneratedAt, a.Output = "", "", nil
	b.ManifestState, b.GeneratedAt, b.Output = "", "", nil
	return reflect.DeepEqual(a, b)
}
func readManifest(path string) Manifest {
	data, err := os.ReadFile(path)
	require(err == nil, "read manifest %s: %v", path, err)
	checkManifestJSON(data)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		fail("parse manifest %s: %v", path, err)
	}
	require(dec.Decode(&struct{}{}) == io.EOF, "parse manifest %s: trailing data", path)
	return m
}
func writeJSONAtomic(path string, m Manifest) {
	data := val(json.MarshalIndent(m, "", "  "))
	data = append(data, '\n')
	dir := filepath.Dir(path)
	must(os.MkdirAll(dir, 0o755))
	f := val(os.CreateTemp(dir, ".buildmanifest-*.tmp"))
	tmp := f.Name()
	defer os.Remove(tmp)
	_, err := f.Write(data)
	must(err)
	must(f.Sync())
	must(f.Close())
	must(os.Chmod(tmp, 0o644))
	must(os.Rename(tmp, path))
}
func removeIfExists(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		must(err)
	}
}
func git(dir string, args ...string) []byte {
	full := append([]string{"--no-pager", "-C", dir}, args...)
	cmd := exec.Command("git", full...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		fail("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes()
}
func gitOut(dir string, args ...string) string { return strings.TrimSpace(string(git(dir, args...))) }
func runGoVersion(dir string) string {
	cmd := exec.Command("go", "version")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	s := strings.TrimSpace(string(out))
	require(err == nil && s != "", "go version: %v: %s", err, s)
	return s
}
func runGoEnv(dir string) map[string]string {
	keys := []string{"GOVERSION", "GOOS", "GOARCH", "CGO_ENABLED", "GOTOOLCHAIN", "GOFLAGS", "GOWORK", "GOAMD64"}
	cmd := exec.Command("go", append([]string{"env", "-json"}, keys...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require(err == nil, "go env: %v: %s", err, strings.TrimSpace(string(out)))
	var m map[string]string
	must(json.Unmarshal(out, &m))
	for _, k := range keys {
		_, ok := m[k]
		require(ok, "go env output missing %s", k)
	}
	return m
}
func isValidSeriesName(s string) bool {
	if s == "" || len(s) > 128 || !strings.HasSuffix(s, ".patch") || strings.HasPrefix(s, "-") ||
		strings.Contains(s, "..") || strings.ContainsAny(s, `/\*?[]{}`) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7f {
			return false
		}
	}
	return true
}
func validateTag(s string) error {
	if s == "" || len(s) > 64 || !isASCIIAlnum(s[0]) {
		return fmt.Errorf("invalid tag %q", s)
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !isASCIIAlnum(c) && !strings.ContainsRune("._+-", rune(c)) {
			return fmt.Errorf("invalid tag %q", s)
		}
	}
	return nil
}
func isASCIIAlnum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}
func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
func isSHA(s string) bool               { return len(s) == 64 && isLowerHex(s) }
func isCommit(s string) bool            { return (len(s) == 40 || len(s) == 64) && isLowerHex(s) }
func validProjectVersion(s string) bool { return len(s) <= 64 && projectVersionRe.MatchString(s) }
func readProjectVersion(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "VERSION"))
	require(err == nil, "read VERSION: %v", err)
	v := trimASCII(string(data))
	require(validProjectVersion(v), "invalid project version in VERSION: %q (want MAJOR.MINOR.PATCH)", v)
	return v
}
func isCleanRel(p string) bool {
	if p == "" || filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return false
	}
	clean := filepath.ToSlash(filepath.Clean(p))
	return clean == p && clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
}
func trimASCII(s string) string { return strings.Trim(s, " \t\r\n\v\f") }
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
