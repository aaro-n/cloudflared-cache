package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func init() {
	registerCLICommand("retag-formal", cmdRetagFormal)
	registerCLICommand("update-latest", cmdUpdateLatest)
	registerCLICommand("verify-published-latest", cmdVerifyPublishedLatest)
	registerCLICommand("write-release-assets", cmdWriteReleaseAssets)
	registerCLICommand("validate-release-assets", cmdValidateReleaseAssets)
	registerCLICommand("validate-recover-release-assets", cmdValidateRecoverReleaseAssets)
	registerCLICommand("merge-release-draft-assets", cmdMergeReleaseDraftAssets)
	registerCLICommand("merge-recover-release-draft-assets", cmdMergeRecoverReleaseDraftAssets)
	registerCLICommand("write-pre-release-git-tag-audit", cmdWritePreReleaseGitTagAudit)
	registerCLICommand("write-post-release-git-tag-audit", cmdWritePostReleaseGitTagAudit)
}

func readRequiredFile(path, flagName string) ([]byte, error) {
	if path == "" {
		return nil, fmt.Errorf("-%s is required", flagName)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read -%s %s: %w", flagName, path, err)
	}
	return data, nil
}

func writeRetagResult(stdout io.Writer, result ExactDigestRetagResult) error {
	_, err := fmt.Fprintf(stdout,
		"target_reference=%s\ntarget_digest_before=%s\ntarget_digest_after=%s\ntarget_preexisting=%t\nalready_pointed=%t\ntarget_tag_written=%t\n",
		result.TargetReference, result.TargetDigestBefore, result.TargetDigestAfter,
		result.TargetPreexisting, result.AlreadyPointed, result.TargetTagWritten,
	)
	return err
}

func cmdRetagFormal(args []string, stdout, stderr io.Writer) error {
	var source, target, digest string
	fs := newFlagSet("retag-formal", stderr)
	fs.StringVar(&source, "source", "", "candidate digest reference <repository>@sha256:<digest>")
	fs.StringVar(&target, "target", "", "formal image tag reference <repository>:v<project.version>")
	fs.StringVar(&digest, "digest", "", "expected candidate digest sha256:<hex>")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	for _, r := range []struct{ name, value string }{
		{"source", source}, {"target", target}, {"digest", digest},
	} {
		if r.value == "" {
			return fmt.Errorf("-%s is required", r.name)
		}
	}
	result, err := RetagFormalImageTag(newRemoteRegistry(), source, target, digest)
	if err != nil {
		return err
	}
	return writeRetagResult(stdout, result)
}

func cmdUpdateLatest(args []string, stdout, stderr io.Writer) error {
	var source, latest, digest, candidateVersion string
	fs := newFlagSet("update-latest", stderr)
	fs.StringVar(&source, "source", "", "candidate digest reference <repository>@sha256:<digest>")
	fs.StringVar(&latest, "latest", "", "latest image tag reference <repository>:latest")
	fs.StringVar(&digest, "digest", "", "expected candidate digest sha256:<hex>")
	fs.StringVar(&candidateVersion, "candidate-version", "", "project version x.y.z used to refuse rolling latest back")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	for _, r := range []struct{ name, value string }{
		{"source", source}, {"latest", latest}, {"digest", digest},
	} {
		if r.value == "" {
			return fmt.Errorf("-%s is required", r.name)
		}
	}
	result, err := UpdateLatestImageTagGuarded(newRemoteRegistry(), source, latest, digest, candidateVersion)
	if err != nil {
		return err
	}
	if result.NewerReleaseTag != "" {
		if _, err := fmt.Fprintf(stdout, "newer_release_tag=%s\n", result.NewerReleaseTag); err != nil {
			return err
		}
	}
	return writeRetagResult(stdout, result)
}

func cmdVerifyPublishedLatest(args []string, stdout, stderr io.Writer) error {
	var source, latest, digest, candidateVersion string
	fs := newFlagSet("verify-published-latest", stderr)
	fs.StringVar(&source, "source", "", "candidate digest reference <repository>@sha256:<digest>")
	fs.StringVar(&latest, "latest", "", "latest image tag reference <repository>:latest")
	fs.StringVar(&digest, "digest", "", "expected candidate digest sha256:<hex>")
	fs.StringVar(&candidateVersion, "candidate-version", "", "project version x.y.z for newer-release ordering")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	for _, r := range []struct{ name, value string }{
		{"source", source}, {"latest", latest}, {"digest", digest}, {"candidate-version", candidateVersion},
	} {
		if r.value == "" {
			return fmt.Errorf("-%s is required", r.name)
		}
	}
	result, err := VerifyPublishedLatestImageTag(newRemoteRegistry(), source, latest, digest, candidateVersion)
	if err != nil {
		return err
	}
	if result.NewerReleaseTag != "" {
		if _, err := fmt.Fprintf(stdout, "newer_release_tag=%s\n", result.NewerReleaseTag); err != nil {
			return err
		}
	}
	return writeRetagResult(stdout, result)
}

