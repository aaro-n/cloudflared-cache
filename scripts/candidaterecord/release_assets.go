package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	releaseAssetBuildManifestAlias = "build-input-manifest-v2.json"
	releaseAssetCandidateRecord    = candidateRecordFileV2
	releaseAssetPreReleaseGitTag   = "git-project-tag-pre-release.json"
	releaseAssetChecksums          = "checksums.sha256"
)

type ReleasePreReleaseAssetInput struct {
	CandidateRecordRaw       []byte
	BuildManifestRaw         []byte
	PreReleaseGitTagAuditRaw []byte
	WorkflowRunID            string
}

type ReleasePreReleaseDraftInput struct {
	CandidateRecordRaw       []byte
	InternalBuildManifestRaw []byte
	// PreReleaseGitTagAuditRaw is used only when the Draft is missing the
	// pre-release git tag audit asset. Existing audit bytes are validated and
	// reused unchanged instead of being rebuilt or overwritten.
	PreReleaseGitTagAuditRaw []byte
	// WorkflowRunID is the current Promote/Recover run ID. An existing reused
	// audit keeps its original workflow_run_id; a supplied missing audit must
	// bind WorkflowRunID.
	WorkflowRunID string
}

type ReleasePreReleaseDraftResult struct {
	Assets        []EvidenceBundleFile
	ExistingNames []string
	MissingNames  []string
}

func validateReleasePreReleaseRaw(in ReleasePreReleaseAssetInput, internalBuildManifestRaw []byte) error {
	return validateReleasePreReleaseRawMode(in, internalBuildManifestRaw, false)
}

func validateReleasePreReleaseRawMode(in ReleasePreReleaseAssetInput, internalBuildManifestRaw []byte, reuseExistingAuditRunID bool) error {
	rec, err := decodeCandidateRecordV2(in.CandidateRecordRaw)
	if err != nil {
		return fmt.Errorf("release candidate record: %w", err)
	}
	if !validRunID(in.WorkflowRunID) {
		return errors.New("release publication workflow_run_id is invalid")
	}
	if len(in.BuildManifestRaw) == 0 || len(internalBuildManifestRaw) == 0 {
		return errors.New("internal build manifest bytes are required")
	}
	if !bytes.Equal(in.BuildManifestRaw, internalBuildManifestRaw) {
		return errors.New("build-input-manifest-v2 alias does not match internal build manifest bytes")
	}
	var manifest Manifest
	if err := decodeStrict(in.BuildManifestRaw, manifestJSONKeys, &manifest); err != nil {
		return fmt.Errorf("release build manifest: %w", err)
	}
	if err := validateManifest(manifest); err != nil {
		return fmt.Errorf("release build manifest: %w", err)
	}
	if sha256Hex(in.BuildManifestRaw) != rec.Identity.Manifest.SHA256 {
		return errors.New("release build manifest digest does not match candidate identity manifest.sha256")
	}
	audit, err := decodeGitProjectTagVerification(in.PreReleaseGitTagAuditRaw)
	if err != nil {
		return fmt.Errorf("release pre-release git tag audit: %w", err)
	}
	if reuseExistingAuditRunID {
		if err := validateReusedPreReleaseGitProjectTagAudit(audit, rec.Identity); err != nil {
			return err
		}
	} else if err := validatePreReleaseGitProjectTagAudit(audit, rec.Identity, in.WorkflowRunID); err != nil {
		return err
	}
	if audit.Result != tagAuditPassed {
		return errors.New("release pre-release git tag audit must be passed")
	}
	return nil
}

