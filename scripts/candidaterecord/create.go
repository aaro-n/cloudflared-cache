package main

import (
	"errors"
	"fmt"
	"io"
)

func cmdCreate(args []string, stderr io.Writer) error {
	var manifestPath, manifestSHA, binaryPath, imageIdentityPath string
	var candidateVersion, runID, verificationSummary, out string
	fs := newFlagSet("create", stderr)
	fs.StringVar(&manifestPath, "manifest", "", "final build-manifest.json path")
	fs.StringVar(&manifestSHA, "manifest-sha256", "", "SHA-256 of final build-manifest.json bytes")
	fs.StringVar(&binaryPath, "binary", "", "collected binary path")
	fs.StringVar(&imageIdentityPath, "image-identity", "", "image-identity-record-v2 path")
	fs.StringVar(&candidateVersion, "candidate-version", "", "candidate version <project.version>-rc.<N>")
	fs.StringVar(&runID, "run-id", "", "verification workflow run identifier")
	fs.StringVar(&verificationSummary, "verification-summary", "", "verification result summary")
	fs.StringVar(&out, "out", "", "output candidate record path")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	required := []struct {
		name  string
		value string
	}{
		{"manifest", manifestPath},
		{"manifest-sha256", manifestSHA},
		{"binary", binaryPath},
		{"image-identity", imageIdentityPath},
		{"candidate-version", candidateVersion},
		{"run-id", runID},
		{"verification-summary", verificationSummary},
		{"out", out},
	}
	for _, r := range required {
		if r.value == "" {
			return fmt.Errorf("-%s is required", r.name)
		}
	}
	if !isSHA(manifestSHA) {
		return errors.New("-manifest-sha256 must be 64 lowercase hex")
	}
	if !validRunID(runID) {
		return errors.New("-run-id is invalid")
	}

	assets, err := verifyAssets(manifestPath, manifestSHA, binaryPath, imageIdentityPath)
	if err != nil {
		return err
	}
	id, err := buildIdentity(assets, candidateVersion)
	if err != nil {
		return err
	}
	rec := CandidateRecordV2{
		RecordVersion:  candidateRecordVersionV2,
		CreatedAt:      formatRFC3339UTC(nowUTC()),
		Identity:       id,
		IdentitySHA256: identitySHA(id),
		Verification: Verification{
			Result:        "passed",
			Summary:       verificationSummary,
			WorkflowRunID: runID,
		},
	}
	if err := validateCandidateRecordV2(&rec); err != nil {
		return err
	}
	data, err := marshalCandidateRecordV2(rec)
	if err != nil {
		return err
	}
	return writeNewAtomic(out, data)
}
