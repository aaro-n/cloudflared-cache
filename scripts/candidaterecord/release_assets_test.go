package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type releaseAssetFixture struct {
	record      CandidateRecordV2
	recordRaw   []byte
	manifestRaw []byte
	auditRaw    []byte
	inputs      ReleasePreReleaseAssetInput
}

func newReleaseAssetFixture(t *testing.T, f *fixture, dir string) *releaseAssetFixture {
	t.Helper()
	recordPath := filepath.Join(dir, "candidate-record-v2.json")
	f.createRecord(t, recordPath)
	recordRaw, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	rec := loadRecord(t, recordPath)
	manifestRaw, err := os.ReadFile(f.manifest)
	if err != nil {
		t.Fatal(err)
	}
	if sha256Hex(manifestRaw) != rec.Identity.Manifest.SHA256 {
		t.Fatalf("manifest fixture digest does not match candidate identity")
	}
	audit, err := buildPreReleaseGitProjectTagAudit(rec.Identity, publishRunID, rec.Identity.Project.Commit, formatRFC3339UTC(nowUTC()), tagAuditPassed)
	if err != nil {
		t.Fatal(err)
	}
	auditRaw := writeJSONFile(t, filepath.Join(dir, "git-project-tag-pre-release.json"), audit)
	return &releaseAssetFixture{
		record:      rec,
		recordRaw:   recordRaw,
		manifestRaw: manifestRaw,
		auditRaw:    auditRaw,
		inputs: ReleasePreReleaseAssetInput{
			CandidateRecordRaw:       append([]byte(nil), recordRaw...),
			BuildManifestRaw:         append([]byte(nil), manifestRaw...),
			PreReleaseGitTagAuditRaw: append([]byte(nil), auditRaw...),
			WorkflowRunID:            publishRunID,
		},
	}
}

func assetByName(t *testing.T, files []EvidenceBundleFile, name string) []byte {
	t.Helper()
	for _, f := range files {
		if f.Path == name {
			return f.Content
		}
	}
	t.Fatalf("asset %q not found", name)
	return nil
}

func replaceReleaseAsset(files []EvidenceBundleFile, name string, content []byte) []EvidenceBundleFile {
	out := make([]EvidenceBundleFile, len(files))
	copy(out, files)
	for i := range out {
		if out[i].Path == name {
			out[i].Content = content
		}
	}
	return out
}