func buildReleaseChecksums(files []EvidenceBundleFile) (EvidenceBundleFile, error) {
	sorted := make([]EvidenceBundleFile, 0, len(files))
	for _, f := range files {
		if f.Path == releaseAssetChecksums {
			return EvidenceBundleFile{}, errors.New("release asset files must not already include checksums.sha256")
		}
		if validBundleFilePath(f.Path) == false || strings.ContainsAny(f.Path, " \t/\\") {
			return EvidenceBundleFile{}, fmt.Errorf("invalid release asset filename %q", f.Path)
		}
		sorted = append(sorted, f)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	var buf strings.Builder
	for _, f := range sorted {
		fmt.Fprintf(&buf, "%s  %s\n", sha256Hex(f.Content), f.Path)
	}
	return EvidenceBundleFile{Path: releaseAssetChecksums, Content: []byte(buf.String())}, nil
}

func parseChecksumsContent(data []byte) (map[string]string, error) {
	if len(data) == 0 {
		return nil, errors.New("checksums.sha256 is empty")
	}
	if bytes.ContainsRune(data, '\r') {
		return nil, errors.New("checksums.sha256 must use LF line endings")
	}
	text := strings.TrimSuffix(string(data), "\n")
	if text == "" {
		return nil, errors.New("checksums.sha256 is empty")
	}
	entries := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		if len(line) < 67 || line[64] != ' ' || line[65] != ' ' {
			return nil, fmt.Errorf("invalid checksums.sha256 line %q", line)
		}
		digest := line[:64]
		name := line[66:]
		if !isSHA(digest) {
			return nil, fmt.Errorf("invalid checksum digest for %q", name)
		}
		if name == "" || validBundleFilePath(name) == false || strings.ContainsAny(name, " \t/\\") {
			return nil, fmt.Errorf("invalid checksum filename %q", name)
		}
		if _, dup := entries[name]; dup {
			return nil, fmt.Errorf("duplicate checksum entry for %q", name)
		}
		entries[name] = digest
	}
	return entries, nil
}

func validateReleaseChecksums(files []EvidenceBundleFile) error {
	var checksumContent []byte
	haveChecksums := false
	others := map[string][]byte{}
	seen := map[string]bool{}
	for _, f := range files {
		if seen[f.Path] {
			return fmt.Errorf("duplicate release asset %q", f.Path)
		}
		seen[f.Path] = true
		if f.Path == releaseAssetChecksums {
			checksumContent = f.Content
			haveChecksums = true
			continue
		}
		others[f.Path] = f.Content
	}
	if !haveChecksums {
		return errors.New("checksums.sha256 is required")
	}
	entries, err := parseChecksumsContent(checksumContent)
	if err != nil {
		return err
	}
	if _, self := entries[releaseAssetChecksums]; self {
		return errors.New("checksums.sha256 must not contain itself")
	}
	if len(entries) != len(others) {
		return errors.New("checksums.sha256 must cover exactly all release assets except itself")
	}
	for name, content := range others {
		digest, ok := entries[name]
		if !ok {
			return fmt.Errorf("checksums.sha256 is missing %q", name)
		}
		if digest != sha256Hex(content) {
			return fmt.Errorf("checksums.sha256 digest mismatch for %q", name)
		}
	}
	return nil
}

func ValidateReleasePreReleaseAssets(files []EvidenceBundleFile, internalBuildManifestRaw []byte, workflowRunID string) error {
	return validateReleasePreReleaseAssetsMode(files, internalBuildManifestRaw, workflowRunID, false)
}

func ValidateRecoverReleasePreReleaseAssets(files []EvidenceBundleFile, internalBuildManifestRaw []byte, workflowRunID string) error {
	return validateReleasePreReleaseAssetsMode(files, internalBuildManifestRaw, workflowRunID, true)
}

func validateReleasePreReleaseAssetsMode(files []EvidenceBundleFile, internalBuildManifestRaw []byte, workflowRunID string, reuseExistingAuditRunID bool) error {
	expected := map[string]bool{
		releaseAssetBuildManifestAlias: true,
		releaseAssetCandidateRecord:    true,
		releaseAssetPreReleaseGitTag:   true,
		releaseAssetChecksums:          true,
	}
	if len(files) != len(expected) {
		return errors.New("release pre-release asset set must contain exactly the frozen release assets")
	}
	byName := map[string][]byte{}
	for _, f := range files {
		if !expected[f.Path] {
			return fmt.Errorf("unexpected release asset %q", f.Path)
		}
		if _, dup := byName[f.Path]; dup {
			return fmt.Errorf("duplicate release asset %q", f.Path)
		}
		byName[f.Path] = f.Content
	}
	for name := range expected {
		if _, ok := byName[name]; !ok {
			return fmt.Errorf("missing release asset %q", name)
		}
	}
	in := ReleasePreReleaseAssetInput{
		CandidateRecordRaw:       byName[releaseAssetCandidateRecord],
		BuildManifestRaw:         byName[releaseAssetBuildManifestAlias],
		PreReleaseGitTagAuditRaw: byName[releaseAssetPreReleaseGitTag],
		WorkflowRunID:            workflowRunID,
	}
	if err := validateReleasePreReleaseRawMode(in, internalBuildManifestRaw, reuseExistingAuditRunID); err != nil {
		return err
	}
	return validateReleaseChecksums(files)
}