func cmdWriteReleaseAssets(args []string, stdout, stderr io.Writer) error {
	var candidateRecordPath, buildManifestPath, auditPath, runID, outDir string
	fs := newFlagSet("write-release-assets", stderr)
	fs.StringVar(&candidateRecordPath, "candidate-record", "", "candidate-record-v2 path")
	fs.StringVar(&buildManifestPath, "build-manifest", "", "internal build-manifest.json path")
	fs.StringVar(&auditPath, "git-tag-audit", "", "pre-release git project tag audit path")
	fs.StringVar(&runID, "run-id", "", "publication workflow run identifier")
	fs.StringVar(&outDir, "out-dir", "", "output directory for the frozen release assets")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if outDir == "" {
		return errors.New("-out-dir is required")
	}
	candidateRecordRaw, err := readRequiredFile(candidateRecordPath, "candidate-record")
	if err != nil {
		return err
	}
	manifestRaw, err := readRequiredFile(buildManifestPath, "build-manifest")
	if err != nil {
		return err
	}
	auditRaw, err := readRequiredFile(auditPath, "git-tag-audit")
	if err != nil {
		return err
	}
	files, err := BuildReleasePreReleaseAssets(ReleasePreReleaseAssetInput{
		CandidateRecordRaw:       candidateRecordRaw,
		BuildManifestRaw:         manifestRaw,
		PreReleaseGitTagAuditRaw: auditRaw,
		WorkflowRunID:            runID,
	})
	if err != nil {
		return err
	}
	return WriteReleasePreReleaseAssets(outDir, files, manifestRaw, runID)
}

func readReleaseAssetDir(dir string) ([]EvidenceBundleFile, error) {
	if dir == "" {
		return nil, errors.New("release asset directory is required")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read release asset directory %s: %w", dir, err)
	}
	files := make([]EvidenceBundleFile, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return nil, fmt.Errorf("stat release asset %s: %w", entry.Name(), err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("release asset %q is not a regular file", entry.Name())
		}
		content, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("read release asset %s: %w", entry.Name(), err)
		}
		files = append(files, EvidenceBundleFile{Path: entry.Name(), Content: content})
	}
	return files, nil
}

func validateReleaseAssetsCLI(args []string, stderr io.Writer, recover bool, name string) error {
	var dir, buildManifestPath, runID string
	fs := newFlagSet(name, stderr)
	fs.StringVar(&dir, "dir", "", "release asset directory")
	fs.StringVar(&buildManifestPath, "build-manifest", "", "internal build-manifest.json path")
	fs.StringVar(&runID, "run-id", "", "workflow run identifier")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if dir == "" {
		return errors.New("-dir is required")
	}
	manifestRaw, err := readRequiredFile(buildManifestPath, "build-manifest")
	if err != nil {
		return err
	}
	files, err := readReleaseAssetDir(dir)
	if err != nil {
		return err
	}
	if recover {
		return ValidateRecoverReleasePreReleaseAssets(files, manifestRaw, runID)
	}
	return ValidateReleasePreReleaseAssets(files, manifestRaw, runID)
}

func cmdValidateReleaseAssets(args []string, stdout, stderr io.Writer) error {
	return validateReleaseAssetsCLI(args, stderr, false, "validate-release-assets")
}

func cmdValidateRecoverReleaseAssets(args []string, stdout, stderr io.Writer) error {
	return validateReleaseAssetsCLI(args, stderr, true, "validate-recover-release-assets")
}

type draftAssetMergeOutput struct {
	ExistingNames []string `json:"existing_names"`
	MissingNames  []string `json:"missing_names"`
}

func mergeReleaseDraftAssetsCLI(args []string, stdout, stderr io.Writer, recover bool, name string) error {
	var draftDir, candidateRecordPath, buildManifestPath, auditPath, runID, outDir string
	fs := newFlagSet(name, stderr)
	fs.StringVar(&draftDir, "draft-dir", "", "existing Draft release asset directory")
	fs.StringVar(&candidateRecordPath, "candidate-record", "", "candidate-record-v2 path")
	fs.StringVar(&buildManifestPath, "build-manifest", "", "internal build-manifest.json path")
	fs.StringVar(&auditPath, "git-tag-audit", "", "pre-release git project tag audit path (required only when the Draft lacks the audit asset)")
	fs.StringVar(&runID, "run-id", "", "current Promote/Recover workflow run identifier")
	fs.StringVar(&outDir, "out-dir", "", "output directory for missing verified assets")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if draftDir == "" {
		return errors.New("-draft-dir is required")
	}
	if outDir == "" {
		return errors.New("-out-dir is required")
	}
	existing, err := readReleaseAssetDir(draftDir)
	if err != nil {
		return err
	}
	candidateRecordRaw, err := readRequiredFile(candidateRecordPath, "candidate-record")
	if err != nil {
		return err
	}
	manifestRaw, err := readRequiredFile(buildManifestPath, "build-manifest")
	if err != nil {
		return err
	}
	var auditRaw []byte
	if auditPath != "" {
		auditRaw, err = readRequiredFile(auditPath, "git-tag-audit")
		if err != nil {
			return err
		}
	}
	in := ReleasePreReleaseDraftInput{
		CandidateRecordRaw:       candidateRecordRaw,
		InternalBuildManifestRaw: manifestRaw,
		PreReleaseGitTagAuditRaw: auditRaw,
		WorkflowRunID:            runID,
	}
	var result ReleasePreReleaseDraftResult
	if recover {
		result, err = ValidateRecoverReleasePreReleaseDraftAssets(existing, in)
	} else {
		result, err = ValidateReleasePreReleaseDraftAssets(existing, in)
	}
	if err != nil {
		return err
	}
	targets := make([]string, 0, len(result.MissingNames))
	for _, assetName := range result.MissingNames {
		target := filepath.Join(outDir, assetName)
		if _, err := os.Lstat(target); err == nil {
			return fmt.Errorf("release asset already exists: %s", target)
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("stat release asset %s: %w", target, err)
		}
		targets = append(targets, target)
	}
	for i, target := range targets {
		content, ok := releaseAssetContent(result.Assets, result.MissingNames[i])
		if !ok {
			return fmt.Errorf("missing verified release asset %q", result.MissingNames[i])
		}
		if err := writeNewAtomic(target, content); err != nil {
			return fmt.Errorf("write missing release asset %s: %w", target, err)
		}
	}
	output := draftAssetMergeOutput{
		ExistingNames: append([]string{}, result.ExistingNames...),
		MissingNames:  append([]string{}, result.MissingNames...),
	}
	return json.NewEncoder(stdout).Encode(output)
}

