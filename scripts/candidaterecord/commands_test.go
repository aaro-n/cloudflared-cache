package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseAssetCLICommands(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	dir := filepath.Join(f.dir, "cli-release")
	newReleaseAssetFixture(t, f, dir)
	recordPath := filepath.Join(dir, "candidate-record-v2.json")
	auditPath := filepath.Join(dir, "git-project-tag-pre-release.json")

	outDir := filepath.Join(f.dir, "cli-release-out")
	mustOK(t, "write-release-assets",
		"-candidate-record", recordPath,
		"-build-manifest", f.manifest,
		"-git-tag-audit", auditPath,
		"-run-id", publishRunID,
		"-out-dir", outDir,
	)
	wantNames := []string{
		releaseAssetBuildManifestAlias,
		releaseAssetCandidateRecord,
		releaseAssetChecksums,
		releaseAssetPreReleaseGitTag,
	}
	if got := listDir(t, outDir); strings.Join(got, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("release asset files=%v want %v", got, wantNames)
	}
	mustOK(t, "validate-release-assets",
		"-dir", outDir,
		"-build-manifest", f.manifest,
		"-run-id", publishRunID,
	)
	mustOK(t, "validate-recover-release-assets",
		"-dir", outDir,
		"-build-manifest", f.manifest,
		"-run-id", recoveryRunID1,
	)

	tamperedDir := filepath.Join(f.dir, "cli-release-tampered")
	copyReleaseAssets(t, outDir, tamperedDir, wantNames...)
	tampered := filepath.Join(tamperedDir, releaseAssetCandidateRecord)
	original, err := os.ReadFile(tampered)
	if err != nil {
		t.Fatal(err)
	}
	writeRawBytes(t, tampered, append(original, '\n'))
	mustFail(t, "validate-release-assets",
		"-dir", tamperedDir,
		"-build-manifest", f.manifest,
		"-run-id", publishRunID,
	)

	partialDir := filepath.Join(f.dir, "cli-draft-partial")
	copyReleaseAssets(t, outDir, partialDir, releaseAssetBuildManifestAlias, releaseAssetCandidateRecord)
	mergeOut := filepath.Join(f.dir, "cli-draft-merge-out")
	out := mustOK(t, "merge-release-draft-assets",
		"-draft-dir", partialDir,
		"-candidate-record", recordPath,
		"-build-manifest", f.manifest,
		"-git-tag-audit", auditPath,
		"-run-id", publishRunID,
		"-out-dir", mergeOut,
	)
	var merge draftAssetMergeOutput
	if err := json.Unmarshal([]byte(out), &merge); err != nil {
		t.Fatalf("parse merge output %q: %v", out, err)
	}
	if strings.Join(merge.ExistingNames, ",") != releaseAssetBuildManifestAlias+","+releaseAssetCandidateRecord {
		t.Fatalf("existing names=%v", merge.ExistingNames)
	}
	if strings.Join(merge.MissingNames, ",") != releaseAssetPreReleaseGitTag+","+releaseAssetChecksums {
		t.Fatalf("missing names=%v", merge.MissingNames)
	}
	for _, name := range merge.MissingNames {
		got, err := os.ReadFile(filepath.Join(mergeOut, name))
		if err != nil {
			t.Fatalf("missing asset %s not written: %v", name, err)
		}
		want, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("merged asset %s differs from verified expected bytes", name)
		}
	}

	recoverDraft := filepath.Join(f.dir, "cli-draft-recover")
	copyReleaseAssets(t, outDir, recoverDraft, releaseAssetBuildManifestAlias, releaseAssetCandidateRecord, releaseAssetPreReleaseGitTag)

	// A normal Promote with a reused audit from a different run must fail closed.
	mustFail(t, "merge-release-draft-assets",
		"-draft-dir", recoverDraft,
		"-candidate-record", recordPath,
		"-build-manifest", f.manifest,
		"-run-id", recoveryRunID1,
		"-out-dir", filepath.Join(f.dir, "cli-draft-normal-out"),
	)

	unknownDraft := filepath.Join(f.dir, "cli-draft-unknown")
	copyReleaseAssets(t, outDir, unknownDraft, wantNames...)
	writeRawString(t, filepath.Join(unknownDraft, "promotion-proof-v1.json"), "{}")
	mustFail(t, "merge-release-draft-assets",
		"-draft-dir", unknownDraft,
		"-candidate-record", recordPath,
		"-build-manifest", f.manifest,
		"-git-tag-audit", auditPath,
		"-run-id", publishRunID,
		"-out-dir", filepath.Join(f.dir, "cli-draft-unknown-out"),
	)
}

func copyReleaseAssets(t *testing.T, srcDir, dstDir string, names ...string) {
	t.Helper()
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(srcDir, name))
		if err != nil {
			t.Fatalf("read fixture asset %s: %v", name, err)
		}
		writeRawBytes(t, filepath.Join(dstDir, name), data)
	}
}

func writeRawString(t *testing.T, path, content string) {
	t.Helper()
	writeRawBytes(t, path, []byte(content))
}