func ValidateReleasePreReleaseDraftAssets(existing []EvidenceBundleFile, in ReleasePreReleaseDraftInput) (ReleasePreReleaseDraftResult, error) {
	return validateAndMergeReleasePreReleaseDraftAssets(existing, in, false)
}

func ValidateRecoverReleasePreReleaseDraftAssets(existing []EvidenceBundleFile, in ReleasePreReleaseDraftInput) (ReleasePreReleaseDraftResult, error) {
	return validateAndMergeReleasePreReleaseDraftAssets(existing, in, true)
}

func validateAndMergeReleasePreReleaseDraftAssets(existing []EvidenceBundleFile, in ReleasePreReleaseDraftInput, reuseExistingAuditRunID bool) (ReleasePreReleaseDraftResult, error) {
	expectedNames := map[string]bool{
		releaseAssetBuildManifestAlias: true,
		releaseAssetCandidateRecord:    true,
		releaseAssetPreReleaseGitTag:   true,
		releaseAssetChecksums:          true,
	}
	present := map[string][]byte{}
	for _, f := range existing {
		if !expectedNames[f.Path] {
			return ReleasePreReleaseDraftResult{}, fmt.Errorf("unexpected release asset %q", f.Path)
		}
		if _, dup := present[f.Path]; dup {
			return ReleasePreReleaseDraftResult{}, fmt.Errorf("duplicate release asset %q", f.Path)
		}
		present[f.Path] = append([]byte(nil), f.Content...)
	}

	auditRaw, auditPresent := present[releaseAssetPreReleaseGitTag]
	reuseAudit := reuseExistingAuditRunID && auditPresent
	if !auditPresent {
		auditRaw = append([]byte(nil), in.PreReleaseGitTagAuditRaw...)
	}
	expected := ReleasePreReleaseAssetInput{
		CandidateRecordRaw:       append([]byte(nil), in.CandidateRecordRaw...),
		BuildManifestRaw:         append([]byte(nil), in.InternalBuildManifestRaw...),
		PreReleaseGitTagAuditRaw: append([]byte(nil), auditRaw...),
		WorkflowRunID:            in.WorkflowRunID,
	}
	if err := validateReleasePreReleaseRawMode(expected, in.InternalBuildManifestRaw, reuseAudit); err != nil {
		return ReleasePreReleaseDraftResult{}, err
	}

	expectedByName := map[string][]byte{
		releaseAssetBuildManifestAlias: in.InternalBuildManifestRaw,
		releaseAssetCandidateRecord:    in.CandidateRecordRaw,
		releaseAssetPreReleaseGitTag:   auditRaw,
	}
	for _, name := range []string{releaseAssetBuildManifestAlias, releaseAssetCandidateRecord, releaseAssetPreReleaseGitTag} {
		content, ok := present[name]
		if !ok {
			continue
		}
		if !bytes.Equal(content, expectedByName[name]) {
			return ReleasePreReleaseDraftResult{}, fmt.Errorf("existing release asset %q does not match verified expected bytes", name)
		}
	}

	finalContent := map[string][]byte{
		releaseAssetBuildManifestAlias: append([]byte(nil), in.InternalBuildManifestRaw...),
		releaseAssetCandidateRecord:    append([]byte(nil), in.CandidateRecordRaw...),
		releaseAssetPreReleaseGitTag:   append([]byte(nil), auditRaw...),
	}
	expectedDigests := map[string]string{
		releaseAssetBuildManifestAlias: sha256Hex(in.InternalBuildManifestRaw),
		releaseAssetCandidateRecord:    sha256Hex(in.CandidateRecordRaw),
		releaseAssetPreReleaseGitTag:   sha256Hex(auditRaw),
	}
	checksumsContent, checksumsPresent := present[releaseAssetChecksums]
	if checksumsPresent {
		entries, err := parseChecksumsContent(checksumsContent)
		if err != nil {
			return ReleasePreReleaseDraftResult{}, fmt.Errorf("release checksums: %w", err)
		}
		if _, self := entries[releaseAssetChecksums]; self {
			return ReleasePreReleaseDraftResult{}, errors.New("checksums.sha256 must not contain itself")
		}
		if len(entries) != len(expectedDigests) {
			return ReleasePreReleaseDraftResult{}, errors.New("checksums.sha256 must cover exactly all release assets except itself")
		}
		for name, want := range expectedDigests {
			got, ok := entries[name]
			if !ok {
				return ReleasePreReleaseDraftResult{}, fmt.Errorf("checksums.sha256 is missing %q", name)
			}
			if got != want {
				return ReleasePreReleaseDraftResult{}, fmt.Errorf("checksums.sha256 digest mismatch for %q", name)
			}
		}
		finalContent[releaseAssetChecksums] = append([]byte(nil), checksumsContent...)
	} else {
		checksumsFile, err := buildReleaseChecksums([]EvidenceBundleFile{
			{Path: releaseAssetBuildManifestAlias, Content: in.InternalBuildManifestRaw},
			{Path: releaseAssetCandidateRecord, Content: in.CandidateRecordRaw},
			{Path: releaseAssetPreReleaseGitTag, Content: auditRaw},
		})
		if err != nil {
			return ReleasePreReleaseDraftResult{}, err
		}
		finalContent[releaseAssetChecksums] = checksumsFile.Content
	}

	order := []string{
		releaseAssetBuildManifestAlias,
		releaseAssetCandidateRecord,
		releaseAssetPreReleaseGitTag,
		releaseAssetChecksums,
	}
	result := ReleasePreReleaseDraftResult{
		Assets: make([]EvidenceBundleFile, 0, len(order)),
	}
	for _, name := range order {
		if content, ok := present[name]; ok {
			result.ExistingNames = append(result.ExistingNames, name)
			result.Assets = append(result.Assets, EvidenceBundleFile{Path: name, Content: append([]byte(nil), content...)})
			continue
		}
		result.MissingNames = append(result.MissingNames, name)
		result.Assets = append(result.Assets, EvidenceBundleFile{Path: name, Content: append([]byte(nil), finalContent[name]...)})
	}
	if err := validateReleasePreReleaseAssetsMode(result.Assets, in.InternalBuildManifestRaw, in.WorkflowRunID, reuseAudit); err != nil {
		return ReleasePreReleaseDraftResult{}, err
	}
	return result, nil
}

