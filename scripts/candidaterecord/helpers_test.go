package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	testSource     = "https://github.com/example/repo"
	testImageRepo  = "ghcr.io/example/repo"
	defaultBinary  = "fake-binary-content"
	mediaTypeOCIM  = "application/vnd.oci.image.manifest.v1+json"
	buildRunID     = "run-build-1"
	verifyRunID    = "run-verify-2"
	publishRunID   = "run-publish-4"
	recoveryRunID1 = "run-recovery-1"
)

var (
	testImageDigest    = "sha256:" + strings.Repeat("e", 64)
	testConfigDigest   = "sha256:" + strings.Repeat("f", 64)
	testImageReference = testImageRepo + "@" + testImageDigest
)

func testSHA(s string) string { return sha256Hex([]byte(s)) }

func baseManifest() Manifest {
	commit := strings.Repeat("a", 40)
	up := strings.Repeat("b", 40)
	baseDig := "sha256:" + strings.Repeat("c", 64)
	h64 := func(c string) string { return strings.Repeat(c, 64) }
	return Manifest{
		ManifestVersion: manifestVersion,
		ManifestState:   stateFinal,
		GeneratedAt:     "2026-12-17T00:00:00Z",
		RunID:           "run-1",
		BuildID:         "run-1-1",
		Project: ProjectInfo{
			Version: "0.1.0", Repository: "example/repo", Commit: commit,
			WorktreeClean: true, WorktreeStatusSHA256: h64("d"),
		},
		Upstream: UpstreamInfo{Tag: "2026.12.2", Commit: up, LockSHA256: h64("e"), AssembledHead: up},
		Patches: PatchesInfo{
			Files:        []PatchFile{{Name: "0001-test.patch", SHA256: h64("f"), Size: 1}},
			SeriesSHA256: h64("1"), SeriesFileSHA256: h64("2"),
		},
		Inputs: InputsInfo{
			BuildDir: ".build/2026.12.2", AssembledDiffSHA256: h64("3"), CacheTreeSHA256: h64("4"),
			CacheFileCount: 1, BuildTreeSHA256: h64("5"), BuildTreeExclusions: []string{".git", "dist"},
		},
		Toolchain: ToolchainInfo{
			GoVersionOutput: "go version go1.27.5 linux/amd64", GOVERSION: "go1.27.5",
			GOOS: "linux", GOARCH: "amd64", CGOEnabled: "0", GOTOOLCHAIN: "local",
		},
		Build: BuildInfo{
			Target: "./cmd/cloudflared", GOOS: "linux", GOARCH: "amd64", CGOEnabled: "0", GOAMD64: "v1",
			GoVersion: "go1.27.5", GOFLAGS: "", GOWORK: "off", Trimpath: true, Buildvcs: false,
			LDFlags: []string{"-s", "-w"},
		},
		BaseImage: BaseImageInfo{Reference: "cloudflare/cloudflared@" + baseDig, Digest: baseDig, Platform: "linux/amd64"},
		Output: &OutputInfo{
			Binary: "cloudflared-linux-amd64", SHA256: testSHA(defaultBinary), Size: int64(len(defaultBinary)),
			BuiltAt: "2026-12-17T00:00:01Z",
		},
	}
}

func baseImageRecord(m Manifest, manifestSHA string) ImageIdentityRecord {
	return ImageIdentityRecord{
		RecordVersion: recordVersion,
		GeneratedAt:   "2026-12-17T00:00:02Z",
		RunID:         m.RunID,
		BuildID:       m.BuildID,
		Manifest:      RecordManifest{File: manifestFile, Version: manifestVersion, SHA256: manifestSHA},
		Project: RecordProject{
			Version: m.Project.Version, Repository: m.Project.Repository,
			Commit: m.Project.Commit, Source: testSource,
		},
		Upstream: RecordUpstream{Tag: m.Upstream.Tag, Commit: m.Upstream.Commit},
		BaseImage: RecordBase{
			Reference: m.BaseImage.Reference, Digest: m.BaseImage.Digest, Platform: m.BaseImage.Platform,
		},
		Binary: RecordBinary{File: m.Output.Binary, SHA256: m.Output.SHA256, Size: m.Output.Size},
		Image: RecordImage{
			Platform: "linux/amd64", Tags: []string{testImageRepo + ":test"},
			Digest: testImageDigest, Reference: testImageReference, ConfigDigest: testConfigDigest,
			MediaType: mediaTypeOCIM, Labels: expectedLabels(m, testSource, manifestSHA),
		},
	}
}

