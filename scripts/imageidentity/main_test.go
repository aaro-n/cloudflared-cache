package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const testSource = "https://github.com/example/repo"

// realBuildxRawManifest is byte-for-byte output captured from:
//
//	docker buildx imagetools inspect --raw \
//	  cloudflare/cloudflared@sha256:a6be94f4f1c8099e26560097c16155037e23764ac60c1bfb1274a1bf3a01a096
//
// Docker client 26.1.5+dfsg1, buildx 0.13.1+ds1, collected 2026-12-17T04:40:01Z.
// The bytes hash to the queried descriptor digest and are 3829 bytes long.
const realBuildxRawManifest = `{
  "schemaVersion": 2,
  "mediaType": "application/vnd.docker.distribution.manifest.v2+json",
  "config": {
    "mediaType": "application/vnd.docker.container.image.v1+json",
    "digest": "sha256:d639c67c61e0376fc8df0453a57e25d1aad7aaa7af2010f3791ac680366bc160",
    "size": 8453
  },
  "layers": [
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:47022ed985f76a5fc9035a24238b283fb1b3e1e27bee9de15b134cdbb39bcfea",
      "size": 124560
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:c172f21841dff4c8cf45cde46589c1c2616cefe7e819965e92e6d3475c428aa0",
      "size": 12675
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:fc4330146a1cc76e06ce6def693f5da42c16e2615be6f49e1ea5b6e249ff8262",
      "size": 290159
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:777e9d0975e474519f4f14ff87e547cbb8f9fff4cfc4f1a147ac81906880e503",
      "size": 257706
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:d6b1b89eccacc15c2420b2776d72c1dae334a00805ed9af54bf2f71e4d536f28",
      "size": 32093
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:2780920e5dbfbe103d03a583ed75345306e572ec5a48cb10361f046767d9f29a",
      "size": 67
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:7c12895b777bcaa8ccae0605b4de635b68fc32d60fa08f421dc3818bf55ee212",
      "size": 188
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:3214acf345c0cc6bbdb56b698a41ccdefc624a09d6beb0d38b5de0b2303ecaf4",
      "size": 123
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:52630fc75a18675c530ed9eba5f55eca09b03e91bd5bc15307918bbc1a7e7296",
      "size": 162
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:dd64bf2dd177757451a98fcdc999a339c35dee5d9872d8f4dc69c8f3c4dd0112",
      "size": 80
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:b839dfae01f66e15c6a8b63520557ed315bdfe036342fa7a0c537259f10d7a9a",
      "size": 351
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:c3c9c2f21e6c3293a061cee538a81f4cb29ea224f43d075750ec702b923b77d7",
      "size": 312
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:ec1b04bf2eb2122e86781f791b03ea0cf6588694e0f4a88245250224c186cdf0",
      "size": 142002
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:2bbca3501723600c3ece1ece8f9cda2ba3247c78d36e247516a41915d07084c0",
      "size": 5078959
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:00918fc7517485eb1b11624634e4263b03fdb8468079f693d88a883e321eb631",
      "size": 3087287
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:7c99b5774dc0ec8700e207cadc616517b6e3b95913855c7a4d06ff36563bd5b3",
      "size": 373053
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:208bf18bfcdc726b93ead2fc48fe5c02345604d3f4654a96b9d809618f0f5025",
      "size": 95974
    },
    {
      "mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
      "digest": "sha256:70eacc9a71ffde2c5e32184d06be00e1211506fdfce4d51c1e31643b087cb8b7",
      "size": 20271478
    }
  ]
}`

