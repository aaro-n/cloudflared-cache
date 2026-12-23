package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func rewriteAssets(t *testing.T, f *fixture, mutate func(*Manifest)) {
	t.Helper()
	m := f.m
	mutate(&m)
	f.m = m
	data := writeJSONFile(t, f.manifest, m)
	f.manifestSHA = sha256Hex(data)
	writeJSONFile(t, f.imageRecord, baseImageRecord(m, f.manifestSHA))
}

func TestCreateRecordAndIdentityBindings(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	out := filepath.Join(f.dir, "candidate-record-v2.json")
	f.createRecord(t, out)
	rec := loadRecord(t, out)
	if rec.RecordVersion != candidateRecordVersionV2 {
		t.Fatalf("record_version=%q", rec.RecordVersion)
	}
	if rec.CreatedAt != "2026-12-19T00:00:00Z" {
		t.Fatalf("created_at=%q", rec.CreatedAt)
	}
	if rec.Verification != (Verification{Result: "passed", Summary: "tests passed", WorkflowRunID: buildRunID}) {
		t.Fatalf("verification=%+v", rec.Verification)
	}
	wantIdentity := Identity{
		Project:          ProjectIdentity{Version: "0.1.0", Repository: "example/repo", Commit: f.m.Project.Commit},
		CandidateVersion: "0.1.0-rc.1",
		Upstream:         UpstreamIdentity{Tag: "2026.12.2", Commit: f.m.Upstream.Commit},
		GoVersion:        "go1.27.5",
		Platform:         "linux/amd64",
		Manifest:         ManifestIdentity{File: manifestFile, Version: manifestVersion, SHA256: f.manifestSHA},
		Binary:           BinaryIdentity{File: "cloudflared-linux-amd64", SHA256: f.m.Output.SHA256, Size: f.m.Output.Size},
		Image: ImageIdentity{
			Digest: testImageDigest, Reference: testImageReference, ConfigDigest: testConfigDigest,
		},
	}
	if !reflect.DeepEqual(rec.Identity, wantIdentity) {
		t.Fatalf("identity=%+v want=%+v", rec.Identity, wantIdentity)
	}
	if rec.IdentitySHA256 != identitySHA(rec.Identity) {
		t.Fatalf("identity_sha256 mismatch")
	}

	recordOnly := mustOK(t, "verify", "-record", out)
	if recordOnly != "{\"record_valid\":true,\"assets_verified\":false}\n" {
		t.Fatalf("verify record-only output=%q", recordOnly)
	}
	full := f.verifyFull(t, out)
	if full != "{\"record_valid\":true,\"assets_verified\":true}\n" {
		t.Fatalf("verify full output=%q", full)
	}
}