func TestReleasePreReleaseAssetsBuildValidateAndWrite(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	dir := filepath.Join(f.dir, "release-assets")
	rf := newReleaseAssetFixture(t, f, dir)

	files, err := BuildReleasePreReleaseAssets(rf.inputs)
	if err != nil {
		t.Fatalf("valid release asset inputs rejected: %v", err)
	}
	if len(files) != 4 {
		t.Fatalf("release asset count=%d want 4", len(files))
	}
	expectedNames := map[string]bool{
		releaseAssetBuildManifestAlias: true,
		releaseAssetCandidateRecord:    true,
		releaseAssetPreReleaseGitTag:   true,
		releaseAssetChecksums:          true,
	}
	for _, asset := range files {
		if !expectedNames[asset.Path] {
			t.Fatalf("unexpected release asset %q", asset.Path)
		}
	}
	if releaseAssetCandidateRecord != candidateRecordFileV2 {
		t.Fatalf("release candidate record asset=%q want %q", releaseAssetCandidateRecord, candidateRecordFileV2)
	}
	if !bytes.Equal(assetByName(t, files, releaseAssetBuildManifestAlias), rf.manifestRaw) {
		t.Fatalf("manifest alias is not byte-identical to internal manifest")
	}
	if sha256Hex(assetByName(t, files, releaseAssetBuildManifestAlias)) != rf.record.Identity.Manifest.SHA256 {
		t.Fatalf("manifest alias digest does not match candidate identity")
	}
	if err := ValidateReleasePreReleaseAssets(files, rf.manifestRaw, publishRunID); err != nil {
		t.Fatalf("valid release assets rejected: %v", err)
	}

	checksums := assetByName(t, files, releaseAssetChecksums)
	entries, err := parseChecksumsContent(checksums)
	if err != nil {
		t.Fatalf("built checksums invalid: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("checksums entries=%d want 3", len(entries))
	}
	if _, self := entries[releaseAssetChecksums]; self {
		t.Fatalf("checksums contains itself")
	}
	for _, asset := range files {
		if asset.Path == releaseAssetChecksums {
			continue
		}
		if entries[asset.Path] != sha256Hex(asset.Content) {
			t.Fatalf("checksums digest mismatch for %s", asset.Path)
		}
	}

	// Mutating caller input after build must not affect the built asset bytes.
	rf.inputs.CandidateRecordRaw[0] = 'X'
	if err := ValidateReleasePreReleaseAssets(files, rf.manifestRaw, publishRunID); err != nil {
		t.Fatalf("built assets share caller slice or are mutable: %v", err)
	}
	rf.inputs.CandidateRecordRaw = append([]byte(nil), rf.recordRaw...)

	writeDir := filepath.Join(f.dir, "release-assets-written")
	if err := WriteReleasePreReleaseAssets(writeDir, files, rf.manifestRaw, publishRunID); err != nil {
		t.Fatalf("write release assets failed: %v", err)
	}
	for _, asset := range files {
		got, err := os.ReadFile(filepath.Join(writeDir, asset.Path))
		if err != nil || !bytes.Equal(got, asset.Content) {
			t.Fatalf("written asset %s mismatch: %v", asset.Path, err)
		}
	}
	checksumPath := filepath.Join(writeDir, releaseAssetChecksums)
	beforeChecksum, err := os.ReadFile(checksumPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteReleasePreReleaseAssets(writeDir, files, rf.manifestRaw, publishRunID); err == nil {
		t.Fatalf("existing release assets were overwritten")
	}
	afterChecksum, err := os.ReadFile(checksumPath)
	if err != nil || !bytes.Equal(afterChecksum, beforeChecksum) {
		t.Fatalf("existing release asset changed after rejected write")
	}

	// Existing target must fail before writing any of the new asset set.
	blockedDir := filepath.Join(f.dir, "release-assets-blocked")
	if err := os.MkdirAll(blockedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(blockedDir, releaseAssetCandidateRecord)
	writeRawFile(t, sentinel, "keep-me")
	if err := WriteReleasePreReleaseAssets(blockedDir, files, rf.manifestRaw, publishRunID); err == nil {
		t.Fatalf("write with existing target succeeded")
	}
	gotSentinel, err := os.ReadFile(sentinel)
	if err != nil || string(gotSentinel) != "keep-me" {
		t.Fatalf("existing sentinel was modified: %v", err)
	}
	if fileExists(filepath.Join(blockedDir, releaseAssetChecksums)) {
		t.Fatalf("write created assets despite an existing target")
	}

	validationCases := []struct {
		name   string
		mutate func(*ReleasePreReleaseAssetInput)
		want   string
	}{
		{"manifest-alias", func(in *ReleasePreReleaseAssetInput) { in.BuildManifestRaw = append(in.BuildManifestRaw, '\n') }, "release build manifest"},
		{"manifest-digest", func(in *ReleasePreReleaseAssetInput) {
			changed := bytes.Replace(in.BuildManifestRaw, []byte(`"generated_at": "2026-12-17T00:00:00Z"`), []byte(`"generated_at": "2026-12-17T00:00:01Z"`), 1)
			in.BuildManifestRaw = changed
		}, "manifest digest does not match candidate identity"},
		{"legacy-candidate-record", func(in *ReleasePreReleaseAssetInput) {
			in.CandidateRecordRaw = mustMarshalLegacyV1Compat(t, rf.record, f, dir)
		}, "historical read-only"},
		{"candidate-record-unknown", func(in *ReleasePreReleaseAssetInput) {
			in.CandidateRecordRaw = []byte(strings.Replace(string(in.CandidateRecordRaw), `"record_version": "candidate-record-v2",`, `"record_version": "candidate-record-v2",`+"\n  \"status\": \"verified\",", 1))
		}, "release candidate record"},
		{"workflow-run-invalid", func(in *ReleasePreReleaseAssetInput) { in.WorkflowRunID = "bad run" }, "workflow_run_id is invalid"},
		{"audit-run", func(in *ReleasePreReleaseAssetInput) {
			var audit GitProjectTagVerification
			if err := json.Unmarshal(in.PreReleaseGitTagAuditRaw, &audit); err != nil {
				t.Fatal(err)
			}
			audit.WorkflowRunID = "run-other"
			in.PreReleaseGitTagAuditRaw, _ = json.Marshal(audit)
		}, "workflow_run_id does not match publication run"},
		{"audit-pending", func(in *ReleasePreReleaseAssetInput) {
			audit, err := buildPreReleaseGitProjectTagAudit(rf.record.Identity, publishRunID, "", formatRFC3339UTC(nowUTC()), tagAuditPending)
			if err != nil {
				t.Fatal(err)
			}
			in.PreReleaseGitTagAuditRaw, _ = json.Marshal(audit)
		}, "must be passed"},
		{"audit-commit-mismatch", func(in *ReleasePreReleaseAssetInput) {
			audit, err := buildPreReleaseGitProjectTagAudit(rf.record.Identity, publishRunID, strings.Repeat("9", 40), formatRFC3339UTC(nowUTC()), tagAuditFailed)
			if err != nil {
				t.Fatal(err)
			}
			in.PreReleaseGitTagAuditRaw, _ = json.Marshal(audit)
		}, "must be passed"},
	}
	for _, tc := range validationCases {
		t.Run(tc.name, func(t *testing.T) {
			in := rf.inputs
			in.CandidateRecordRaw = append([]byte(nil), rf.inputs.CandidateRecordRaw...)
			in.BuildManifestRaw = append([]byte(nil), rf.inputs.BuildManifestRaw...)
			in.PreReleaseGitTagAuditRaw = append([]byte(nil), rf.inputs.PreReleaseGitTagAuditRaw...)
			tc.mutate(&in)
			if _, err := BuildReleasePreReleaseAssets(in); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v want substring %q", err, tc.want)
			}
		})
	}

	// Alias/tamper/download validation checks.
	if err := ValidateReleasePreReleaseAssets(files, append(append([]byte(nil), rf.manifestRaw...), '\n'), publishRunID); err == nil {
		t.Fatalf("alias mismatch vs internal manifest accepted")
	}
	if err := ValidateReleasePreReleaseAssets(files, nil, publishRunID); err == nil {
		t.Fatalf("nil internal manifest accepted")
	}
	if err := ValidateReleasePreReleaseAssets(files, rf.manifestRaw, "bad run"); err == nil {
		t.Fatalf("invalid workflow run accepted")
	}
	extra := append(append([]EvidenceBundleFile(nil), files...), EvidenceBundleFile{Path: "publication-progress-v2.json", Content: []byte("{}")})
	if err := ValidateReleasePreReleaseAssets(extra, rf.manifestRaw, publishRunID); err == nil {
		t.Fatalf("extra old release asset accepted in release asset set")
	}
	missing := files[:len(files)-1]
	if err := ValidateReleasePreReleaseAssets(missing, rf.manifestRaw, publishRunID); err == nil {
		t.Fatalf("release asset set missing checksums accepted")
	}
	tamperedAlias := replaceReleaseAsset(files, releaseAssetBuildManifestAlias, append(append([]byte(nil), rf.manifestRaw...), '\n'))
	if err := ValidateReleasePreReleaseAssets(tamperedAlias, rf.manifestRaw, publishRunID); err == nil {
		t.Fatalf("tampered manifest alias accepted")
	}
	tamperedRecord := replaceReleaseAsset(files, releaseAssetCandidateRecord, []byte("{}"))
	if err := ValidateReleasePreReleaseAssets(tamperedRecord, rf.manifestRaw, publishRunID); err == nil {
		t.Fatalf("corrupted candidate record accepted")
	}
	tamperedAudit := replaceReleaseAsset(files, releaseAssetPreReleaseGitTag, []byte("{}"))
	if err := ValidateReleasePreReleaseAssets(tamperedAudit, rf.manifestRaw, publishRunID); err == nil {
		t.Fatalf("corrupted git tag audit accepted")
	}

	checksumCases := []struct {
		name string
		body string
	}{
		{"missing-line", "00" + strings.Repeat("0", 62) + "  " + releaseAssetCandidateRecord + "\n"},
		{"wrong-digest", "00" + strings.Repeat("0", 62) + "  " + releaseAssetBuildManifestAlias + "\n"},
		{"duplicate", string(checksums) + string(checksums)},
		{"self", string(checksums) + sha256Hex(checksums) + "  " + releaseAssetChecksums + "\n"},
		{"bad-format", "not-a-checksum\n"},
	}
	for _, tc := range checksumCases {
		t.Run("checksums-"+tc.name, func(t *testing.T) {
			badFiles := replaceReleaseAsset(files, releaseAssetChecksums, []byte(tc.body))
			if err := ValidateReleasePreReleaseAssets(badFiles, rf.manifestRaw, publishRunID); err == nil {
				t.Fatalf("invalid checksums case %s accepted", tc.name)
			}
		})
	}
	lines := strings.Split(strings.TrimSuffix(string(checksums), "\n"), "\n")
	lines[0] = "00" + strings.Repeat("0", 62) + lines[0][64:]
	if err := ValidateReleasePreReleaseAssets(replaceReleaseAsset(files, releaseAssetChecksums, []byte(strings.Join(lines, "\n")+"\n")), rf.manifestRaw, publishRunID); err == nil {
		t.Fatalf("checksums with wrong digest accepted")
	}
	if err := WriteReleasePreReleaseAssets("", files, rf.manifestRaw, publishRunID); err == nil {
		t.Fatalf("empty release asset output directory accepted")
	}
	if err := WriteReleasePreReleaseAssets(filepath.Join(f.dir, "bad-write"), replaceReleaseAsset(files, releaseAssetChecksums, []byte("bad\n")), rf.manifestRaw, publishRunID); err == nil {
		t.Fatalf("invalid release assets written")
	}
}

func mustMarshalLegacyV1Compat(t *testing.T, rec CandidateRecordV2, f *fixture, dir string) []byte {
	t.Helper()
	legacyPath := legacyV1RecordFixture(t, f, filepath.Join(dir, "for-release-legacy-v1.json"))
	_ = rec
	data, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (rf *releaseAssetFixture) draftInput() ReleasePreReleaseDraftInput {
	return ReleasePreReleaseDraftInput{
		CandidateRecordRaw:       append([]byte(nil), rf.recordRaw...),
		InternalBuildManifestRaw: append([]byte(nil), rf.manifestRaw...),
		PreReleaseGitTagAuditRaw: append([]byte(nil), rf.auditRaw...),
		WorkflowRunID:            publishRunID,
	}
}

func releaseAssetSubset(t *testing.T, files []EvidenceBundleFile, names ...string) []EvidenceBundleFile {
	t.Helper()
	out := make([]EvidenceBundleFile, 0, len(names))
	for _, name := range names {
		out = append(out, EvidenceBundleFile{Path: name, Content: append([]byte(nil), assetByName(t, files, name)...)})
	}
	return out
}

func assertAssetNames(t *testing.T, label string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s=%v want %v", label, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s=%v want %v", label, got, want)
		}
	}
}