func marshalIndented(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(data, '\n')
}

func writeJSONFile(t *testing.T, path string, v any) []byte {
	t.Helper()
	data := marshalIndented(t, v)
	writeRawBytes(t, path, data)
	return data
}

func writeRawFile(t *testing.T, path, content string) {
	t.Helper()
	writeRawBytes(t, path, []byte(content))
}

func writeRawBytes(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func useClock(t *testing.T) *time.Time {
	t.Helper()
	current := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	old := nowFunc
	nowFunc = func() time.Time { return current }
	t.Cleanup(func() { nowFunc = old })
	return &current
}

func invoke(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	var out, errBuf bytes.Buffer
	err := runCLI(args, &out, &errBuf)
	return out.String(), errBuf.String(), err
}

func mustOK(t *testing.T, args ...string) string {
	t.Helper()
	out, errBuf, err := invoke(t, args...)
	if err != nil {
		t.Fatalf("command %v failed: %v (%s)", args, err, errBuf)
	}
	return out
}

func mustFail(t *testing.T, args ...string) {
	t.Helper()
	out, errBuf, err := invoke(t, args...)
	if err == nil {
		t.Fatalf("command %v unexpectedly succeeded (stdout=%q stderr=%q)", args, out, errBuf)
	}
}

func mustFailWith(t *testing.T, want string, args ...string) {
	t.Helper()
	_, _, err := invoke(t, args...)
	if err == nil {
		t.Fatalf("command %v unexpectedly succeeded", args)
	}
	if want != "" && !strings.Contains(err.Error(), want) {
		t.Fatalf("command %v error=%q, want substring %q", args, err, want)
	}
}

type fixture struct {
	dir, manifest, manifestSHA, binary, imageRecord string
	m                                               Manifest
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	m := baseManifest()
	f := &fixture{
		dir: dir, m: m,
		manifest:    filepath.Join(dir, manifestFile),
		binary:      filepath.Join(dir, m.Output.Binary),
		imageRecord: filepath.Join(dir, "image-identity.json"),
	}
	data := writeJSONFile(t, f.manifest, m)
	f.manifestSHA = sha256Hex(data)
	writeRawFile(t, f.binary, defaultBinary)
	writeJSONFile(t, f.imageRecord, baseImageRecord(m, f.manifestSHA))
	return f
}

func (f *fixture) assetArgs() []string {
	return []string{"-manifest", f.manifest, "-manifest-sha256", f.manifestSHA, "-binary", f.binary, "-image-identity", f.imageRecord}
}

func (f *fixture) createArgs(out, candidateVersion, runID string) []string {
	return f.createArgsWithSummary(out, candidateVersion, runID, "tests passed")
}

func (f *fixture) createArgsWithSummary(out, candidateVersion, runID, summary string) []string {
	args := []string{"create"}
	args = append(args, f.assetArgs()...)
	return append(args,
		"-candidate-version", candidateVersion,
		"-run-id", runID,
		"-verification-summary", summary,
		"-out", out,
	)
}

func (f *fixture) createRecord(t *testing.T, out string) {
	t.Helper()
	mustOK(t, f.createArgs(out, "0.1.0-rc.1", buildRunID)...)
}

func (f *fixture) createVersion(t *testing.T, out, candidateVersion string) {
	t.Helper()
	mustOK(t, f.createArgs(out, candidateVersion, buildRunID)...)
}

func (f *fixture) verifyArgs(record string, extra ...string) []string {
	args := []string{"verify", "-record", record}
	args = append(args, f.assetArgs()...)
	return append(args, extra...)
}

func (f *fixture) verifyRecordOnly(t *testing.T, record string, extra ...string) string {
	t.Helper()
	args := []string{"verify", "-record", record}
	args = append(args, extra...)
	return mustOK(t, args...)
}

func (f *fixture) verifyFull(t *testing.T, record string, extra ...string) string {
	t.Helper()
	return mustOK(t, f.verifyArgs(record, extra...)...)
}

func loadRecord(t *testing.T, path string) CandidateRecordV2 {
	t.Helper()
	rec, _, err := readCandidateRecordV2(path)
	if err != nil {
		t.Fatalf("read candidate record %s: %v", path, err)
	}
	return rec
}

func writeRecord(t *testing.T, path string, rec CandidateRecordV2) {
	t.Helper()
	data, err := marshalCandidateRecordV2(rec)
	if err != nil {
		t.Fatal(err)
	}
	writeRawBytes(t, path, data)
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