func TestCreateRejectsInvalidCandidateVersionsAndFlags(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	for _, cand := range []string{
		"0.1.0-rc.0", "0.1.0-rc.01", "0.1.0-rc.1x", "0.1.0-rc.", "0.1.0-rc",
		"v0.1.0-rc.1", "0.2.0-rc.1", "0.1.0", "",
	} {
		out := filepath.Join(f.dir, "bad-"+strings.ReplaceAll(cand, "/", "_")+".json")
		mustFail(t, f.createArgs(out, cand, buildRunID)...)
		if fileExists(out) {
			t.Fatalf("invalid candidate version %q created output", cand)
		}
	}
	okOut := filepath.Join(f.dir, "rc10.json")
	f.createVersion(t, okOut, "0.1.0-rc.10")
	longOK := "0.1.0-rc." + strings.Repeat("9", 118)
	if len(longOK) != 127 {
		t.Fatalf("test fixture length=%d want 127", len(longOK))
	}
	f.createVersion(t, filepath.Join(f.dir, "rc-long-ok.json"), longOK)
	longBad := "0.1.0-rc." + strings.Repeat("9", 119)
	mustFail(t, f.createArgs(filepath.Join(f.dir, "rc-long-bad.json"), longBad, buildRunID)...)

	args := append([]string{"create"}, f.assetArgs()...)
	args = append(args, "-run-id", buildRunID, "-out", filepath.Join(f.dir, "missing-candidate.json"))
	mustFailWith(t, "-candidate-version is required", args...)

	mustFailWith(t, "-run-id is invalid", f.createArgs(filepath.Join(f.dir, "bad-run.json"), "0.1.0-rc.1", "bad run")...)
	mustFailWith(t, "-run-id is invalid", f.createArgs(filepath.Join(f.dir, "bad-run2.json"), "0.1.0-rc.1", strings.Repeat("r", 129))...)
	goodRun := filepath.Join(f.dir, "long-run.json")
	mustOK(t, f.createArgs(goodRun, "0.1.0-rc.1", strings.Repeat("r", 128))...)

	badSHA := filepath.Join(f.dir, "bad-sha.json")
	args = []string{"create", "-manifest", f.manifest, "-manifest-sha256", "xyz", "-binary", f.binary, "-image-identity", f.imageRecord, "-candidate-version", "0.1.0-rc.1", "-run-id", buildRunID, "-verification-summary", "tests passed", "-out", badSHA}
	mustFailWith(t, "-manifest-sha256 must be 64 lowercase hex", args...)

	noSummary := append([]string{"create"}, f.assetArgs()...)
	noSummary = append(noSummary, "-candidate-version", "0.1.0-rc.1", "-run-id", buildRunID, "-out", filepath.Join(f.dir, "missing-summary.json"))
	mustFailWith(t, "-verification-summary is required", noSummary...)

	unknownArgs := append(f.createArgs(filepath.Join(f.dir, "unknown.json"), "0.1.0-rc.1", buildRunID), "--unknown")
	mustFail(t, unknownArgs...)
	positional := append(f.createArgs(filepath.Join(f.dir, "pos.json"), "0.1.0-rc.1", buildRunID), "extra")
	mustFail(t, positional...)
}