func TestReleaseAssetCLICommandsDraftAndWrite(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	dir := filepath.Join(f.dir, "cli-release-2")
	newReleaseAssetFixture(t, f, dir)
	recordPath := filepath.Join(dir, "candidate-record-v2.json")
	auditPath := filepath.Join(dir, "git-project-tag-pre-release.json")

	// Writing into an existing asset directory fails closed and changes nothing.
	existingDir := filepath.Join(f.dir, "cli-existing")
	writeRawString(t, filepath.Join(existingDir, releaseAssetCandidateRecord), "keep-me")
	mustFail(t, "write-release-assets",
		"-candidate-record", recordPath,
		"-build-manifest", f.manifest,
		"-git-tag-audit", auditPath,
		"-run-id", publishRunID,
		"-out-dir", existingDir,
	)
	got, err := os.ReadFile(filepath.Join(existingDir, releaseAssetCandidateRecord))
	if err != nil || string(got) != "keep-me" {
		t.Fatalf("existing asset modified: %q %v", got, err)
	}

	// Recover draft merge with existing audit authored by the original run.
	originalAudit, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	recoverDraft := filepath.Join(f.dir, "cli-draft-recover-existing-audit")
	writeRawBytes(t, filepath.Join(recoverDraft, releaseAssetBuildManifestAlias), rfManifestBytes(t, f))
	writeRawBytes(t, filepath.Join(recoverDraft, releaseAssetCandidateRecord), rfRecordBytes(t, recordPath))
	writeRawBytes(t, filepath.Join(recoverDraft, releaseAssetPreReleaseGitTag), originalAudit)
	out := mustOK(t, "merge-recover-release-draft-assets",
		"-draft-dir", recoverDraft,
		"-candidate-record", recordPath,
		"-build-manifest", f.manifest,
		"-run-id", recoveryRunID1,
		"-out-dir", filepath.Join(f.dir, "cli-draft-recover-existing-out"),
	)
	var merge draftAssetMergeOutput
	if err := json.Unmarshal([]byte(out), &merge); err != nil {
		t.Fatal(err)
	}
	if strings.Join(merge.ExistingNames, ",") != releaseAssetBuildManifestAlias+","+releaseAssetCandidateRecord+","+releaseAssetPreReleaseGitTag {
		t.Fatalf("existing names=%v", merge.ExistingNames)
	}
	if strings.Join(merge.MissingNames, ",") != releaseAssetChecksums {
		t.Fatalf("missing names=%v", merge.MissingNames)
	}
}

func rfManifestBytes(t *testing.T, f *fixture) []byte {
	t.Helper()
	data, err := os.ReadFile(f.manifest)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func rfRecordBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestGitTagAuditCLICommands(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	recordPath := filepath.Join(f.dir, "candidate-record-v2.json")
	f.createRecord(t, recordPath)
	rec := loadRecord(t, recordPath)

	prePath := filepath.Join(f.dir, "pre-audit.json")
	mustOK(t, "write-pre-release-git-tag-audit",
		"-candidate-record", recordPath,
		"-run-id", publishRunID,
		"-resolved-commit", rec.Identity.Project.Commit,
		"-result", tagAuditPassed,
		"-out", prePath,
	)
	pre, err := readGitProjectTagVerification(prePath)
	if err != nil {
		t.Fatalf("read pre-release audit: %v", err)
	}
	if err := validatePreReleaseGitProjectTagAudit(pre, rec.Identity, publishRunID); err != nil {
		t.Fatalf("pre-release audit invalid: %v", err)
	}
	mustFail(t, "write-pre-release-git-tag-audit",
		"-candidate-record", recordPath,
		"-run-id", "bad run",
		"-resolved-commit", rec.Identity.Project.Commit,
		"-result", tagAuditPassed,
		"-out", filepath.Join(f.dir, "pre-bad.json"),
	)

	postPath := filepath.Join(f.dir, "post-audit.json")
	mustOK(t, "write-post-release-git-tag-audit",
		"-candidate-record", recordPath,
		"-publication-run-id", publishRunID,
		"-verification-run-id", verifyRunID,
		"-release-id", "42",
		"-resolved-commit", rec.Identity.Project.Commit,
		"-result", tagAuditPassed,
		"-out", postPath,
	)
	post, err := readGitProjectTagVerification(postPath)
	if err != nil {
		t.Fatalf("read post-release audit: %v", err)
	}
	if err := validatePostReleaseGitProjectTagAudit(post, rec.Identity, publishRunID, verifyRunID); err != nil {
		t.Fatalf("post-release audit invalid: %v", err)
	}
}

func TestRetagCLICommandsAgainstFakeRegistry(t *testing.T) {
	host := newLocalTestRegistry(t)
	repo := host + "/ns/repo"
	digest := pushTestImage(t, repo+":src")
	sourceRef := repo + "@" + digest

	out := mustOK(t, "retag-formal",
		"-source", sourceRef,
		"-target", repo+":v0.1.0",
		"-digest", digest,
	)
	if !strings.Contains(out, "target_digest_after="+digest) || !strings.Contains(out, "target_tag_written=true") {
		t.Fatalf("unexpected retag-formal output %q", out)
	}
	if got, err := newRemoteRegistry().ResolveDigest(repo + ":v0.1.0"); err != nil || got != digest {
		t.Fatalf("formal tag digest=%q err=%v want %q", got, err, digest)
	}

	latestOut := mustOK(t, "update-latest",
		"-source", sourceRef,
		"-latest", repo+":latest",
		"-digest", digest,
	)
	if !strings.Contains(latestOut, "target_digest_after="+digest) {
		t.Fatalf("unexpected update-latest output %q", latestOut)
	}
	if got, err := newRemoteRegistry().ResolveDigest(repo + ":latest"); err != nil || got != digest {
		t.Fatalf("latest digest=%q err=%v want %q", got, err, digest)
	}

	conflictDigest := pushTestImage(t, repo+":other-src")
	mustOK(t, "update-latest",
		"-source", repo+"@"+conflictDigest,
		"-latest", repo+":conflict",
		"-digest", conflictDigest,
	)
	mustFailWith(t, ErrRetagTargetConflict.Error(), "retag-formal",
		"-source", sourceRef,
		"-target", repo+":conflict",
		"-digest", digest,
	)
}