func BuildReleasePreReleaseAssets(in ReleasePreReleaseAssetInput) ([]EvidenceBundleFile, error) {
	if err := validateReleasePreReleaseRaw(in, in.BuildManifestRaw); err != nil {
		return nil, err
	}
	files := []EvidenceBundleFile{
		{Path: releaseAssetBuildManifestAlias, Content: append([]byte(nil), in.BuildManifestRaw...)},
		{Path: releaseAssetCandidateRecord, Content: append([]byte(nil), in.CandidateRecordRaw...)},
		{Path: releaseAssetPreReleaseGitTag, Content: append([]byte(nil), in.PreReleaseGitTagAuditRaw...)},
	}
	checksums, err := buildReleaseChecksums(files)
	if err != nil {
		return nil, err
	}
	files = append(files, checksums)
	if err := ValidateReleasePreReleaseAssets(files, in.BuildManifestRaw, in.WorkflowRunID); err != nil {
		return nil, err
	}
	return files, nil
}

func WriteReleasePreReleaseAssets(dir string, files []EvidenceBundleFile, internalBuildManifestRaw []byte, workflowRunID string) error {
	if dir == "" {
		return errors.New("release asset output directory is required")
	}
	if err := ValidateReleasePreReleaseAssets(files, internalBuildManifestRaw, workflowRunID); err != nil {
		return err
	}
	targets := make([]string, 0, len(files))
	for _, f := range files {
		target := filepath.Join(dir, f.Path)
		if _, err := os.Lstat(target); err == nil {
			return fmt.Errorf("release asset already exists: %s", target)
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("stat release asset %s: %w", target, err)
		}
		targets = append(targets, target)
	}
	for i, target := range targets {
		if err := writeNewAtomic(target, files[i].Content); err != nil {
			return fmt.Errorf("write release asset %s: %w", target, err)
		}
	}
	return nil
}