func TestCreateRejectsManifestAndBinaryMismatches(t *testing.T) {
	useClock(t)

	t.Run("manifest-sha-mismatch", func(t *testing.T) {
		f := newFixture(t)
		out := filepath.Join(f.dir, "out.json")
		args := []string{"create", "-manifest", f.manifest, "-manifest-sha256", strings.Repeat("0", 64),
			"-binary", f.binary, "-image-identity", f.imageRecord,
			"-candidate-version", "0.1.0-rc.1", "-run-id", buildRunID,
			"-verification-summary", "tests passed", "-out", out}
		mustFailWith(t, "manifest SHA-256 mismatch", args...)
		if fileExists(out) {
			t.Fatalf("output created on manifest SHA mismatch")
		}
	})
	t.Run("manifest-legacy-v1", func(t *testing.T) {
		f := newFixture(t)
		rewriteAssets(t, f, func(m *Manifest) { m.ManifestVersion = legacyManifestVersionV1 })
		mustFailWith(t, "legacy build-input-manifest-v1", f.createArgs(filepath.Join(f.dir, "out.json"), "0.1.0-rc.1", buildRunID)...)
	})
	t.Run("manifest-pending", func(t *testing.T) {
		f := newFixture(t)
		rewriteAssets(t, f, func(m *Manifest) { m.ManifestState = "pending" })
		mustFailWith(t, "manifest version or state mismatch", f.createArgs(filepath.Join(f.dir, "out.json"), "0.1.0-rc.1", buildRunID)...)
	})
	t.Run("manifest-invalid-go-version", func(t *testing.T) {
		f := newFixture(t)
		rewriteAssets(t, f, func(m *Manifest) { m.Toolchain.GOVERSION = "go1.27" })
		mustFailWith(t, "goMAJOR.MINOR.PATCH", f.createArgs(filepath.Join(f.dir, "out.json"), "0.1.0-rc.1", buildRunID)...)
	})
	t.Run("manifest-go-version-mismatch", func(t *testing.T) {
		f := newFixture(t)
		built := filepath.Join(f.dir, "built.json")
		f.createRecord(t, built)
		rewriteAssets(t, f, func(m *Manifest) { m.Build.GoVersion = "go1.27.6" })
		out := filepath.Join(f.dir, "out.json")
		mustFailWith(t, "manifest build go_version must equal toolchain goversion",
			f.createArgs(out, "0.1.0-rc.1", buildRunID)...)
		if fileExists(out) {
			t.Fatalf("output created on build/toolchain go_version mismatch")
		}
		mustFailWith(t, "manifest build go_version must equal toolchain goversion", f.verifyArgs(built)...)
	})
	t.Run("manifest-non-stable-upstream", func(t *testing.T) {
		f := newFixture(t)
		rewriteAssets(t, f, func(m *Manifest) { m.Upstream.Tag = "2026.12.2-rc.1" })
		mustFailWith(t, "manifest upstream identity is invalid", f.createArgs(filepath.Join(f.dir, "out.json"), "0.1.0-rc.1", buildRunID)...)
	})
	t.Run("manifest-unknown-field", func(t *testing.T) {
		f := newFixture(t)
		raw, err := os.ReadFile(f.manifest)
		if err != nil {
			t.Fatal(err)
		}
		mutated := strings.Replace(string(raw), `"manifest_state": "final",`, `"manifest_state": "final",`+"\n  \"extra\": 1,", 1)
		writeRawFile(t, f.manifest, mutated)
		f.manifestSHA = testSHA(mutated)
		mustFail(t, f.createArgs(filepath.Join(f.dir, "out.json"), "0.1.0-rc.1", buildRunID)...)
	})
	t.Run("manifest-duplicate-field", func(t *testing.T) {
		f := newFixture(t)
		raw, err := os.ReadFile(f.manifest)
		if err != nil {
			t.Fatal(err)
		}
		mutated := strings.Replace(string(raw), `"manifest_state": "final",`, `"manifest_state": "final",`+"\n  \"manifest_state\": \"final\",", 1)
		writeRawFile(t, f.manifest, mutated)
		f.manifestSHA = testSHA(mutated)
		mustFail(t, f.createArgs(filepath.Join(f.dir, "out.json"), "0.1.0-rc.1", buildRunID)...)
	})
	t.Run("manifest-null-field", func(t *testing.T) {
		f := newFixture(t)
		raw, err := os.ReadFile(f.manifest)
		if err != nil {
			t.Fatal(err)
		}
		mutated := strings.Replace(string(raw), `"manifest_state": "final"`, `"manifest_state": null`, 1)
		writeRawFile(t, f.manifest, mutated)
		f.manifestSHA = testSHA(mutated)
		mustFail(t, f.createArgs(filepath.Join(f.dir, "out.json"), "0.1.0-rc.1", buildRunID)...)
	})
	t.Run("binary-content-mismatch", func(t *testing.T) {
		f := newFixture(t)
		writeRawFile(t, f.binary, "tampered-binary")
		mustFailWith(t, "binary does not match manifest output", f.createArgs(filepath.Join(f.dir, "out.json"), "0.1.0-rc.1", buildRunID)...)
	})
	t.Run("binary-name-mismatch", func(t *testing.T) {
		f := newFixture(t)
		other := filepath.Join(f.dir, "other-name")
		writeRawFile(t, other, defaultBinary)
		mustFailWith(t, "binary name does not match manifest output",
			"create", "-manifest", f.manifest, "-manifest-sha256", f.manifestSHA, "-binary", other,
			"-image-identity", f.imageRecord, "-candidate-version", "0.1.0-rc.1", "-run-id", buildRunID,
			"-verification-summary", "tests passed", "-out", filepath.Join(f.dir, "out.json"))
	})
}