func assertCompleteReleaseAssets(t *testing.T, got, want []EvidenceBundleFile) {
	t.Helper()
	if len(got) != 4 {
		t.Fatalf("complete release asset count=%d want 4", len(got))
	}
	for _, name := range []string{
		releaseAssetBuildManifestAlias,
		releaseAssetCandidateRecord,
		releaseAssetPreReleaseGitTag,
		releaseAssetChecksums,
	} {
		if !bytes.Equal(assetByName(t, got, name), assetByName(t, want, name)) {
			t.Fatalf("complete release asset %q bytes mismatch", name)
		}
	}
}

func reverseChecksumLines(t *testing.T, data []byte) []byte {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func newPreReleaseAuditBytes(t *testing.T, id Identity, runID string) []byte {
	t.Helper()
	audit, err := buildPreReleaseGitProjectTagAudit(id, runID, id.Project.Commit, formatRFC3339UTC(nowUTC()), tagAuditPassed)
	if err != nil {
		t.Fatal(err)
	}
	data, err := marshalGitProjectTagAudit(audit)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestReleasePreReleaseDraftAssetsPartialReuseAndCompletion(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	dir := filepath.Join(f.dir, "draft-assets")
	rf := newReleaseAssetFixture(t, f, dir)
	full, err := BuildReleasePreReleaseAssets(rf.inputs)
	if err != nil {
		t.Fatalf("build full release assets failed: %v", err)
	}
	input := rf.draftInput()
	fixedOrder := []string{
		releaseAssetBuildManifestAlias,
		releaseAssetCandidateRecord,
		releaseAssetPreReleaseGitTag,
		releaseAssetChecksums,
	}

	// Empty Draft: all fixed assets are filled from verified inputs.
	result, err := ValidateReleasePreReleaseDraftAssets(nil, input)
	if err != nil {
		t.Fatalf("empty draft validation failed: %v", err)
	}
	assertAssetNames(t, "existing", result.ExistingNames, nil)
	assertAssetNames(t, "missing", result.MissingNames, fixedOrder)
	assertCompleteReleaseAssets(t, result.Assets, full)

	// Partial Draft: correct existing assets are reused unchanged; only missing
	// assets are filled.
	partial := releaseAssetSubset(t, full, releaseAssetBuildManifestAlias, releaseAssetPreReleaseGitTag)
	result, err = ValidateReleasePreReleaseDraftAssets(partial, input)
	if err != nil {
		t.Fatalf("partial draft validation failed: %v", err)
	}
	assertAssetNames(t, "existing", result.ExistingNames, []string{releaseAssetBuildManifestAlias, releaseAssetPreReleaseGitTag})
	assertAssetNames(t, "missing", result.MissingNames, []string{releaseAssetCandidateRecord, releaseAssetChecksums})
	assertCompleteReleaseAssets(t, result.Assets, full)

	// Checksums may already exist while other assets are still missing.
	partialWithChecksums := releaseAssetSubset(t, full, releaseAssetBuildManifestAlias, releaseAssetChecksums)
	result, err = ValidateReleasePreReleaseDraftAssets(partialWithChecksums, input)
	if err != nil {
		t.Fatalf("partial draft with checksums validation failed: %v", err)
	}
	assertAssetNames(t, "existing", result.ExistingNames, []string{releaseAssetBuildManifestAlias, releaseAssetChecksums})
	assertAssetNames(t, "missing", result.MissingNames, []string{releaseAssetCandidateRecord, releaseAssetPreReleaseGitTag})
	assertCompleteReleaseAssets(t, result.Assets, full)

	// Valid non-canonical checksums ordering is preserved byte-for-byte.
	reordered := reverseChecksumLines(t, assetByName(t, full, releaseAssetChecksums))
	nonCanonical := replaceReleaseAsset(full, releaseAssetChecksums, reordered)
	result, err = ValidateReleasePreReleaseDraftAssets(nonCanonical, input)
	if err != nil {
		t.Fatalf("non-canonical valid checksums rejected: %v", err)
	}
	assertAssetNames(t, "missing", result.MissingNames, nil)
	assertAssetNames(t, "existing", result.ExistingNames, fixedOrder)
	for _, name := range []string{releaseAssetBuildManifestAlias, releaseAssetCandidateRecord, releaseAssetPreReleaseGitTag} {
		if !bytes.Equal(assetByName(t, result.Assets, name), assetByName(t, full, name)) {
			t.Fatalf("reused asset %q bytes changed", name)
		}
	}
	if !bytes.Equal(assetByName(t, result.Assets, releaseAssetChecksums), reordered) {
		t.Fatalf("existing valid checksums bytes were rewritten")
	}
}

func TestRecoverReleasePreReleaseDraftAssetsReusesOriginalAuditRunID(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	dir := filepath.Join(f.dir, "recover-draft-assets")
	rf := newReleaseAssetFixture(t, f, dir)
	full, err := BuildReleasePreReleaseAssets(rf.inputs)
	if err != nil {
		t.Fatalf("build full release assets failed: %v", err)
	}
	fixedOrder := []string{
		releaseAssetBuildManifestAlias,
		releaseAssetCandidateRecord,
		releaseAssetPreReleaseGitTag,
		releaseAssetChecksums,
	}

	// Normal promotion with a different current run still rejects the original
	// audit; recovery reuses it without rewriting.
	recoverInput := rf.draftInput()
	recoverInput.WorkflowRunID = recoveryRunID1
	if _, err := ValidateReleasePreReleaseDraftAssets(full, recoverInput); err == nil || !strings.Contains(err.Error(), "workflow_run_id does not match") {
		t.Fatalf("normal draft validation accepted original audit under different run ID: %v", err)
	}
	if err := ValidateReleasePreReleaseAssets(full, rf.manifestRaw, recoveryRunID1); err == nil || !strings.Contains(err.Error(), "workflow_run_id does not match") {
		t.Fatalf("strict full validation accepted original audit under different run ID: %v", err)
	}
	if err := ValidateRecoverReleasePreReleaseAssets(full, rf.manifestRaw, recoveryRunID1); err != nil {
		t.Fatalf("recover full validation rejected original audit: %v", err)
	}

	result, err := ValidateRecoverReleasePreReleaseDraftAssets(full, recoverInput)
	if err != nil {
		t.Fatalf("recover full draft validation rejected original audit: %v", err)
	}
	assertAssetNames(t, "existing", result.ExistingNames, fixedOrder)
	assertAssetNames(t, "missing", result.MissingNames, nil)
	assertCompleteReleaseAssets(t, result.Assets, full)
	audit, err := decodeGitProjectTagVerification(assetByName(t, result.Assets, releaseAssetPreReleaseGitTag))
	if err != nil {
		t.Fatal(err)
	}
	if audit.WorkflowRunID != publishRunID {
		t.Fatalf("reused audit run ID=%q want original %q", audit.WorkflowRunID, publishRunID)
	}

	// Partial Draft containing only the original audit: existing audit bytes are
	// preserved and the supplied audit input is not needed.
	existingAuditOnly := releaseAssetSubset(t, full, releaseAssetPreReleaseGitTag)
	recoverInput = rf.draftInput()
	recoverInput.WorkflowRunID = recoveryRunID1
	recoverInput.PreReleaseGitTagAuditRaw = nil
	result, err = ValidateRecoverReleasePreReleaseDraftAssets(existingAuditOnly, recoverInput)
	if err != nil {
		t.Fatalf("recover partial draft rejected original audit: %v", err)
	}
	assertAssetNames(t, "existing", result.ExistingNames, []string{releaseAssetPreReleaseGitTag})
	assertAssetNames(t, "missing", result.MissingNames, []string{releaseAssetBuildManifestAlias, releaseAssetCandidateRecord, releaseAssetChecksums})
	assertCompleteReleaseAssets(t, result.Assets, full)
	if !bytes.Equal(assetByName(t, result.Assets, releaseAssetPreReleaseGitTag), rf.auditRaw) {
		t.Fatalf("reused audit bytes were changed")
	}

	// Missing audit asset: a newly supplied audit must bind the current recover
	// run ID; the original publication run ID is not accepted as a new audit.
	missingAuditExisting := releaseAssetSubset(t, full, releaseAssetBuildManifestAlias, releaseAssetCandidateRecord)
	newAudit := newPreReleaseAuditBytes(t, rf.record.Identity, recoveryRunID1)
	recoverInput = rf.draftInput()
	recoverInput.WorkflowRunID = recoveryRunID1
	recoverInput.PreReleaseGitTagAuditRaw = newAudit
	result, err = ValidateRecoverReleasePreReleaseDraftAssets(missingAuditExisting, recoverInput)
	if err != nil {
		t.Fatalf("recover draft with new audit rejected: %v", err)
	}
	assertAssetNames(t, "missing", result.MissingNames, []string{releaseAssetPreReleaseGitTag, releaseAssetChecksums})
	if !bytes.Equal(assetByName(t, result.Assets, releaseAssetPreReleaseGitTag), newAudit) {
		t.Fatalf("new audit asset bytes mismatch")
	}
	if err := ValidateRecoverReleasePreReleaseAssets(result.Assets, rf.manifestRaw, recoveryRunID1); err != nil {
		t.Fatalf("merged recover assets failed validation: %v", err)
	}
	recoverInput.PreReleaseGitTagAuditRaw = append([]byte(nil), rf.auditRaw...)
	if _, err := ValidateRecoverReleasePreReleaseDraftAssets(missingAuditExisting, recoverInput); err == nil || !strings.Contains(err.Error(), "workflow_run_id does not match") {
		t.Fatalf("missing audit accepted original publication run ID: %v", err)
	}
}

func TestReleasePreReleaseDraftAssetConflicts(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	dir := filepath.Join(f.dir, "draft-asset-conflicts")
	rf := newReleaseAssetFixture(t, f, dir)
	full, err := BuildReleasePreReleaseAssets(rf.inputs)
	if err != nil {
		t.Fatalf("build full release assets failed: %v", err)
	}
	input := rf.draftInput()

	unknown := append(releaseAssetSubset(t, full, releaseAssetBuildManifestAlias, releaseAssetCandidateRecord, releaseAssetPreReleaseGitTag, releaseAssetChecksums), EvidenceBundleFile{Path: "promotion-proof-v1.json", Content: []byte("{}")})
	if _, err := ValidateReleasePreReleaseDraftAssets(unknown, input); err == nil || !strings.Contains(err.Error(), "unexpected release asset") {
		t.Fatalf("unknown release asset accepted: %v", err)
	}

	duplicate := append(releaseAssetSubset(t, full, releaseAssetBuildManifestAlias, releaseAssetCandidateRecord, releaseAssetPreReleaseGitTag, releaseAssetChecksums), releaseAssetSubset(t, full, releaseAssetBuildManifestAlias)...)
	if _, err := ValidateReleasePreReleaseDraftAssets(duplicate, input); err == nil || !strings.Contains(err.Error(), "duplicate release asset") {
		t.Fatalf("duplicate release asset accepted: %v", err)
	}

	tamperedAlias := replaceReleaseAsset(full, releaseAssetBuildManifestAlias, append(append([]byte(nil), rf.manifestRaw...), '\n'))
	if _, err := ValidateReleasePreReleaseDraftAssets(tamperedAlias, input); err == nil || !strings.Contains(err.Error(), "does not match verified expected bytes") {
		t.Fatalf("tampered manifest alias accepted: %v", err)
	}

	tamperedRecord := replaceReleaseAsset(full, releaseAssetCandidateRecord, []byte("{}"))
	if _, err := ValidateReleasePreReleaseDraftAssets(tamperedRecord, input); err == nil || !strings.Contains(err.Error(), "does not match verified expected bytes") {
		t.Fatalf("tampered candidate record accepted: %v", err)
	}

	audit, err := decodeGitProjectTagVerification(rf.auditRaw)
	if err != nil {
		t.Fatal(err)
	}
	audit.ResolvedCommit = strings.Repeat("9", 40)
	tamperedAuditRaw, err := marshalGitProjectTagAudit(audit)
	if err != nil {
		t.Fatal(err)
	}
	tamperedAudit := replaceReleaseAsset(full, releaseAssetPreReleaseGitTag, tamperedAuditRaw)
	if _, err := ValidateReleasePreReleaseDraftAssets(tamperedAudit, input); err == nil || !strings.Contains(err.Error(), "resolved_commit equal to expected_commit") {
		t.Fatalf("tampered audit accepted: %v", err)
	}

	checksumsRaw := assetByName(t, full, releaseAssetChecksums)
	lines := strings.Split(strings.TrimSuffix(string(checksumsRaw), "\n"), "\n")
	badLines := append([]string(nil), lines...)
	badLines[0] = strings.Repeat("0", 64) + badLines[0][64:]
	badChecksums := replaceReleaseAsset(full, releaseAssetChecksums, []byte(strings.Join(badLines, "\n")+"\n"))
	if _, err := ValidateReleasePreReleaseDraftAssets(badChecksums, input); err == nil || !strings.Contains(err.Error(), "checksums.sha256 digest mismatch") {
		t.Fatalf("checksum digest mismatch accepted: %v", err)
	}

	selfChecksums := append(append([]byte(nil), checksumsRaw...), []byte(sha256Hex(checksumsRaw)+"  "+releaseAssetChecksums+"\n")...)
	selfFile := replaceReleaseAsset(full, releaseAssetChecksums, selfChecksums)
	if _, err := ValidateReleasePreReleaseDraftAssets(selfFile, input); err == nil || !strings.Contains(err.Error(), "must not contain itself") {
		t.Fatalf("checksums self entry accepted: %v", err)
	}

	missingEntry := replaceReleaseAsset(full, releaseAssetChecksums, []byte(strings.Join(lines[1:], "\n")+"\n"))
	if _, err := ValidateReleasePreReleaseDraftAssets(missingEntry, input); err == nil || !strings.Contains(err.Error(), "must cover exactly") {
		t.Fatalf("incomplete checksums accepted: %v", err)
	}
}