func releaseAssetContent(files []EvidenceBundleFile, name string) ([]byte, bool) {
	for _, f := range files {
		if f.Path == name {
			return f.Content, true
		}
	}
	return nil, false
}

func cmdMergeReleaseDraftAssets(args []string, stdout, stderr io.Writer) error {
	return mergeReleaseDraftAssetsCLI(args, stdout, stderr, false, "merge-release-draft-assets")
}

func cmdMergeRecoverReleaseDraftAssets(args []string, stdout, stderr io.Writer) error {
	return mergeReleaseDraftAssetsCLI(args, stdout, stderr, true, "merge-recover-release-draft-assets")
}

func cmdWritePreReleaseGitTagAudit(args []string, stdout, stderr io.Writer) error {
	var candidateRecordPath, runID, resolvedCommit, checkedAt, result, out string
	fs := newFlagSet("write-pre-release-git-tag-audit", stderr)
	fs.StringVar(&candidateRecordPath, "candidate-record", "", "candidate-record-v2 path")
	fs.StringVar(&runID, "run-id", "", "publication workflow run identifier")
	fs.StringVar(&resolvedCommit, "resolved-commit", "", "resolved remote Git project tag commit")
	fs.StringVar(&checkedAt, "checked-at", "", "RFC3339 UTC verification time (default now)")
	fs.StringVar(&result, "result", "", "audit result: pending, passed or failed")
	fs.StringVar(&out, "out", "", "output audit record path")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if out == "" {
		return errors.New("-out is required")
	}
	rec, _, err := readCandidateRecordV2(candidateRecordPath)
	if err != nil {
		return err
	}
	if checkedAt == "" {
		checkedAt = formatRFC3339UTC(nowUTC())
	}
	audit, err := buildPreReleaseGitProjectTagAudit(rec.Identity, runID, resolvedCommit, checkedAt, result)
	if err != nil {
		return err
	}
	return writePreReleaseGitProjectTagAudit(out, audit, rec.Identity, runID)
}

func cmdWritePostReleaseGitTagAudit(args []string, stdout, stderr io.Writer) error {
	var candidateRecordPath, publicationRunID, verificationRunID, resolvedCommit, checkedAt, result, out string
	var releaseID int64
	fs := newFlagSet("write-post-release-git-tag-audit", stderr)
	fs.StringVar(&candidateRecordPath, "candidate-record", "", "candidate-record-v2 path")
	fs.StringVar(&publicationRunID, "publication-run-id", "", "original publication workflow run identifier")
	fs.StringVar(&verificationRunID, "verification-run-id", "", "post-release verification workflow run identifier")
	fs.Int64Var(&releaseID, "release-id", 0, "GitHub Release identifier")
	fs.StringVar(&resolvedCommit, "resolved-commit", "", "resolved remote Git project tag commit")
	fs.StringVar(&checkedAt, "checked-at", "", "RFC3339 UTC verification time (default now)")
	fs.StringVar(&result, "result", "", "audit result: pending, passed or failed")
	fs.StringVar(&out, "out", "", "output audit record path")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if out == "" {
		return errors.New("-out is required")
	}
	rec, _, err := readCandidateRecordV2(candidateRecordPath)
	if err != nil {
		return err
	}
	if checkedAt == "" {
		checkedAt = formatRFC3339UTC(nowUTC())
	}
	audit, err := buildPostReleaseGitProjectTagAudit(rec.Identity, publicationRunID, verificationRunID, releaseID, resolvedCommit, checkedAt, result)
	if err != nil {
		return err
	}
	return writePostReleaseGitProjectTagAudit(out, audit, rec.Identity, publicationRunID, verificationRunID)
}