func TestCreateRejectsImageIdentityProblems(t *testing.T) {
	useClock(t)
	cases := []struct {
		name   string
		want   string
		mutate func(t *testing.T, f *fixture, rec *ImageIdentityRecord)
	}{
		{"legacy-v1", "legacy image-identity-record-v1", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.RecordVersion = legacyRecordVersionV1
		}},
		{"unknown-version", "record version mismatch", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.RecordVersion = "image-identity-record-v3"
		}},
		{"labels-mismatch", "record image labels mismatch", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.Image.Labels["org.opencontainers.image.title"] = "other"
		}},
		{"project-commit-mismatch", "record project mismatch", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.Project.Commit = strings.Repeat("9", 40)
		}},
		{"source-invalid", "record project mismatch", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.Project.Source = "ftp://example/repo"
		}},
		{"upstream-mismatch", "record upstream mismatch", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.Upstream.Tag = "2026.12.1"
		}},
		{"base-mismatch", "record base_image mismatch", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.BaseImage.Digest = "sha256:" + strings.Repeat("8", 64)
		}},
		{"binary-mismatch", "record binary mismatch", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.Binary.SHA256 = strings.Repeat("7", 64)
		}},
		{"manifest-sha-mismatch", "record manifest binding mismatch", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.Manifest.SHA256 = strings.Repeat("6", 64)
		}},
		{"media-type-invalid", "record image media_type invalid", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.Image.MediaType = "application/json"
		}},
		{"config-digest-invalid", "record image digest/platform invalid", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.Image.ConfigDigest = "sha256:xyz"
		}},
		{"mutable-reference", "record image reference invalid", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.Image.Reference = testImageRepo + ":test"
		}},
		{"reference-digest-mismatch", "record image reference digest mismatch", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.Image.Reference = testImageRepo + "@sha256:" + strings.Repeat("1", 64)
		}},
		{"repository-other-owner", "record image repository does not match project repository", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			other := "ghcr.io/other/repo"
			rec.Image.Reference = other + "@" + testImageDigest
			rec.Image.Tags = []string{other + ":test"}
		}},
		{"repository-other-name", "record image repository does not match project repository", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			other := "ghcr.io/example/other"
			rec.Image.Reference = other + "@" + testImageDigest
			rec.Image.Tags = []string{other + ":test"}
		}},
		{"repository-wrong-registry", "record image repository does not match project repository", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			other := "registry.example.com/example/repo"
			rec.Image.Reference = other + "@" + testImageDigest
			rec.Image.Tags = []string{other + ":test"}
		}},
		{"repository-case-variant", "record image reference invalid", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			other := "ghcr.io/Example/repo"
			rec.Image.Reference = other + "@" + testImageDigest
			rec.Image.Tags = []string{other + ":test"}
		}},
		{"tags-unsorted", "record image tags must be sorted", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.Image.Tags = []string{testImageRepo + ":test", testImageRepo + ":latest"}
		}},
		{"tags-wrong-repo", "record image tag repo mismatch", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.Image.Tags = []string{"ghcr.io/other/repo:test"}
		}},
		{"tag-duplicate", "record image tag invalid or duplicate", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.Image.Tags = []string{testImageRepo + ":test", testImageRepo + ":test"}
		}},
		{"run-id-mismatch", "record run/build identity mismatch", func(t *testing.T, f *fixture, rec *ImageIdentityRecord) {
			rec.RunID = "other-run"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			rec := baseImageRecord(f.m, f.manifestSHA)
			tc.mutate(t, f, &rec)
			writeJSONFile(t, f.imageRecord, rec)
			out := filepath.Join(f.dir, "out.json")
			mustFailWith(t, tc.want, f.createArgs(out, "0.1.0-rc.1", buildRunID)...)
			if fileExists(out) {
				t.Fatalf("output created on image identity failure")
			}
		})
	}
}

func TestImageIdentityStrictJSONRejected(t *testing.T) {
	f := newFixture(t)
	raw, err := os.ReadFile(f.imageRecord)
	if err != nil {
		t.Fatal(err)
	}
	base := string(raw)
	cases := map[string]string{
		"duplicate": strings.Replace(base, `"record_version": "image-identity-record-v2",`,
			`"record_version": "image-identity-record-v2",`+"\n  \"record_version\": \"image-identity-record-v2\",", 1),
		"case-alias": strings.Replace(base, `"record_version":`, `"Record_Version":`, 1),
		"unknown":    strings.Replace(base, `"record_version": "image-identity-record-v2",`, `"record_version": "image-identity-record-v2",`+"\n  \"extra\": true,", 1),
		"null":       strings.Replace(base, `"record_version": "image-identity-record-v2"`, `"record_version": null`, 1),
		"trailing":   base + "{}\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			writeRawFile(t, f.imageRecord, content)
			mustFail(t, f.createArgs(filepath.Join(f.dir, "out-"+name+".json"), "0.1.0-rc.1", buildRunID)...)
		})
	}
}