func shaStr(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func baseManifest() Manifest {
	commit := strings.Repeat("a", 40)
	up := strings.Repeat("b", 40)
	dig := "sha256:" + strings.Repeat("c", 64)
	bin := "fake-binary-content"
	h64 := func(c string) string { return strings.Repeat(c, 64) }
	return Manifest{
		ManifestVersion: manifestVersion,
		ManifestState:   "final",
		GeneratedAt:     "2026-12-17T00:00:00Z",
		RunID:           "run-1",
		BuildID:         "run-1-1",
		Project: ProjectInfo{
			Version: "0.1.0", Repository: "example/repo", Commit: commit,
			WorktreeClean: true, WorktreeStatusSHA256: h64("d"),
		},
		Upstream: UpstreamInfo{Tag: "2026.12.0", Commit: up, LockSHA256: h64("e"), AssembledHead: up},
		Patches: PatchesInfo{
			Files:        []PatchFile{{Name: "0001-test.patch", SHA256: h64("f"), Size: 1}},
			SeriesSHA256: h64("1"), SeriesFileSHA256: h64("2"),
		},
		Inputs: InputsInfo{
			BuildDir: ".build/2026.12.0", AssembledDiffSHA256: h64("3"), CacheTreeSHA256: h64("4"),
			CacheFileCount: 1, BuildTreeSHA256: h64("5"), BuildTreeExclusions: []string{".git", "dist"},
		},
		Toolchain: ToolchainInfo{
			GoVersionOutput: "go version go1.27.4 linux/amd64", GOVERSION: "go1.27.4",
			GOOS: "linux", GOARCH: "amd64", CGOEnabled: "0", GOTOOLCHAIN: "local",
		},
		Build: BuildInfo{
			Target: "./cmd/cloudflared", GOOS: "linux", GOARCH: "amd64", CGOEnabled: "0", GOAMD64: "v1",
			GoVersion: "go1.27.4", GOFLAGS: "", GOWORK: "off", Trimpath: true, Buildvcs: false,
			LDFlags: []string{"-s", "-w"},
		},
		BaseImage: BaseImageInfo{Reference: "cloudflare/cloudflared@" + dig, Digest: dig, Platform: "linux/amd64"},
		Output: &OutputInfo{
			Binary: "cloudflared-linux-amd64", SHA256: shaStr(bin), Size: int64(len(bin)),
			BuiltAt: "2026-12-17T00:00:01Z",
		},
	}
}

type fixture struct {
	dir, manifest, manifestSHA, binary, labels, record string
	m                                                  Manifest
	source                                             string
}

func writeJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	m := baseManifest()
	f := &fixture{
		dir: dir, manifest: filepath.Join(dir, manifestFile),
		binary: filepath.Join(dir, m.Output.Binary),
		labels: filepath.Join(dir, "labels.json"),
		record: filepath.Join(dir, recordFile),
		m:      m, source: testSource,
	}
	writeJSONFile(t, f.manifest, m)
	data, err := os.ReadFile(f.manifest)
	if err != nil {
		t.Fatal(err)
	}
	f.manifestSHA = shaStr(string(data))
	if err := os.WriteFile(f.binary, []byte("fake-binary-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	lbl := expectedLabels(m, testSource, f.manifestSHA)
	data, err = json.MarshalIndent(lbl, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.labels, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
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
	if _, _, err := invoke(t, args...); err == nil {
		t.Fatalf("command %v unexpectedly succeeded", args)
	}
}

func TestExpectedLabelsExactMapping(t *testing.T) {
	f := newFixture(t)
	got := expectedLabels(f.m, f.source, f.manifestSHA)
	want := map[string]string{
		"org.opencontainers.image.title":             "cloudflared-cache",
		"org.opencontainers.image.version":           f.m.Project.Version,
		"org.opencontainers.image.revision":          f.m.Project.Commit,
		"org.opencontainers.image.source":            f.source,
		"io.cloudflared-cache.project.version":       f.m.Project.Version,
		"io.cloudflared-cache.upstream.image":        f.m.BaseImage.Reference,
		"io.cloudflared-cache.upstream.source":       "https://github.com/cloudflare/cloudflared",
		"io.cloudflared-cache.upstream.tag":          f.m.Upstream.Tag,
		"io.cloudflared-cache.upstream.revision":     f.m.Upstream.Commit,
		"io.cloudflared-cache.project.revision":      f.m.Project.Commit,
		"io.cloudflared-cache.binary.sha256":         f.m.Output.SHA256,
		"io.cloudflared-cache.build.manifest.sha256": f.manifestSHA,
	}
	if len(got) != len(want) {
		t.Fatalf("label count=%d want=%d", len(got), len(want))
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("label %s=%q want %q", k, got[k], v)
		}
	}
	out := mustOK(t, "expected-labels", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA, "-source", f.source)
	var parsed map[string]string
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("expected-labels output: %v", err)
	}
	if len(parsed) != len(want) {
		t.Fatalf("CLI labels count=%d", len(parsed))
	}
}

func TestManifestStrictSchemaAndFieldMapping(t *testing.T) {
	f := newFixture(t)
	mustOK(t, "build-env", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA, "-source", f.source)
	mustFail(t, "build-env", "-manifest", f.manifest, "-manifest-sha256", strings.Repeat("0", 64), "-source", f.source)

	cases := []struct {
		name   string
		mutate func(*Manifest)
	}{
		{"unsupported-version", func(m *Manifest) { m.ManifestVersion = "build-input-manifest-v3" }},
		{"legacy-v1", func(m *Manifest) { m.ManifestVersion = legacyManifestVersionV1 }},
		{"pending-state", func(m *Manifest) { m.ManifestState = "pending" }},
		{"bad-project-version", func(m *Manifest) { m.Project.Version = "0.1" }},
		{"bad-generated-at", func(m *Manifest) { m.GeneratedAt = "not-time" }},
		{"bad-project-commit", func(m *Manifest) { m.Project.Commit = "abc" }},
		{"dirty-worktree", func(m *Manifest) { m.Project.WorktreeClean = false }},
		{"bad-repository", func(m *Manifest) { m.Project.Repository = "bad repo" }},
		{"upstream-head-mismatch", func(m *Manifest) { m.Upstream.AssembledHead = strings.Repeat("9", 40) }},
		{"bad-upstream-tag", func(m *Manifest) { m.Upstream.Tag = "-bad" }},
		{"bad-patch-name", func(m *Manifest) { m.Patches.Files[0].Name = "../x.patch" }},
		{"duplicate-patch", func(m *Manifest) { m.Patches.Files = append(m.Patches.Files, m.Patches.Files[0]) }},
		{"changed-exclusions", func(m *Manifest) { m.Inputs.BuildTreeExclusions = []string{".git"} }},
		{"bad-build-dir", func(m *Manifest) { m.Inputs.BuildDir = "../escape" }},
		{"bad-toolchain", func(m *Manifest) { m.Toolchain.GOTOOLCHAIN = "auto" }},
		{"bad-target", func(m *Manifest) { m.Build.Target = "./..." }},
		{"bad-trimpath", func(m *Manifest) { m.Build.Trimpath = false }},
		{"bad-buildvcs", func(m *Manifest) { m.Build.Buildvcs = true }},
		{"bad-ldflags", func(m *Manifest) { m.Build.LDFlags = []string{""} }},
		{"bad-base-digest", func(m *Manifest) { m.BaseImage.Digest = "sha256:abc" }},
		{"bad-base-platform", func(m *Manifest) { m.BaseImage.Platform = "linux/arm64" }},
		{"missing-output", func(m *Manifest) { m.Output = nil }},
		{"bad-output-sha", func(m *Manifest) { m.Output.SHA256 = "xyz" }},
		{"zero-output-size", func(m *Manifest) { m.Output.Size = 0 }},
		{"bad-output-name", func(m *Manifest) { m.Output.Binary = "dist/bin" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := baseManifest()
			tc.mutate(&m)
			p := filepath.Join(t.TempDir(), "m.json")
			writeJSONFile(t, p, m)
			data, _ := os.ReadFile(p)
			mustFail(t, "build-env", "-manifest", p, "-manifest-sha256", shaStr(string(data)), "-source", testSource)
		})
	}

	// Unknown field and wrong JSON type must be rejected fail-closed.
	var raw map[string]any
	data, _ := os.ReadFile(f.manifest)
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["future_field"] = true
	p := filepath.Join(t.TempDir(), "unknown.json")
	writeJSONFile(t, p, raw)
	b, _ := os.ReadFile(p)
	mustFail(t, "build-env", "-manifest", p, "-manifest-sha256", shaStr(string(b)), "-source", f.source)

	data, _ = os.ReadFile(f.manifest)
	raw = nil
	json.Unmarshal(data, &raw)
	raw["inputs"].(map[string]any)["cache_file_count"] = "one"
	p2 := filepath.Join(t.TempDir(), "wrongtype.json")
	writeJSONFile(t, p2, raw)
	b, _ = os.ReadFile(p2)
	mustFail(t, "build-env", "-manifest", p2, "-manifest-sha256", shaStr(string(b)), "-source", f.source)

	// Missing field must not pass via zero value.
	data, _ = os.ReadFile(f.manifest)
	raw = nil
	json.Unmarshal(data, &raw)
	delete(raw, "upstream")
	p3 := filepath.Join(t.TempDir(), "missing.json")
	writeJSONFile(t, p3, raw)
	b, _ = os.ReadFile(p3)
	mustFail(t, "build-env", "-manifest", p3, "-manifest-sha256", shaStr(string(b)), "-source", f.source)
}

func TestStrictJSONDuplicateKeysAndCaseAliases(t *testing.T) {
	f := newFixture(t)
	manifestData, _ := os.ReadFile(f.manifest)
	manifestCases := map[string]string{
		"manifest-top-duplicate": strings.Replace(string(manifestData),
			`"manifest_state": "final",`, `"manifest_state": "final",
  "manifest_state": "pending",`, 1),
		"manifest-nested-duplicate": strings.Replace(string(manifestData),
			`"repository": "example/repo",`, `"repository": "example/repo",
    "repository": "other/repo",`, 1),
		"manifest-case-alias": strings.Replace(string(manifestData),
			`"manifest_state": "final"`, `"Manifest_State": "final"`, 1),
	}
	for name, content := range manifestCases {
		t.Run(name, func(t *testing.T) {
			if content == string(manifestData) {
				t.Fatalf("mutation did not change manifest: %s", name)
			}
			p := filepath.Join(t.TempDir(), manifestFile)
			os.WriteFile(p, []byte(content), 0o644)
			mustFail(t, "build-env", "-manifest", p, "-manifest-sha256", shaStr(content), "-source", f.source)
		})
	}
	// Labels duplicate keys must be rejected even when values are valid.
	lbl := expectedLabels(f.m, f.source, f.manifestSHA)
	base, _ := json.Marshal(lbl)
	target := `"io.cloudflared-cache.binary.sha256":"` + f.m.Output.SHA256 + `"`
	dup := strings.Replace(string(base), target, target+`,`+target, 1)
	if dup == string(base) {
		t.Fatal("label duplicate mutation did not apply")
	}
	lp := filepath.Join(t.TempDir(), "labels.json")
	os.WriteFile(lp, []byte(dup), 0o644)
	mustFail(t, "verify-image", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-source", f.source, "-config-digest", "sha256:"+strings.Repeat("7", 64),
		"-image-reference", "ghcr.io/example/repo:test", "-labels", lp)
	// Record duplicate keys and case aliases must fail strict parsing.
	dig := "sha256:" + strings.Repeat("8", 64)
	recPath := filepath.Join(t.TempDir(), recordFile)
	mustOK(t, recordArgs(f, recPath, dig, "application/vnd.oci.image.manifest.v1+json", "ghcr.io/example/repo:test")...)
	recData, _ := os.ReadFile(recPath)
	recCases := map[string]string{
		"record-top-duplicate": strings.Replace(string(recData),
			`"record_version": "image-identity-record-v2",`, `"record_version": "image-identity-record-v2",
  "record_version": "image-identity-record-v2",`, 1),
		"record-nested-duplicate": strings.Replace(string(recData),
			`"commit": "`+f.m.Project.Commit+`",`, `"commit": "`+f.m.Project.Commit+`",
    "commit": "`+strings.Repeat("f", 40)+`",`, 1),
		"record-case-alias": strings.Replace(string(recData),
			`"record_version": "image-identity-record-v2"`, `"Record_Version": "image-identity-record-v2"`, 1),
	}
	for name, content := range recCases {
		t.Run(name, func(t *testing.T) {
			if content == string(recData) {
				t.Fatalf("mutation did not change record: %s", name)
			}
			p := filepath.Join(t.TempDir(), recordFile)
			os.WriteFile(p, []byte(content), 0o644)
			mustFail(t, "verify-record", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
				"-record", p, "-binary", f.binary)
		})
	}
}

func TestVerifyImageLabelsAndConfigDigest(t *testing.T) {
	f := newFixture(t)
	cfg := "sha256:" + strings.Repeat("7", 64)
	baseArgs := []string{"verify-image", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-source", f.source, "-config-digest", cfg, "-image-reference", "ghcr.io/example/repo:test", "-labels"}
	mustOK(t, append(baseArgs, f.labels)...)

	// Extra inherited labels are allowed.
	extra := filepath.Join(f.dir, "extra-labels.json")
	labelMap := expectedLabels(f.m, f.source, f.manifestSHA)
	labelMap["io.cloudflare.inherited"] = "from-base"
	writeJSONFile(t, extra, labelMap)
	mustOK(t, append(baseArgs, extra)...)

	for k := range expectedLabels(f.m, f.source, f.manifestSHA) {
		t.Run("missing-"+k, func(t *testing.T) {
			m := expectedLabels(f.m, f.source, f.manifestSHA)
			delete(m, k)
			p := filepath.Join(t.TempDir(), "labels.json")
			writeJSONFile(t, p, m)
			mustFail(t, append(baseArgs, p)...)
		})
		t.Run("modified-"+k, func(t *testing.T) {
			m := expectedLabels(f.m, f.source, f.manifestSHA)
			m[k] = "wrong"
			p := filepath.Join(t.TempDir(), "labels.json")
			writeJSONFile(t, p, m)
			mustFail(t, append(baseArgs, p)...)
		})
	}
	for _, v := range []string{"", "unknown"} {
		m := expectedLabels(f.m, f.source, f.manifestSHA)
		m["io.cloudflared-cache.binary.sha256"] = v
		p := filepath.Join(t.TempDir(), "labels.json")
		writeJSONFile(t, p, m)
		mustFail(t, append(baseArgs, p)...)
	}
	badJSON := filepath.Join(t.TempDir(), "bad.json")
	os.WriteFile(badJSON, []byte(`{"a": 1}`), 0o644)
	mustFail(t, append(baseArgs, badJSON)...)
	mustFail(t, "verify-image", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-source", f.source, "-config-digest", "sha256:short", "-image-reference", "ghcr.io/example/repo:test", "-labels", f.labels)
	mustFail(t, "verify-image", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-source", "not-a-url", "-config-digest", cfg, "-image-reference", "ghcr.io/example/repo:test", "-labels", f.labels)
	mustOK(t, "verify-image", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-source", f.source, "-config-digest", cfg, "-image-reference", "ghcr.io/example/repo:test", "-labels", f.labels)
	mustOK(t, "verify-image", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-source", f.source, "-config-digest", cfg, "-image-reference", "ghcr.io/example/repo@sha256:"+strings.Repeat("a", 64), "-labels", f.labels)
	mustFail(t, "verify-image", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-source", f.source, "-config-digest", cfg, "-labels", f.labels)
	for _, ref := range []string{
		"",
		"ghcr.io/other/repo:test",
		"ghcr.io/example/other:test",
		"registry.example.com/example/repo:test",
		"ghcr.io/Example/repo:test",
		"other/repo:test",
		"ghcr.io/example/repo",
		"ghcr.io/example/repo:bad tag",
		"ghcr.io/example/repo@sha256:short",
		"ghcr.io/example/repo@sha256:" + strings.Repeat("a", 64) + "@extra",
	} {
		mustFail(t, "verify-image", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
			"-source", f.source, "-config-digest", cfg, "-image-reference", ref, "-labels", f.labels)
	}
}

func TestImageRepositoryBinding(t *testing.T) {
	valid := map[string]string{
		"example/repo":             "ghcr.io/example/repo",
		"Example/Repo":             "ghcr.io/example/repo",
		"aaro-n/cloudflared-cache": "ghcr.io/aaro-n/cloudflared-cache",
	}
	for project, want := range valid {
		got, ok := expectedProjectImageRepository(project)
		if !ok || got != want {
			t.Fatalf("expectedProjectImageRepository(%q)=%q,%v want %q,true", project, got, ok, want)
		}
	}
	for _, project := range []string{"", "repo", "example/repo/extra", "example/.repo", "example/repo_", "example repo/repo"} {
		if got, ok := expectedProjectImageRepository(project); ok {
			t.Fatalf("expectedProjectImageRepository(%q)=%q,true want false", project, got)
		}
	}

	f := newFixture(t)
	dig := "sha256:" + strings.Repeat("8", 64)
	media := "application/vnd.oci.image.manifest.v1+json"
	for name, repo := range map[string]string{
		"other-owner":    "ghcr.io/other/repo",
		"other-name":     "ghcr.io/example/other",
		"wrong-registry": "registry.example.com/example/repo",
		"case-variant":   "ghcr.io/Example/repo",
	} {
		t.Run("record-args-"+name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), recordFile)
			args := recordArgs(f, out, dig, media, repo+":test")
			args[argsIndex(args, "-image-reference")+1] = repo + "@" + dig
			mustFail(t, args...)
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Fatalf("failed record creation left output: %v", err)
			}
		})
	}
	mustOK(t, recordArgs(f, f.record, dig, media, "ghcr.io/example/repo:test")...)
	validRec := loadRecord(f.record)
	for name, repo := range map[string]string{
		"other-owner":    "ghcr.io/other/repo",
		"other-name":     "ghcr.io/example/other",
		"wrong-registry": "registry.example.com/example/repo",
	} {
		t.Run("verify-record-"+name, func(t *testing.T) {
			rec := validRec
			rec.Image.Reference = repo + "@" + dig
			rec.Image.Tags = []string{repo + ":test"}
			p := filepath.Join(t.TempDir(), recordFile)
			writeJSONFile(t, p, rec)
			mustFail(t, "verify-record", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
				"-record", p, "-binary", f.binary)
		})
	}
}

func TestVerifyBinary(t *testing.T) {
	f := newFixture(t)
	mustOK(t, "verify-binary", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-binary", f.binary, "-expected-name", "cloudflared-linux-amd64")
	wrongName := filepath.Join(f.dir, "other-name")
	os.WriteFile(wrongName, []byte("fake-binary-content"), 0o644)
	mustFail(t, "verify-binary", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-binary", wrongName, "-expected-name", "cloudflared-linux-amd64")
	os.WriteFile(wrongName, []byte("tampered-binary-content"), 0o644)
	mustFail(t, "verify-binary", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-binary", wrongName)
	mustFail(t, "verify-binary", "-manifest", f.manifest, "-manifest-sha256", strings.Repeat("0", 64),
		"-binary", f.binary)
}

func rawManifestArgs(path, tag, digest string, size int64) []string {
	return []string{"verify-raw-manifest", "-raw-manifest", path, "-tag", tag,
		"-expected-digest", digest, "-expected-size", strconv.FormatInt(size, 10)}
}

func writeRawManifest(t *testing.T, content string) (string, string, int64) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p, "sha256:" + shaStr(content), int64(len(content))
}

func TestVerifyRawManifestRealCLIFixture(t *testing.T) {
	const digest = "sha256:a6be94f4f1c8099e26560097c16155037e23764ac60c1bfb1274a1bf3a01a096"
	data := []byte(realBuildxRawManifest)
	if len(data) != 3829 {
		t.Fatalf("real fixture size=%d want 3829", len(data))
	}
	p := filepath.Join(t.TempDir(), "raw-manifest.json")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	out := mustOK(t, rawManifestArgs(p, "ghcr.io/example/repo:test", digest, 3829)...)
	if strings.TrimSpace(out) != "application/vnd.docker.distribution.manifest.v2+json" {
		t.Fatalf("media type=%q", out)
	}
	// A single-byte change with valid JSON must fail digest verification.
	tampered := bytes.Replace(data, []byte(`"schemaVersion": 2`), []byte(`"schemaVersion": 3`), 1)
	if bytes.Equal(tampered, data) {
		t.Fatal("fixture mutation did not change bytes")
	}
	tp := filepath.Join(t.TempDir(), "tampered.json")
	if err := os.WriteFile(tp, tampered, 0o644); err != nil {
		t.Fatal(err)
	}
	mustFail(t, rawManifestArgs(tp, "ghcr.io/example/repo:test", digest, 3829)...)
	mustFail(t, rawManifestArgs(p, "ghcr.io/example/repo:test", digest, 3828)...)
}

func TestVerifyRawManifestArtificialCases(t *testing.T) {
	dig := strings.Repeat("8", 64)
	oci := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:` + dig + `","size":1},"layers":[]}`
	p, sum, size := writeRawManifest(t, oci)
	if out := mustOK(t, rawManifestArgs(p, "ghcr.io/example/repo:test", sum, size)...); strings.TrimSpace(out) != "application/vnd.oci.image.manifest.v1+json" {
		t.Fatalf("media type=%q", out)
	}
	if out := mustOK(t, rawManifestArgs(p, "ghcr.io/example/repo:latest", sum, size)...); strings.TrimSpace(out) != "application/vnd.oci.image.manifest.v1+json" {
		t.Fatalf("media type=%q", out)
	}
	badCases := map[string]string{
		"index-media-type": `{"mediaType":"application/vnd.oci.image.index.v1+json"}`,
		"list-media-type":  `{"mediaType":"application/vnd.docker.distribution.manifest.list.v2+json"}`,
		"unknown-media":    `{"mediaType":"application/json"}`,
		"missing-media":    `{"schemaVersion":2}`,
		"wrong-type":       `{"mediaType":12}`,
		"duplicate-key":    `{"mediaType":"application/vnd.oci.image.manifest.v1+json","mediaType":"application/vnd.docker.distribution.manifest.v2+json"}`,
		"case-alias":       `{"MediaType":"application/vnd.oci.image.manifest.v1+json","mediaType":"application/vnd.oci.image.manifest.v1+json"}`,
		"nested-dup":       `{"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"size":1,"size":2}}`,
		"trailing-data":    `{"mediaType":"application/vnd.oci.image.manifest.v1+json"} {}`,
	}
	for name, content := range badCases {
		t.Run(name, func(t *testing.T) {
			bp, bsum, bsize := writeRawManifest(t, content)
			mustFail(t, rawManifestArgs(bp, "ghcr.io/example/repo:test", bsum, bsize)...)
		})
	}
	mustFail(t, rawManifestArgs(p, "bad tag", sum, size)...)
	mustFail(t, rawManifestArgs(p, "ghcr.io/example/repo:test", "sha256:bad", size)...)
	mustFail(t, rawManifestArgs(p, "ghcr.io/example/repo:test", sum, 0)...)
}

func recordArgs(f *fixture, out, dig, media string, tags ...string) []string {
	args := []string{"record", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-source", f.source, "-config-digest", "sha256:" + strings.Repeat("7", 64),
		"-image-digest", dig, "-image-reference", "ghcr.io/example/repo@" + dig,
		"-media-type", media, "-out", out}
	for _, tag := range tags {
		args = append(args, "-tag", tag)
	}
	return args
}

func TestRecordAndVerifyRecord(t *testing.T) {
	f := newFixture(t)
	dig := "sha256:" + strings.Repeat("8", 64)
	tags := []string{"ghcr.io/example/repo:v2026.12.0-cache.1", "ghcr.io/example/repo:latest"}
	media := "application/vnd.oci.image.manifest.v1+json"
	mustOK(t, recordArgs(f, f.record, dig, media, tags...)...)
	mustOK(t, "verify-record", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-record", f.record, "-binary", f.binary)
	// Record generation sorts tags deterministically; verify-record rejects unsorted tags.
	reversedOut := filepath.Join(t.TempDir(), recordFile)
	mustOK(t, recordArgs(f, reversedOut, dig, media, tags[1], tags[0])...)
	unsorted := loadRecord(reversedOut)
	if !sort.StringsAreSorted(unsorted.Image.Tags) || !reflect.DeepEqual(unsorted.Image.Tags, []string{tags[1], tags[0]}) {
		t.Fatalf("record tags not sorted: %v", unsorted.Image.Tags)
	}

	// Invalid record creation must not leave output, and must reject bad inputs.
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"bad-image-digest", recordArgs(f, f.record, "sha256:bad", media, tags...)},
		{"index-media-type", recordArgs(f, f.record, dig, "application/vnd.oci.image.index.v1+json", tags...)},
		{"tag-repo-mismatch", recordArgs(f, f.record, dig, media, "ghcr.io/other/repo:test")},
		{"duplicate-tag", recordArgs(f, f.record, dig, media, tags[0], tags[0])},
		{"invalid-tag", recordArgs(f, f.record, dig, media, "ghcr.io/example/repo:-bad")},
		{"bad-source", append(recordArgs(f, f.record, dig, media, tags...), "-source", "bad source")},
	} {
		t.Run("create-"+tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), recordFile)
			args := append([]string(nil), tc.args...)
			args[argsIndex(args, "-out")+1] = out
			if tc.name == "bad-source" {
				args = append(args, "-source", "bad source")
			}
			mustFail(t, args...)
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Fatalf("failed record creation left output: %v", err)
			}
		})
	}

	validRec := loadRecord(f.record)
	mutations := map[string]func(*ImageIdentityRecord){
		"version":                 func(r *ImageIdentityRecord) { r.RecordVersion = "image-identity-record-v3" },
		"generated-at":            func(r *ImageIdentityRecord) { r.GeneratedAt = "bad" },
		"project-version":         func(r *ImageIdentityRecord) { r.Project.Version = "0.2.0" },
		"project-version-invalid": func(r *ImageIdentityRecord) { r.Project.Version = "0.1" },
		"run-id":                  func(r *ImageIdentityRecord) { r.RunID = "other" },
		"manifest-sha":            func(r *ImageIdentityRecord) { r.Manifest.SHA256 = strings.Repeat("0", 64) },
		"project-commit":          func(r *ImageIdentityRecord) { r.Project.Commit = strings.Repeat("f", 40) },
		"source":                  func(r *ImageIdentityRecord) { r.Project.Source = "ftp://example/repo" },
		"upstream-tag":            func(r *ImageIdentityRecord) { r.Upstream.Tag = "2026.13.0" },
		"base-image":              func(r *ImageIdentityRecord) { r.BaseImage.Digest = "sha256:" + strings.Repeat("1", 64) },
		"binary-sha":              func(r *ImageIdentityRecord) { r.Binary.SHA256 = strings.Repeat("2", 64) },
		"image-digest":            func(r *ImageIdentityRecord) { r.Image.Digest = "sha256:" + strings.Repeat("3", 64) },
		"config-digest":           func(r *ImageIdentityRecord) { r.Image.ConfigDigest = "sha256:bad" },
		"media-type":              func(r *ImageIdentityRecord) { r.Image.MediaType = "application/vnd.oci.image.index.v1+json" },
		"tag-repo":                func(r *ImageIdentityRecord) { r.Image.Tags = []string{"ghcr.io/other/repo:test"} },
		"duplicate-tag":           func(r *ImageIdentityRecord) { r.Image.Tags = append(r.Image.Tags, r.Image.Tags[0]) },
		"unsorted-tags": func(r *ImageIdentityRecord) {
			r.Image.Tags[0], r.Image.Tags[len(r.Image.Tags)-1] = r.Image.Tags[len(r.Image.Tags)-1], r.Image.Tags[0]
		},
		"labels":   func(r *ImageIdentityRecord) { r.Image.Labels["io.cloudflared-cache.binary.sha256"] = "wrong" },
		"platform": func(r *ImageIdentityRecord) { r.Image.Platform = "linux/arm64" },
	}
	for name, mutate := range mutations {
		t.Run("tamper-"+name, func(t *testing.T) {
			rec := validRec
			rec.Image.Labels = copyMap(validRec.Image.Labels)
			rec.Image.Tags = append([]string(nil), validRec.Image.Tags...)
			mutate(&rec)
			p := filepath.Join(t.TempDir(), recordFile)
			writeJSONFile(t, p, rec)
			mustFail(t, "verify-record", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
				"-record", p, "-binary", f.binary)
		})
	}
	t.Run("legacy-record-v1", func(t *testing.T) {
		rec := validRec
		rec.RecordVersion = legacyRecordVersionV1
		p := filepath.Join(t.TempDir(), recordFile)
		writeJSONFile(t, p, rec)
		if _, _, err := invoke(t, "verify-record", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
			"-record", p, "-binary", f.binary); err == nil || !strings.Contains(err.Error(), "legacy image-identity-record-v1 is not accepted") {
			t.Fatalf("legacy record error = %v", err)
		}
	})
	// Unknown field and missing field must fail.
	var raw map[string]any
	data, _ := os.ReadFile(f.record)
	json.Unmarshal(data, &raw)
	raw["extra"] = 1
	p := filepath.Join(t.TempDir(), recordFile)
	writeJSONFile(t, p, raw)
	mustFail(t, "verify-record", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA, "-record", p, "-binary", f.binary)
	delete(raw, "image")
	p2 := filepath.Join(t.TempDir(), recordFile)
	writeJSONFile(t, p2, raw)
	mustFail(t, "verify-record", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA, "-record", p2, "-binary", f.binary)
	data, _ = os.ReadFile(f.record)
	raw = map[string]any{}
	json.Unmarshal(data, &raw)
	delete(raw["project"].(map[string]any), "version")
	p3 := filepath.Join(t.TempDir(), recordFile)
	writeJSONFile(t, p3, raw)
	mustFail(t, "verify-record", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA, "-record", p3, "-binary", f.binary)

	// Recorded binary must match the collected file.
	badBin := filepath.Join(f.dir, "cloudflared-linux-amd64")
	if err := os.WriteFile(badBin, []byte("different"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustFail(t, "verify-record", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-record", f.record, "-binary", badBin)
}

func argsIndex(args []string, flag string) int {
	for i, a := range args {
		if a == flag {
			return i
		}
	}
	return -1
}
func copyMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func TestVerifyBundle(t *testing.T) {
	f := newFixture(t)
	dig := "sha256:" + strings.Repeat("8", 64)
	media := "application/vnd.oci.image.manifest.v1+json"
	mustOK(t, recordArgs(f, f.record, dig, media, "ghcr.io/example/repo:test")...)
	sums := filepath.Join(f.dir, sumsFile)
	writeSums(t, f.dir, map[string]string{
		manifestFile: f.manifest, recordFile: f.record, f.m.Output.Binary: f.binary,
	}, sums)
	args := []string{"verify-bundle", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA,
		"-record", f.record, "-binary", f.binary, "-sums", sums}
	mustOK(t, args...)

	// Corrupt or incomplete bundles must fail.
	cases := map[string]func(t *testing.T, dir string) []string{
		"missing-entry": func(t *testing.T, dir string) []string {
			writeSumsRaw(t, filepath.Join(dir, sumsFile), strings.Join([]string{
				sumLine(t, manifestFile, f.manifest), sumLine(t, recordFile, f.record),
			}, "\n")+"\n")
			return argsReplace(args, sums, filepath.Join(dir, sumsFile))
		},
		"extra-entry": func(t *testing.T, dir string) []string {
			extra := filepath.Join(dir, "extra.txt")
			os.WriteFile(extra, []byte("x"), 0o644)
			writeSumsRaw(t, filepath.Join(dir, sumsFile), strings.Join([]string{
				sumLine(t, manifestFile, f.manifest), sumLine(t, recordFile, f.record),
				sumLine(t, f.m.Output.Binary, f.binary), sumLine(t, "extra.txt", extra),
			}, "\n")+"\n")
			return argsReplace(args, sums, filepath.Join(dir, sumsFile))
		},
		"duplicate-entry": func(t *testing.T, dir string) []string {
			writeSumsRaw(t, filepath.Join(dir, sumsFile), strings.Join([]string{
				sumLine(t, manifestFile, f.manifest), sumLine(t, recordFile, f.record),
				sumLine(t, f.m.Output.Binary, f.binary), sumLine(t, f.m.Output.Binary, f.binary),
			}, "\n")+"\n")
			return argsReplace(args, sums, filepath.Join(dir, sumsFile))
		},
		"self-entry": func(t *testing.T, dir string) []string {
			writeSumsRaw(t, filepath.Join(dir, sumsFile), sumLine(t, sumsFile, sums)+"\n")
			return argsReplace(args, sums, filepath.Join(dir, sumsFile))
		},
		"bad-hash": func(t *testing.T, dir string) []string {
			writeSumsRaw(t, filepath.Join(dir, sumsFile), strings.Join([]string{
				strings.Repeat("0", 64) + "  " + manifestFile,
				sumLine(t, recordFile, f.record), sumLine(t, f.m.Output.Binary, f.binary),
			}, "\n")+"\n")
			return argsReplace(args, sums, filepath.Join(dir, sumsFile))
		},
		"bad-separator": func(t *testing.T, dir string) []string {
			writeSumsRaw(t, filepath.Join(dir, sumsFile), sumLine(t, manifestFile, f.manifest)+"\n"+
				strings.Replace(sumLine(t, recordFile, f.record), "  ", " ", 1)+"\n"+
				sumLine(t, f.m.Output.Binary, f.binary)+"\n")
			return argsReplace(args, sums, filepath.Join(dir, sumsFile))
		},
		"bad-binary": func(t *testing.T, dir string) []string {
			bp := filepath.Join(dir, f.m.Output.Binary)
			os.WriteFile(bp, []byte("tampered"), 0o644)
			return argsReplace(args, "-binary", bp)
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			badArgs := setup(t, t.TempDir())
			mustFail(t, badArgs...)
		})
	}
}

func argsReplace(args []string, old, newValue string) []string {
	out := append([]string(nil), args...)
	if strings.HasPrefix(old, "-") {
		for i := 0; i < len(out)-1; i++ {
			if out[i] == old {
				out[i+1] = newValue
			}
		}
		return out
	}
	for i := range out {
		if out[i] == old {
			out[i] = newValue
		}
	}
	return out
}

func sumLine(t *testing.T, name, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]) + "  " + name
}
func writeSums(t *testing.T, dir string, files map[string]string, out string) {
	t.Helper()
	lines := make([]string, 0, len(files))
	for name, path := range files {
		lines = append(lines, sumLine(t, name, path))
	}
	writeSumsRaw(t, out, strings.Join(lines, "\n")+"\n")
}
func writeSumsRaw(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBuildEnvAndReproducibilityBoundary(t *testing.T) {
	f := newFixture(t)
	out := mustOK(t, "build-env", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA, "-source", f.source)
	for _, want := range []string{
		"CLOUDFLARED_IMAGE=" + f.m.BaseImage.Reference,
		"UPSTREAM_TAG=2026.12.0",
		"UPSTREAM_SHA=" + f.m.Upstream.Commit,
		"PROJECT_SHA=" + f.m.Project.Commit,
		"PROJECT_VERSION=0.1.0",
		"PROJECT_SOURCE=" + f.source,
		"VERSION=2026.12.0",
		"BINARY_NAME=cloudflared-linux-amd64",
		"BUILD_MANIFEST_SHA256=" + f.manifestSHA,
		"BINARY_SHA256=" + f.m.Output.SHA256,
	} {
		if !strings.Contains(out, want+"\n") {
			t.Fatalf("build-env missing %q in:\n%s", want, out)
		}
	}
	mustFail(t, "build-env", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA, "-source", "bad url")

	// Different manifest bytes (same logical inputs except generated_at) must
	// produce a different manifest identity; old hashes/records are invalid.
	m2 := f.m
	m2.GeneratedAt = "2026-12-17T00:00:09Z"
	p2 := filepath.Join(t.TempDir(), manifestFile)
	writeJSONFile(t, p2, m2)
	data, _ := os.ReadFile(p2)
	sha2 := shaStr(string(data))
	if sha2 == f.manifestSHA {
		t.Fatal("expected different manifest hash for different bytes")
	}
	mustFail(t, "build-env", "-manifest", p2, "-manifest-sha256", f.manifestSHA, "-source", f.source)
	// Inputs (not timestamps) derive deterministic labels for identical manifest bytes.
	l1 := expectedLabels(f.m, f.source, f.manifestSHA)
	l2 := expectedLabels(f.m, f.source, f.manifestSHA)
	if !reflect.DeepEqual(l1, l2) {
		t.Fatalf("expected labels are not deterministic: %v vs %v", l1, l2)
	}
	cli1 := mustOK(t, "expected-labels", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA, "-source", f.source)
	cli2 := mustOK(t, "expected-labels", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA, "-source", f.source)
	if cli1 != cli2 {
		t.Fatalf("expected-labels CLI output is not deterministic")
	}
	var parsedLabels map[string]string
	if err := json.Unmarshal([]byte(cli1), &parsedLabels); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(parsedLabels, l1) {
		t.Fatalf("CLI labels differ from derived labels: %v vs %v", parsedLabels, l1)
	}
	// Manifest file bytes must remain untouched by record/bundle operations.
	before, _ := os.ReadFile(f.manifest)
	dig := "sha256:" + strings.Repeat("8", 64)
	mustOK(t, recordArgs(f, f.record, dig, "application/vnd.oci.image.manifest.v1+json",
		"ghcr.io/example/repo:test")...)
	after, _ := os.ReadFile(f.manifest)
	if !bytes.Equal(before, after) || shaStr(string(after)) != f.manifestSHA {
		t.Fatal("record operation modified manifest bytes")
	}
}

func TestCLIUnknownCommandAndUsage(t *testing.T) {
	if _, _, err := invoke(t, "nope"); err == nil {
		t.Fatal("unknown command must fail")
	}
	if _, _, err := invoke(t); err == nil {
		t.Fatal("missing command must fail")
	}
}
