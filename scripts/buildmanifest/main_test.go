package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func gitInit(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("git", "init", "-q", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
}
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v: %s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
func commitAll(t *testing.T, dir, msg string) {
	t.Helper()
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-qm", msg)
}
func shaHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
func setBuildEnv(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"GOOS": "linux", "GOARCH": "amd64", "CGO_ENABLED": "0",
		"GOTOOLCHAIN": "local", "GOFLAGS": "", "GOWORK": "off", "GOAMD64": "v1",
	} {
		t.Setenv(k, v)
	}
}

type fixture struct {
	root, buildDir, head, pending, out, binary string
	baseImage, ldflags                         string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	setBuildEnv(t)
	root := t.TempDir()
	bd := filepath.Join(root, ".build", "2026.12.0")
	writeFile(t, filepath.Join(bd, "proxy", "proxy.go"), "base\n")
	writeFile(t, filepath.Join(bd, "other.go"), "other\n")
	gitInit(t, bd)
	runGit(t, bd, "config", "user.email", "t@example.com")
	runGit(t, bd, "config", "user.name", "t")
	commitAll(t, bd, "upstream")
	head := runGit(t, bd, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(bd, "proxy", "proxy.go"), "patched\n")
	writeFile(t, filepath.Join(bd, "cache", "a.go"), "package cache\n")
	writeFile(t, filepath.Join(root, ".gitignore"), ".build/\n/dist/\n")
	writeFile(t, filepath.Join(root, "VERSION"), "0.1.0\n")
	writeFile(t, filepath.Join(root, "upstream.lock"),
		"upstream_tag: 2026.12.0\nupstream_commit: "+head+"\ngo_version: 1.27.4\n")
	writeFile(t, filepath.Join(root, "patches", "series"), "# test\n0001-test.patch\n")
	writeFile(t, filepath.Join(root, "patches", "0001-test.patch"),
		"diff --git a/proxy/proxy.go b/proxy/proxy.go\n--- a/proxy/proxy.go\n+++ b/proxy/proxy.go\n")
	gitInit(t, root)
	runGit(t, root, "config", "user.email", "t@example.com")
	runGit(t, root, "config", "user.name", "t")
	commitAll(t, root, "init")
	f := &fixture{
		root: root, buildDir: bd, head: head,
		pending:   filepath.Join(t.TempDir(), "build-input.pending.json"),
		out:       filepath.Join(root, "build-manifest.json"),
		binary:    filepath.Join(root, "dist", "cloudflared-linux-amd64"),
		baseImage: "cloudflare/cloudflared@sha256:" + strings.Repeat("a", 64),
	}
	f.ldflags = `-s -w -X main.Version=2026.12.0 -X "main.BuildTime=2026-12-16-12:00 UTC cf.abc cache.test.def"` +
		` -X github.com/cloudflare/cloudflared/cache.buildVersion=2026.12.0` +
		` -X github.com/cloudflare/cloudflared/cache.buildRevision=` + head
	return f
}
func (f *fixture) args(cmd string, extra ...string) []string {
	args := []string{cmd,
		"-root", f.root, "-build-dir", ".build/2026.12.0",
		"-pending", f.pending, "-out", f.out,
		"-repository", "example/repo", "-run-id", "run1", "-build-id", "run1-1",
		"-upstream-tag", "2026.12.0", "-upstream-commit", f.head,
		"-base-image", f.baseImage, "-base-platform", "linux/amd64",
		"-ldflags", f.ldflags, "-expect-go-version", runtime.Version(),
	}
	if cmd != "write" {
		args = append(args, "-binary", f.binary)
	}
	return append(args, extra...)
}
func (f *fixture) invoke(cmd string, extra ...string) (int, string) {
	var buf bytes.Buffer
	code := run(f.args(cmd, extra...), &buf)
	return code, buf.String()
}
func (f *fixture) mustOK(t *testing.T, cmd string, extra ...string) {
	t.Helper()
	if code, msg := f.invoke(cmd, extra...); code != 0 {
		t.Fatalf("%s failed: %s", cmd, msg)
	}
}
func (f *fixture) mustFail(t *testing.T, cmd, want string, extra ...string) {
	t.Helper()
	code, msg := f.invoke(cmd, extra...)
	if code == 0 {
		t.Fatalf("%s unexpectedly succeeded", cmd)
	}
	if want != "" && !strings.Contains(msg, want) {
		t.Fatalf("%s error = %q, want substring %q", cmd, msg, want)
	}
}
func (f *fixture) makeBinary(t *testing.T, content string) {
	t.Helper()
	writeFile(t, f.binary, content)
}
func writeManifest(t *testing.T, path string, m Manifest) {
	t.Helper()
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
func TestManifestLifecycleAndFields(t *testing.T) {
	f := newFixture(t)
	f.mustOK(t, "write")
	pending := readManifest(f.pending)
	if pending.ManifestState != statePending || pending.Output != nil {
		t.Fatalf("pending state/output = %q/%v", pending.ManifestState, pending.Output)
	}
	if pending.ManifestVersion != manifestVersion {
		t.Fatalf("manifest_version = %q", pending.ManifestVersion)
	}
	if pending.RunID != "run1" || pending.BuildID != "run1-1" || pending.Project.Repository != "example/repo" {
		t.Fatalf("run/build/repo = %+v", pending)
	}
	if pending.Project.Version != "0.1.0" {
		t.Fatalf("project version = %q, want 0.1.0", pending.Project.Version)
	}
	rootHead := runGit(t, f.root, "rev-parse", "HEAD")
	if pending.Project.Commit != rootHead || !pending.Project.WorktreeClean {
		t.Fatalf("project = %+v, want head %s clean", pending.Project, rootHead)
	}
	if pending.Project.WorktreeStatusSHA256 != shaHex("") {
		t.Fatalf("clean status hash = %s, want sha256(empty)", pending.Project.WorktreeStatusSHA256)
	}
	lockData, _ := os.ReadFile(filepath.Join(f.root, "upstream.lock"))
	if pending.Upstream.Tag != "2026.12.0" || pending.Upstream.Commit != f.head ||
		pending.Upstream.AssembledHead != f.head || pending.Upstream.LockSHA256 != shaHex(string(lockData)) {
		t.Fatalf("upstream = %+v", pending.Upstream)
	}
	patchData, _ := os.ReadFile(filepath.Join(f.root, "patches", "0001-test.patch"))
	patchSum := shaHex(string(patchData))
	if len(pending.Patches.Files) != 1 {
		t.Fatalf("patch files = %+v", pending.Patches.Files)
	}
	pf := pending.Patches.Files[0]
	if pf.Name != "0001-test.patch" || pf.SHA256 != patchSum || pf.Size != int64(len(patchData)) {
		t.Fatalf("patch file = %+v, want sum %s size %d", pf, patchSum, len(patchData))
	}
	if want := shaHex(patchSum + "  0001-test.patch\n"); pending.Patches.SeriesSHA256 != want {
		t.Fatalf("series_sha256 = %s, want %s", pending.Patches.SeriesSHA256, want)
	}
	seriesData, _ := os.ReadFile(filepath.Join(f.root, "patches", "series"))
	if pending.Patches.SeriesFileSHA256 != shaHex(string(seriesData)) {
		t.Fatalf("series_file_sha256 mismatch")
	}
	in := pending.Inputs
	if in.BuildDir != ".build/2026.12.0" || in.CacheFileCount != 1 ||
		!isSHA(in.AssembledDiffSHA256) || !isSHA(in.CacheTreeSHA256) || !isSHA(in.BuildTreeSHA256) {
		t.Fatalf("inputs = %+v", in)
	}
	if len(in.BuildTreeExclusions) != 2 || in.BuildTreeExclusions[0] != ".git" || in.BuildTreeExclusions[1] != "dist" {
		t.Fatalf("exclusions = %v", in.BuildTreeExclusions)
	}
	tc := pending.Toolchain
	if tc.GOVERSION != runtime.Version() || !strings.Contains(tc.GoVersionOutput, runtime.Version()) ||
		tc.GOOS != "linux" || tc.GOARCH != "amd64" || tc.CGOEnabled != "0" || tc.GOTOOLCHAIN != "local" {
		t.Fatalf("toolchain = %+v", tc)
	}
	bd := pending.Build
	if bd.Target != "./cmd/cloudflared" || bd.GOOS != "linux" || bd.GOARCH != "amd64" ||
		bd.CGOEnabled != "0" || bd.GOAMD64 != "v1" || bd.GoVersion != runtime.Version() ||
		bd.GOFLAGS != "" || bd.GOWORK != "off" || !bd.Trimpath || bd.Buildvcs {
		t.Fatalf("build = %+v", bd)
	}
	if len(bd.LDFlags) != 10 {
		t.Fatalf("ldflags tokens = %q (len %d)", bd.LDFlags, len(bd.LDFlags))
	}
	foundBuildTime := false
	for _, tok := range bd.LDFlags {
		if tok == "main.BuildTime=2026-12-16-12:00 UTC cf.abc cache.test.def" {
			foundBuildTime = true
		}
	}
	if !foundBuildTime {
		t.Fatalf("quoted BuildTime token missing: %q", bd.LDFlags)
	}
	wantDigest := "sha256:" + strings.Repeat("a", 64)
	if pending.BaseImage.Reference != f.baseImage || pending.BaseImage.Digest != wantDigest ||
		pending.BaseImage.Platform != "linux/amd64" {
		t.Fatalf("base_image = %+v", pending.BaseImage)
	}

	f.makeBinary(t, "binary-bytes")
	f.mustOK(t, "finalize")
	if _, err := os.Stat(f.pending); !os.IsNotExist(err) {
		t.Fatalf("pending manifest still exists after finalize")
	}
	final := readManifest(f.out)
	if final.ManifestState != stateFinal || final.Output == nil {
		t.Fatalf("final state/output = %q/%v", final.ManifestState, final.Output)
	}
	wantSum := shaHex("binary-bytes")
	if final.Output.Binary != "cloudflared-linux-amd64" || final.Output.SHA256 != wantSum ||
		final.Output.Size != int64(len("binary-bytes")) {
		t.Fatalf("output = %+v", final.Output)
	}
	if _, err := os.Stat(f.out); err != nil {
		t.Fatalf("final manifest missing: %v", err)
	}
	f.mustOK(t, "verify")
	raw, _ := os.ReadFile(f.out)
	if !strings.Contains(string(raw), `"manifest_version": "`+manifestVersion+`"`) ||
		!strings.Contains(string(raw), `"manifest_state": "final"`) ||
		!strings.Contains(string(raw), `"version": "0.1.0"`) {
		t.Fatalf("final json missing schema/state/version fields")
	}
}
func TestUpstreamLockIsMaintenanceBaselineOnly(t *testing.T) {
	f := newFixture(t)
	staleLock := "upstream_tag: 2026.3.0\nupstream_commit: " + strings.Repeat("c", 40) + "\ngo_version: 1.0.0\n"
	writeFile(t, filepath.Join(f.root, "upstream.lock"), staleLock)
	commitAll(t, f.root, "stale maintenance lock")
	f.mustOK(t, "write")
	pending := readManifest(f.pending)
	if pending.Upstream.Tag != "2026.12.0" || pending.Upstream.Commit != f.head ||
		pending.Upstream.AssembledHead != f.head || pending.Upstream.LockSHA256 != shaHex(staleLock) {
		t.Fatalf("upstream snapshot came from lock or was misreported: %+v", pending.Upstream)
	}
}
func TestProjectVersionValidation(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"missing", "", "read VERSION"},
		{"empty", "\n", "invalid project version"},
		{"short", "0.1\n", "invalid project version"},
		{"leading-zero", "01.0.0\n", "invalid project version"},
		{"prefix-v", "v0.1.0\n", "invalid project version"},
		{"suffix", "0.1.0-rc.1\n", "invalid project version"},
		{"trailing-dot", "0.1.\n", "invalid project version"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			versionPath := filepath.Join(f.root, "VERSION")
			if tc.content == "" {
				if err := os.Remove(versionPath); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFile(t, versionPath, tc.content)
			}
			commitAll(t, f.root, "version test")
			f.mustFail(t, "write", tc.want)
		})
	}
}