func TestBinaryFileValidation(t *testing.T) {
	valid := []string{"cloudflared-linux-amd64", "a", "binary_01.bin"}
	for _, s := range valid {
		if !validBinaryFile(s) {
			t.Fatalf("validBinaryFile(%q)=false want true", s)
		}
	}
	invalid := []string{"", ".", "..", "a b", "a\tb", "a\nb", "a/b", "a\\b", strings.Repeat("a", 256), "a\x00b"}
	for _, s := range invalid {
		if validBinaryFile(s) {
			t.Fatalf("validBinaryFile(%q)=true want false", s)
		}
	}
}

func TestImageRepositoryValidation(t *testing.T) {
	valid := []string{
		"ghcr.io/example/repo",
		"ghcr.io/example/repo/sub-dir",
		"ghcr.io/example/repo.v1",
		"ghcr.io/example/repo__name",
		"localhost:5000/example/repo",
		"registry.example.com:443/org/repo",
		"[::1]:5000/example/repo",
		"[2001:db8::1]:5000/example/repo",
		"[2001:db8::1]/example/repo",
		"[::ffff:192.0.2.1]:65535/example/repo",
		"cloudflare/cloudflared",
		"repo",
	}
	for _, s := range valid {
		if !validImageRepository(s) {
			t.Fatalf("validImageRepository(%q)=false want true", s)
		}
	}
	invalid := []string{
		"", "ghcr.io", "ghcr.io/owner",
		"ghcr.io/Example/repo", "GHCR.io/example/repo",
		"ghcr.io/example/.repo", "ghcr.io/example/repo.",
		"ghcr.io/example/-repo", "ghcr.io/example/repo-",
		"ghcr.io/example/_repo", "ghcr.io/example/repo_",
		"ghcr.io/example/a..b", "ghcr.io//example/repo",
		"/ghcr.io/example/repo", "ghcr.io/example/repo/",
		"https://ghcr.io/example/repo", "ghcr.io/example/repo:tag",
		"registry.example.com:0/example/repo", "registry.example.com:99999/example/repo",
		"registry.example.com:port/example/repo", "registry.example.com:/example/repo",
		"registry..example.com/example/repo", "-registry.example.com/example/repo",
		"ghcr.io/example/repo with space",
		"[::1/example/repo", "[gggg::1]:5000/example/repo",
		"[127.0.0.1]:5000/example/repo", "[::1]extra/example/repo",
		"[::1]:0/example/repo", "[::1]:65536/example/repo",
		"[::1]:port/example/repo", "[::1]:/example/repo",
		"::1:5000/example/repo",
	}
	for _, s := range invalid {
		if validImageRepository(s) {
			t.Fatalf("validImageRepository(%q)=true want false", s)
		}
	}

	digest := "sha256:" + strings.Repeat("a", 64)
	if !validImageReference("ghcr.io/example/repo@" + digest) {
		t.Fatalf("valid image reference rejected")
	}
	if validImageReference("ghcr.io/Example/repo@" + digest) {
		t.Fatalf("uppercase image reference accepted")
	}
	if validLatestReference("ghcr.io/example/repo:latest") != true {
		t.Fatalf("valid latest reference rejected")
	}
	if validLatestReference("ghcr.io/Example/repo:latest") {
		t.Fatalf("uppercase latest reference accepted")
	}
	if !validFormalTagReference("ghcr.io/example/repo:v0.1.0", "v0.1.0") {
		t.Fatalf("valid formal tag reference rejected")
	}
	if validFormalTagReference("ghcr.io/Example/repo:v0.1.0", "v0.1.0") {
		t.Fatalf("uppercase formal tag reference accepted")
	}
	if validTagRef("ghcr.io/Example/repo:test") {
		t.Fatalf("uppercase image tag reference accepted")
	}
}

func TestIdentityCanonicalVectorAndTampering(t *testing.T) {
	commitA := strings.Repeat("a", 40)
	commitB := strings.Repeat("b", 40)
	c64 := strings.Repeat("c", 64)
	d64 := strings.Repeat("d", 64)
	e64 := strings.Repeat("e", 64)
	f64 := strings.Repeat("f", 64)
	id := Identity{
		Project:          ProjectIdentity{Version: "0.1.0", Repository: "example/repo", Commit: commitA},
		CandidateVersion: "0.1.0-rc.1",
		Upstream:         UpstreamIdentity{Tag: "2026.12.2", Commit: commitB},
		GoVersion:        "go1.27.5",
		Platform:         "linux/amd64",
		Manifest:         ManifestIdentity{File: "build-manifest.json", Version: "build-input-manifest-v2", SHA256: c64},
		Binary:           BinaryIdentity{File: "cloudflared-linux-amd64", SHA256: d64, Size: 123},
		Image: ImageIdentity{
			Digest:       "sha256:" + e64,
			Reference:    "ghcr.io/example/repo@sha256:" + e64,
			ConfigDigest: "sha256:" + f64,
		},
	}
	want := `{"project":{"version":"0.1.0","repository":"example/repo","commit":"` + commitA +
		`"},"candidate_version":"0.1.0-rc.1","upstream":{"tag":"2026.12.2","commit":"` + commitB +
		`"},"go_version":"go1.27.5","platform":"linux/amd64","manifest":{"file":"build-manifest.json","version":"build-input-manifest-v2","sha256":"` + c64 +
		`"},"binary":{"file":"cloudflared-linux-amd64","sha256":"` + d64 + `","size":123},"image":{"digest":"sha256:` + e64 +
		`","reference":"ghcr.io/example/repo@sha256:` + e64 + `","config_digest":"sha256:` + f64 + `"}}`
	if got := string(canonicalIdentityBytes(id)); got != want {
		t.Fatalf("canonical identity bytes mismatch:\n got=%s\nwant=%s", got, want)
	}
	const wantSHA = "c206e99a384e1addfb15c00d47469a5cbdb6bb5ec0c213850834b8ac3cc83fc0"
	if got := identitySHA(id); got != wantSHA {
		t.Fatalf("identitySHA=%s want %s", got, wantSHA)
	}

	useClock(t)
	f := newFixture(t)
	built := filepath.Join(f.dir, "built.json")
	f.createRecord(t, built)
	raw, err := os.ReadFile(built)
	if err != nil {
		t.Fatal(err)
	}

	reordered := strings.Replace(string(raw),
		"      \"version\": \"0.1.0\",\n      \"repository\": \"example/repo\",",
		"      \"repository\": \"example/repo\",\n      \"version\": \"0.1.0\",", 1)
	if reordered == string(raw) {
		t.Fatal("test setup failed to reorder identity keys")
	}
	reorderedPath := filepath.Join(f.dir, "reordered.json")
	writeRawFile(t, reorderedPath, reordered)
	f.verifyRecordOnly(t, reorderedPath)

	badSHA := strings.Replace(string(raw), identitySHA(loadRecord(t, built).Identity),
		strings.Repeat("0", 64), 1)
	badSHAPath := filepath.Join(f.dir, "bad-sha-record.json")
	writeRawFile(t, badSHAPath, badSHA)
	mustFailWith(t, "identity_sha256 does not match", "verify", "-record", badSHAPath)

	tampered := strings.Replace(string(raw), commitA, strings.Repeat("9", 40), 1)
	tamperedPath := filepath.Join(f.dir, "tampered.json")
	writeRawFile(t, tamperedPath, tampered)
	mustFailWith(t, "identity_sha256 does not match", "verify", "-record", tamperedPath)

	// A self-consistent but different identity passes record-only verification
	// and is rejected once assets are verified.
	rec := loadRecord(t, built)
	rec.Identity.Project.Commit = strings.Repeat("9", 40)
	rec.IdentitySHA256 = identitySHA(rec.Identity)
	driftPath := filepath.Join(f.dir, "drift.json")
	writeRecord(t, driftPath, rec)
	f.verifyRecordOnly(t, driftPath)
	mustFailWith(t, "does not match verified assets", f.verifyArgs(driftPath)...)
}