func TestLegacyManifestV1Rejected(t *testing.T) {
	f := newFixture(t)
	f.mustOK(t, "write")
	f.makeBinary(t, "binary-bytes")
	f.mustOK(t, "finalize")
	m := readManifest(f.out)
	m.ManifestVersion = legacyManifestVersionV1
	writeManifest(t, f.out, m)
	f.mustFail(t, "verify", "legacy build-input-manifest-v1 is not accepted")
}

func TestWriteRemovesStaleFinalOnFailure(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.out, `{"stale":true}`)
	writeFile(t, filepath.Join(f.root, "junk.txt"), "dirty\n")
	f.mustFail(t, "write", "not clean")
	if _, err := os.Stat(f.out); !os.IsNotExist(err) {
		t.Fatalf("stale final manifest survived failed write")
	}
}
func TestWriteSeriesValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		prep func(t *testing.T, f *fixture)
		want string
	}{
		{"missing-series", func(t *testing.T, f *fixture) {
			if err := os.Remove(filepath.Join(f.root, "patches", "series")); err != nil {
				t.Fatal(err)
			}
		}, "patches/series"},
		{"empty-series", func(t *testing.T, f *fixture) {
			writeFile(t, filepath.Join(f.root, "patches", "series"), "# only comment\n\n")
		}, "no entries"},
		{"missing-patch-file", func(t *testing.T, f *fixture) {
			writeFile(t, filepath.Join(f.root, "patches", "series"), "0001-test.patch\n0002-missing.patch\n")
		}, "0002-missing.patch"},
		{"unlisted-patch", func(t *testing.T, f *fixture) {
			writeFile(t, filepath.Join(f.root, "patches", "extra.patch"), "diff --git a/x b/x\n")
		}, "not listed"},
		{"malformed-patch", func(t *testing.T, f *fixture) {
			writeFile(t, filepath.Join(f.root, "patches", "0001-test.patch"), "not a diff\n")
		}, "no diff --git"},
	}
	for _, entry := range []string{"*.patch", "/abs.patch", "../x.patch", "0001-test.txt", "-bad.patch", "bad name.patch", "a\tb.patch"} {
		entry := entry
		cases = append(cases, struct {
			name string
			prep func(t *testing.T, f *fixture)
			want string
		}{"invalid-" + strings.ReplaceAll(entry, "\t", "TAB"), func(t *testing.T, f *fixture) {
			writeFile(t, filepath.Join(f.root, "patches", "series"), entry+"\n")
		}, "patches/series"})
	}
	cases = append(cases, struct {
		name string
		prep func(t *testing.T, f *fixture)
		want string
	}{"duplicate-entry", func(t *testing.T, f *fixture) {
		writeFile(t, filepath.Join(f.root, "patches", "series"), "0001-test.patch\n0001-test.patch\n")
	}, "duplicate"})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			tc.prep(t, f)
			commitAll(t, f.root, "series test")
			f.mustFail(t, "write", tc.want)
		})
	}
}
func TestAssembledTreeValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		prep func(t *testing.T, f *fixture)
		want string
	}{
		{"tracked-extra-change", func(t *testing.T, f *fixture) {
			writeFile(t, filepath.Join(f.buildDir, "other.go"), "changed\n")
		}, "outside patch boundary"},
		{"missing-patch-change", func(t *testing.T, f *fixture) {
			runGit(t, f.buildDir, "checkout", "--", "proxy/proxy.go")
		}, "expected patch path not present"},
		{"untracked-outside-cache", func(t *testing.T, f *fixture) {
			writeFile(t, filepath.Join(f.buildDir, "extra.txt"), "x\n")
		}, "unexpected untracked"},
		{"untracked-dist", func(t *testing.T, f *fixture) {
			writeFile(t, filepath.Join(f.buildDir, "dist", "x"), "x\n")
		}, "unexpected untracked"},
		{"head-mismatch", func(t *testing.T, f *fixture) {
			runGit(t, f.buildDir, "commit", "--allow-empty", "-qm", "next")
		}, "assembled HEAD"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			tc.prep(t, f)
			f.mustFail(t, "write", tc.want)
		})
	}
}
func TestFinalizeInputChangeAndFailureCleanup(t *testing.T) {
	t.Run("inputs-change", func(t *testing.T) {
		f := newFixture(t)
		f.mustOK(t, "write")
		writeFile(t, filepath.Join(f.buildDir, "cache", "a.go"), "package cache // changed\n")
		f.makeBinary(t, "binary-bytes")
		f.mustFail(t, "finalize", "changed since write")
		if _, err := os.Stat(f.out); !os.IsNotExist(err) {
			t.Fatalf("final manifest written after changed inputs")
		}
	})
	t.Run("missing-binary-removes-old-final", func(t *testing.T) {
		f := newFixture(t)
		f.mustOK(t, "write")
		writeFile(t, f.out, `{"stale":true}`)
		f.mustFail(t, "finalize", "")
		if _, err := os.Stat(f.out); !os.IsNotExist(err) {
			t.Fatalf("old final manifest survived failed finalize")
		}
	})
	t.Run("empty-binary", func(t *testing.T) {
		f := newFixture(t)
		f.mustOK(t, "write")
		f.makeBinary(t, "")
		f.mustFail(t, "finalize", "empty")
		if _, err := os.Stat(f.out); !os.IsNotExist(err) {
			t.Fatalf("final manifest written for empty binary")
		}
	})
}
func TestVerifyRejectsPendingAndTampering(t *testing.T) {
	f := newFixture(t)
	f.mustOK(t, "write")
	pending := readManifest(f.pending)
	_ = os.Remove(f.pending)
	writeManifest(t, f.out, pending)
	f.mustFail(t, "verify", "final manifest state")
	_ = os.Remove(f.out)

	f.mustOK(t, "write")
	f.makeBinary(t, "binary-bytes")
	f.mustOK(t, "finalize")
	f.mustOK(t, "verify")
	original := readManifest(f.out)
	restore := func() { writeManifest(t, f.out, original) }

	mutations := []struct {
		name string
		want string
		mut  func(m *Manifest)
	}{
		{"pending-state", "final manifest state", func(m *Manifest) { m.ManifestState = statePending }},
		{"exclusions-changed", "exclusions", func(m *Manifest) {
			m.Inputs.BuildTreeExclusions = []string{".git"}
		}},
		{"build-tree-hash", "inputs do not match", func(m *Manifest) {
			m.Inputs.BuildTreeSHA256 = strings.Repeat("0", 64)
		}},
		{"run-id-changed", "inputs do not match", func(m *Manifest) { m.RunID = "other" }},
		{"project-version-changed", "inputs do not match", func(m *Manifest) { m.Project.Version = "0.2.0" }},
		{"project-version-invalid", "project version is invalid", func(m *Manifest) { m.Project.Version = "0.1" }},
		{"legacy-v1", "legacy build-input-manifest-v1 is not accepted", func(m *Manifest) { m.ManifestVersion = legacyManifestVersionV1 }},
		{"output-sha", "binary does not match", func(m *Manifest) {
			m.Output.SHA256 = strings.Repeat("0", 64)
		}},
		{"base-image", "inputs do not match", func(m *Manifest) {
			m.BaseImage.Reference = "cloudflare/cloudflared@sha256:" + strings.Repeat("b", 64)
			m.BaseImage.Digest = "sha256:" + strings.Repeat("b", 64)
		}},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(restore)
			m := original
			tc.mut(&m)
			writeManifest(t, f.out, m)
			f.mustFail(t, "verify", tc.want)
		})
	}
	t.Run("unknown-field", func(t *testing.T) {
		t.Cleanup(restore)
		raw, _ := os.ReadFile(f.out)
		raw = bytes.Replace(raw, []byte(`"manifest_state"`), []byte(`"unknown_field": 1, "manifest_state"`), 1)
		writeFile(t, f.out, string(raw))
		f.mustFail(t, "verify", "parse manifest")
	})
	t.Run("flag-mismatch", func(t *testing.T) {
		f.mustFail(t, "verify", "inputs do not match", "-run-id", "other-run")
		f.mustFail(t, "verify", "inputs do not match", "-base-image", "cloudflare/cloudflared@sha256:"+strings.Repeat("b", 64))
	})
	t.Run("binary-modified", func(t *testing.T) {
		f.makeBinary(t, "binary-other")
		f.mustFail(t, "verify", "binary does not match")
		f.makeBinary(t, "binary-bytes")
	})
	t.Run("dirty-worktree", func(t *testing.T) {
		writeFile(t, filepath.Join(f.root, "junk.txt"), "dirty\n")
		f.mustFail(t, "verify", "not clean")
		_ = os.Remove(filepath.Join(f.root, "junk.txt"))
	})
	t.Run("missing-final", func(t *testing.T) {
		_ = os.Remove(f.out)
		f.mustFail(t, "verify", "read manifest")
		restore()
	})
}
func TestManifestJSONKeysMatchSchema(t *testing.T) {
	keys := map[string]bool{}
	var walk func(reflect.Type)
	walk = func(t reflect.Type) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if tag := strings.Split(f.Tag.Get("json"), ",")[0]; tag != "" && tag != "-" {
				keys[tag] = true
				walk(f.Type)
			}
		}
	}
	walk(reflect.TypeOf(Manifest{}))
	if !reflect.DeepEqual(keys, manifestJSONKeys) {
		t.Fatalf("manifestJSONKeys drift: got %v want %v", manifestJSONKeys, keys)
	}
}
func TestStrictManifestJSONRejected(t *testing.T) {
	f := newFixture(t)
	f.mustOK(t, "write")
	raw, err := os.ReadFile(f.pending)
	if err != nil {
		t.Fatal(err)
	}
	if err := guard(func() { checkManifestJSON(raw) }); err != nil {
		t.Fatalf("write produced invalid strict manifest JSON: %v", err)
	}
	cases := []struct {
		name, want string
		mutate     func(string) string
	}{
		{"duplicate-top", "duplicate JSON key", func(s string) string {
			return strings.Replace(s, `"manifest_version": "build-input-manifest-v2",`, `"manifest_version": "build-input-manifest-v2",`+"\n  "+`"manifest_version": "build-input-manifest-v2",`, 1)
		}},
		{"duplicate-nested", "duplicate JSON key", func(s string) string {
			return strings.Replace(s, `"version": "0.1.0",`, `"version": "0.1.0",`+"\n    "+`"version": "0.1.0",`, 1)
		}},
		{"case-alias", "non-canonical or unknown JSON field", func(s string) string {
			return strings.Replace(s, `"manifest_state"`, `"Manifest_State"`, 1)
		}},
		{"unknown-field", "non-canonical or unknown JSON field", func(s string) string {
			return strings.Replace(s, `"manifest_state"`, `"unknown_field": 1, "manifest_state"`, 1)
		}},
		{"trailing-data", "trailing data", func(s string) string { return s + "{}\n" }},
	}
	for _, target := range []struct{ name, command, field string }{
		{"finalize-pending", "finalize", "pending"},
		{"verify-final", "verify", "out"},
	} {
		for _, tc := range cases {
			t.Run(target.name+"/"+tc.name, func(t *testing.T) {
				f := newFixture(t)
				f.mustOK(t, "write")
				f.makeBinary(t, "binary-bytes")
				if target.field == "out" {
					f.mustOK(t, "finalize")
				}
				path := f.pending
				if target.field == "out" {
					path = f.out
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				tampered := tc.mutate(string(data))
				if tampered == string(data) {
					t.Fatalf("mutation %s did not change manifest", tc.name)
				}
				writeFile(t, path, tampered)
				f.mustFail(t, target.command, tc.want)
			})
		}
	}
}
func TestVerifyRejectsResidualPending(t *testing.T) {
	f := newFixture(t)
	f.mustOK(t, "write")
	pending := readManifest(f.pending)
	f.makeBinary(t, "binary-bytes")
	f.mustOK(t, "finalize")
	f.mustOK(t, "verify")
	writeManifest(t, f.pending, pending)
	f.mustFail(t, "verify", "pending manifest must not exist")
}
func TestVerifyRejectsDanglingPendingSymlink(t *testing.T) {
	f := newFixture(t)
	f.mustOK(t, "write")
	f.makeBinary(t, "binary-bytes")
	f.mustOK(t, "finalize")
	if err := os.Symlink(filepath.Join(f.root, "missing-target"), f.pending); err != nil {
		t.Fatal(err)
	}
	f.mustFail(t, "verify", "pending manifest must not exist")
}
func TestAssembleRejectsUnsafeTags(t *testing.T) {
	root := runGit(t, ".", "rev-parse", "--show-toplevel")
	data, err := os.ReadFile(filepath.Join(root, "scripts", "assemble.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range []string{"../../outside", "a/b", "..", ".", "-bad", "bad tag", "a:b"} {
		tmp := t.TempDir()
		writeFile(t, filepath.Join(tmp, "scripts", "assemble.sh"), string(data))
		writeFile(t, filepath.Join(tmp, "upstream.lock"), "upstream_tag: 2026.12.0\nupstream_commit: 0000000000000000000000000000000000000000\n")
		cmd := exec.Command("sh", filepath.Join(tmp, "scripts", "assemble.sh"), tag)
		cmd.Env = append(os.Environ(), "UPSTREAM_LOCAL="+filepath.Join(tmp, "none"), "UPSTREAM_REPO="+filepath.Join(tmp, "none"))
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "invalid upstream tag") {
			t.Fatalf("tag %q: err=%v out=%s", tag, err, out)
		}
	}
}
func TestAssembleRejectsUnsafeBuildRoot(t *testing.T) {
	root := runGit(t, ".", "rev-parse", "--show-toplevel")
	data, err := os.ReadFile(filepath.Join(root, "scripts", "assemble.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		prep       func(t *testing.T, tmp string)
	}{
		{"symlink", "symlinked build root", func(t *testing.T, tmp string) {
			outside := t.TempDir()
			writeFile(t, filepath.Join(outside, "marker"), "keep\n")
			if err := os.Symlink(outside, filepath.Join(tmp, ".build")); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				entries, err := os.ReadDir(outside)
				if err != nil || len(entries) != 1 || entries[0].Name() != "marker" {
					t.Errorf("outside directory was modified: entries=%v err=%v", entries, err)
				}
			})
		}},
		{"not-directory", "build root is not a directory", func(t *testing.T, tmp string) {
			writeFile(t, filepath.Join(tmp, ".build"), "not a dir\n")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			writeFile(t, filepath.Join(tmp, "scripts", "assemble.sh"), string(data))
			writeFile(t, filepath.Join(tmp, "upstream.lock"), "upstream_tag: 2026.12.0\nupstream_commit: 0000000000000000000000000000000000000000\n")
			tc.prep(t, tmp)
			cmd := exec.Command("sh", filepath.Join(tmp, "scripts", "assemble.sh"), "2026.12.0")
			cmd.Env = append(os.Environ(), "UPSTREAM_LOCAL="+filepath.Join(tmp, "none"), "UPSTREAM_REPO="+filepath.Join(tmp, "none"),
				"EXPECTED_UPSTREAM_COMMIT="+strings.Repeat("0", 40))
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), tc.want) {
				t.Fatalf("err=%v out=%s want %q", err, out, tc.want)
			}
		})
	}
}
func TestArgumentAndEnvironmentValidation(t *testing.T) {
	f := newFixture(t)
	flagCases := []struct {
		name string
		want string
		args []string
	}{
		{"no-trimpath", "formal build requires", []string{"-trimpath=false"}},
		{"buildvcs-true", "formal build requires", []string{"-buildvcs=true"}},
		{"bad-target", "formal build requires", []string{"-target", "./other"}},
		{"empty-repository", "required", []string{"-repository", ""}},
		{"empty-run-id", "required", []string{"-run-id", ""}},
		{"empty-ldflags", "ldflags", []string{"-ldflags", ""}},
		{"unterminated-quote", "unterminated quote", []string{"-ldflags", `-s "main.Version=1`}},
		{"abs-build-dir", "invalid -build-dir", []string{"-build-dir", "/tmp/x"}},
		{"parent-build-dir", "invalid -build-dir", []string{"-build-dir", "../x"}},
		{"base-no-digest", "base image reference", []string{"-base-image", "cloudflare/cloudflared"}},
		{"base-tagged-digest", "base image reference", []string{"-base-image", "cloudflare/cloudflared:2026.12.0@sha256:" + strings.Repeat("a", 64)}},
		{"base-upper-hex", "base image reference", []string{"-base-image", "cloudflare/cloudflared@sha256:" + strings.Repeat("A", 64)}},
		{"base-short-hex", "base image reference", []string{"-base-image", "cloudflare/cloudflared@sha256:" + strings.Repeat("a", 63)}},
		{"base-platform-mismatch", "does not match build platform", []string{"-base-platform", "linux/arm64"}},
		{"empty-upstream-tag", "upstream tag is required", []string{"-upstream-tag", ""}},
		{"empty-upstream-commit", "upstream commit is required", []string{"-upstream-commit", ""}},
		{"empty-expect-go-version", "-expect-go-version is required", []string{"-expect-go-version", ""}},
		{"bad-upstream-tag", "invalid upstream tag", []string{"-upstream-tag", "bad tag"}},
		{"bad-upstream-commit", "upstream commit", []string{"-upstream-commit", strings.Repeat("A", 40)}},
		{"wrong-go-version", "does not match expected", []string{"-expect-go-version", "go0.0.0"}},
	}
	for _, tc := range flagCases {
		t.Run(tc.name, func(t *testing.T) { f.mustFail(t, "write", tc.want, tc.args...) })
	}
	envCases := []struct{ key, value, want string }{
		{"GOOS", "darwin", "GOOS"},
		{"GOARCH", "arm64", "GOARCH"},
		{"CGO_ENABLED", "1", "CGO_ENABLED"},
		{"GOTOOLCHAIN", "auto", "GOTOOLCHAIN"},
		{"GOFLAGS", "-mod=vendor", "GOFLAGS"},
		{"GOWORK", "/tmp/go.work", "GOWORK"},
	}
	for _, tc := range envCases {
		t.Run("env-"+tc.key, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			f.mustFail(t, "write", tc.want)
		})
	}
}
func TestTreeHashAndExclusions(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.txt"), "one\n")
	writeFile(t, filepath.Join(dir, "sub", "b.txt"), "two\n")
	if err := os.Symlink("a.txt", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	h1, count1 := hashTree(dir, nil)
	if count1 != 2 {
		t.Fatalf("file count = %d, want 2", count1)
	}
	h2, _ := hashTree(dir, nil)
	if h1 != h2 {
		t.Fatalf("tree hash is not deterministic: %s != %s", h1, h2)
	}
	writeFile(t, filepath.Join(dir, "a.txt"), "one-changed\n")
	h3, _ := hashTree(dir, nil)
	if h3 == h1 {
		t.Fatalf("content change did not change tree hash")
	}
	writeFile(t, filepath.Join(dir, "new.txt"), "new\n")
	h4, _ := hashTree(dir, nil)
	if h4 == h3 {
		t.Fatalf("file addition did not change tree hash")
	}
	_ = os.Remove(filepath.Join(dir, "new.txt"))
	if h5, _ := hashTree(dir, nil); h5 != h3 {
		t.Fatalf("restoring tree did not restore hash")
	}
	_ = os.Remove(filepath.Join(dir, "link"))
	if err := os.Symlink("sub/b.txt", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if h6, _ := hashTree(dir, nil); h6 == h3 {
		t.Fatalf("symlink target change did not change tree hash")
	}
	exDir := t.TempDir()
	writeFile(t, filepath.Join(exDir, ".git"), "gitdir: x\n")
	writeFile(t, filepath.Join(exDir, "dist", "out"), "artifact\n")
	writeFile(t, filepath.Join(exDir, "src", "a.go"), "package a\n")
	eh1, _ := hashTree(exDir, fixedExclusions)
	writeFile(t, filepath.Join(exDir, ".git"), "gitdir: changed\n")
	writeFile(t, filepath.Join(exDir, "dist", "out"), "changed\n")
	writeFile(t, filepath.Join(exDir, "dist", "extra"), "extra\n")
	if eh2, _ := hashTree(exDir, fixedExclusions); eh2 != eh1 {
		t.Fatalf("excluded .git/dist changes affected build_tree hash")
	}
	writeFile(t, filepath.Join(exDir, "src", "b.go"), "package b\n")
	eh3, _ := hashTree(exDir, fixedExclusions)
	if eh3 == eh1 {
		t.Fatalf("source change did not affect build_tree hash")
	}
	writeFile(t, filepath.Join(exDir, "src", "dist", "nested"), "nested\n")
	if eh4, _ := hashTree(exDir, fixedExclusions); eh4 == eh3 {
		t.Fatalf("nested dist/ must not be excluded")
	}
	fifoDir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(fifoDir, "pipe"), 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	if err := guard(func() { hashTree(fifoDir, nil) }); err == nil || !strings.Contains(err.Error(), "unsupported file type") {
		t.Fatalf("special file error = %v", err)
	}
}
func TestPatchPathsAndSplitFields(t *testing.T) {
	paths := patchPaths([]byte("diff --git a/a.go b/a.go\nsome hunk\n"))
	if len(paths) != 1 || paths[0] != "a.go" {
		t.Fatalf("patchPaths = %q", paths)
	}
	if err := guard(func() { patchPaths([]byte("text only\n")) }); err == nil {
		t.Fatalf("patchPaths without header should fail")
	}
	if err := guard(func() {
		patchPaths([]byte("diff --git a/a.go b/b.go\n"))
	}); err == nil {
		t.Fatalf("rename patch should fail")
	}
	got := splitFields(`-s -w -X main.Version=1 -X "main.BuildTime=2026 UTC x" -X 'q v'`)
	want := []string{"-s", "-w", "-X", "main.Version=1", "-X", "main.BuildTime=2026 UTC x", "-X", "q v"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("splitFields = %q, want %q", got, want)
	}
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatalf("unterminated quote did not fail")
			}
		}()
		splitFields(`-s "unterminated`)
	}()
	base := parseBaseImage("repo@sha256:"+strings.Repeat("a", 64), "linux/amd64")
	if base.Digest != "sha256:"+strings.Repeat("a", 64) || base.Platform != "linux/amd64" {
		t.Fatalf("parseBaseImage = %+v", base)
	}
	if err := guard(func() { parseBaseImage("repo@sha256:XYZ", "linux/amd64") }); err == nil {
		t.Fatalf("bad digest should fail")
	}
}