func TestCreateTargetExistsAndNoOutputOnFailure(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	existing := filepath.Join(f.dir, "existing.json")
	writeRawFile(t, existing, "keep-me")
	mustFail(t, f.createArgs(existing, "0.1.0-rc.1", buildRunID)...)
	data, err := os.ReadFile(existing)
	if err != nil || string(data) != "keep-me" {
		t.Fatalf("existing target modified: %q %v", data, err)
	}

	link := filepath.Join(f.dir, "dangling.json")
	if err := os.Symlink(filepath.Join(f.dir, "missing-target"), link); err != nil {
		t.Fatal(err)
	}
	mustFail(t, f.createArgs(link, "0.1.0-rc.1", buildRunID)...)
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("dangling symlink target was replaced: %v %v", info, err)
	}

	failOut := filepath.Join(f.dir, "no-output.json")
	mustFail(t, f.createArgs(failOut, "0.1.0-rc.0", buildRunID)...)
	if fileExists(failOut) {
		t.Fatalf("output file created on validation failure")
	}

	built := filepath.Join(f.dir, "candidate-record-v2.json")
	f.createRecord(t, built)
}

func TestCandidateRecordV2VerificationAndStrictJSON(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	built := filepath.Join(f.dir, "candidate-record-v2.json")
	f.createRecord(t, built)
	base := loadRecord(t, built)

	cases := []struct {
		name   string
		mutate func(*CandidateRecordV2)
		want   string
	}{
		{"record-version", func(rec *CandidateRecordV2) { rec.RecordVersion = "candidate-record-v0" }, "record_version must be candidate-record-v2"},
		{"created-at-invalid", func(rec *CandidateRecordV2) { rec.CreatedAt = "not-a-time" }, "created_at must be RFC3339 UTC"},
		{"created-at-non-utc", func(rec *CandidateRecordV2) { rec.CreatedAt = "2026-12-19T00:00:00+00:00" }, "created_at must be RFC3339 UTC"},
		{"identity-sha-mismatch", func(rec *CandidateRecordV2) { rec.IdentitySHA256 = strings.Repeat("0", 64) }, "identity_sha256 does not match"},
		{"identity-commit-tamper", func(rec *CandidateRecordV2) { rec.Identity.Project.Commit = strings.Repeat("9", 40) }, "identity_sha256 does not match"},
		{"verification-result", func(rec *CandidateRecordV2) { rec.Verification.Result = "failed" }, "verification.result must be passed"},
		{"verification-summary-empty", func(rec *CandidateRecordV2) { rec.Verification.Summary = " " }, "verification.summary is invalid"},
		{"verification-summary-too-long", func(rec *CandidateRecordV2) { rec.Verification.Summary = strings.Repeat("a", 513) }, "verification.summary is invalid"},
		{"verification-run-missing", func(rec *CandidateRecordV2) { rec.Verification.WorkflowRunID = "" }, "verification.workflow_run_id is invalid"},
		{"verification-run-invalid", func(rec *CandidateRecordV2) { rec.Verification.WorkflowRunID = "bad run" }, "verification.workflow_run_id is invalid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := base
			tc.mutate(&rec)
			path := filepath.Join(f.dir, "invalid-"+tc.name+".json")
			writeRecord(t, path, rec)
			mustFailWith(t, tc.want, "verify", "-record", path)
		})
	}
}

func TestStrictRecordJSONRejections(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	built := filepath.Join(f.dir, "candidate-record-v2.json")
	f.createRecord(t, built)
	rawBytes, err := os.ReadFile(built)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(rawBytes)
	cases := map[string]string{
		"top-duplicate": strings.Replace(raw, `"record_version": "candidate-record-v2",`,
			`"record_version": "candidate-record-v2",`+"\n  \"record_version\": \"candidate-record-v2\",", 1),
		"nested-duplicate": strings.Replace(raw, `"result": "passed",`,
			`"result": "passed",`+"\n    \"result\": \"passed\",", 1),
		"nested-identity-duplicate": strings.Replace(raw, `"version": "0.1.0",`,
			`"version": "0.1.0",`+"\n      \"version\": \"0.1.0\",", 1),
		"case-alias": strings.Replace(raw, `"identity_sha256":`, `"Identity_SHA256":`, 1),
		"unknown-field": strings.Replace(raw, `"record_version": "candidate-record-v2",`,
			`"record_version": "candidate-record-v2",`+"\n  \"unknown\": 1,", 1),
		"null-value":     strings.Replace(raw, `"result": "passed"`, `"result": null`, 1),
		"trailing-data":  raw + "{}\n",
		"old-version":    strings.Replace(raw, `"record_version": "candidate-record-v2"`, `"record_version": "candidate-record-v1"`, 1),
		"status-field":   strings.Replace(raw, `"record_version": "candidate-record-v2",`, `"record_version": "candidate-record-v2",`+"\n  \"status\": \"verified\",", 1),
		"history-field":  strings.Replace(raw, `"record_version": "candidate-record-v2",`, `"record_version": "candidate-record-v2",`+"\n  \"status_history\": [],", 1),
		"approval-field": strings.Replace(raw, `"record_version": "candidate-record-v2",`, `"record_version": "candidate-record-v2",`+"\n  \"approval\": {},", 1),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(f.dir, "strict-"+name+".json")
			writeRawFile(t, path, content)
			mustFail(t, "verify", "-record", path)
		})
	}
	invalidUTF8 := filepath.Join(f.dir, "invalid-utf8.json")
	writeRawBytes(t, invalidUTF8, append(append([]byte(nil), rawBytes...), 0xff))
	mustFail(t, "verify", "-record", invalidUTF8)
}

func TestCLIExitCodesAndNoOverwrite(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	var out, errBuf bytes.Buffer
	if code := run(nil, &out, &errBuf); code == 0 {
		t.Fatalf("missing command must exit non-zero")
	}
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"nope"}, &out, &errBuf); code == 0 {
		t.Fatalf("unknown command must exit non-zero")
	}
	for _, removed := range []string{"transition", "verify-recovery-chain", "verify-completion"} {
		out.Reset()
		errBuf.Reset()
		if code := run([]string{removed}, &out, &errBuf); code == 0 {
			t.Fatalf("removed command %q must exit non-zero", removed)
		}
	}
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"verify", "-record", filepath.Join(f.dir, "missing.json")}, &out, &errBuf); code == 0 {
		t.Fatalf("missing record must exit non-zero")
	}
	if out.Len() != 0 {
		t.Fatalf("failed CLI wrote stdout: %q", out.String())
	}

	built := filepath.Join(f.dir, "candidate-record-v2.json")
	f.createRecord(t, built)
	builtBytes, err := os.ReadFile(built)
	if err != nil {
		t.Fatal(err)
	}
	mustFail(t, f.createArgs(built, "0.1.0-rc.1", buildRunID)...)
	afterBytes, err := os.ReadFile(built)
	if err != nil || string(afterBytes) != string(builtBytes) {
		t.Fatalf("source record changed after rejected create")
	}
}

func TestProjectImageRepositoryMapping(t *testing.T) {
	valid := map[string]string{
		"example/repo":             "ghcr.io/example/repo",
		"Example/Repo":             "ghcr.io/example/repo",
		"aaro-n/cloudflared-cache": "ghcr.io/aaro-n/cloudflared-cache",
		"Example/repo.v1":          "ghcr.io/example/repo.v1",
	}
	for project, want := range valid {
		got, ok := expectedProjectImageRepository(project)
		if !ok || got != want {
			t.Fatalf("expectedProjectImageRepository(%q)=%q,%v want %q,true", project, got, ok, want)
		}
	}
	invalid := []string{
		"", "repo", "example/repo/extra", "/example/repo", "example/",
		"example/.repo", "example/repo_", "example/repo?x", "example repo/repo",
	}
	for _, project := range invalid {
		if got, ok := expectedProjectImageRepository(project); ok {
			t.Fatalf("expectedProjectImageRepository(%q)=%q,true want false", project, got)
		}
	}
}

func TestVerifyRecordRejectsImageRepositoryMismatch(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	built := filepath.Join(f.dir, "built.json")
	f.createRecord(t, built)
	for _, repo := range []string{
		"ghcr.io/other/repo",
		"ghcr.io/example/other",
		"registry.example.com/example/repo",
	} {
		t.Run(repo, func(t *testing.T) {
			rec := loadRecord(t, built)
			rec.Identity.Image.Reference = repo + "@" + rec.Identity.Image.Digest
			rec.IdentitySHA256 = identitySHA(rec.Identity)
			path := filepath.Join(t.TempDir(), "tampered.json")
			writeRecord(t, path, rec)
			mustFailWith(t, "identity image.reference repository does not match project.repository",
				"verify", "-record", path)
		})
	}
}
