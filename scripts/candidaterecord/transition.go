package main

import (
	"errors"
	"fmt"
	"io"
	"reflect"
)

func cmdTransition(args []string, stderr io.Writer) error {
	var recordPath, manifestPath, manifestSHA, binaryPath, imageIdentityPath string
	var to, runID, out string
	var verificationSummary, approver, environment, approvedAt, failureReason string
	var publicationProgressPath, promotionProofPath string
	fs := newFlagSet("transition", stderr)
	fs.StringVar(&recordPath, "record", "", "source candidate record path")
	fs.StringVar(&manifestPath, "manifest", "", "final build-manifest.json path")
	fs.StringVar(&manifestSHA, "manifest-sha256", "", "SHA-256 of final build-manifest.json bytes")
	fs.StringVar(&binaryPath, "binary", "", "collected binary path")
	fs.StringVar(&imageIdentityPath, "image-identity", "", "image-identity-record-v2 path")
	fs.StringVar(&to, "to", "", "target status: verified, approved, published or failed")
	fs.StringVar(&runID, "run-id", "", "workflow run identifier")
	fs.StringVar(&out, "out", "", "output candidate record path")
	fs.StringVar(&verificationSummary, "verification-summary", "", "verification summary (for -to verified)")
	fs.StringVar(&approver, "approver", "", "approver identity (for -to approved)")
	fs.StringVar(&environment, "environment", "", "GitHub Environment name (for -to approved)")
	fs.StringVar(&approvedAt, "approved-at", "", "approval time in RFC3339 UTC (for -to approved)")
	fs.StringVar(&failureReason, "failure-reason", "", "failure reason (for -to failed)")
	fs.StringVar(&publicationProgressPath, "publication-progress", "", "publication-progress-v2 path (new flow)")
	fs.StringVar(&promotionProofPath, "promotion-proof", "", "promotion-proof-v1 path")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	required := []struct {
		name  string
		value string
	}{
		{"record", recordPath},
		{"manifest", manifestPath},
		{"manifest-sha256", manifestSHA},
		{"binary", binaryPath},
		{"image-identity", imageIdentityPath},
		{"to", to},
		{"run-id", runID},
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
	if samePath(recordPath, out) {
		return errors.New("transition input record and output paths must be different files")
	}

	rec, _, err := readCandidateRecord(recordPath)
	if err != nil {
		return err
	}
	assets, err := verifyAssets(manifestPath, manifestSHA, binaryPath, imageIdentityPath)
	if err != nil {
		return err
	}
	id, err := buildIdentity(assets, rec.Identity.CandidateVersion)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(id, rec.Identity) {
		return errors.New("candidate identity drift: verified assets do not match source record identity")
	}
	if identitySHA(id) != rec.IdentitySHA256 {
		return errors.New("candidate identity_sha256 drift: verified assets do not match source record")
	}

	source := ""
	switch {
	case rec.Status == statusBuilt && to == statusVerified:
		source = sourceVerification
	case rec.Status == statusBuilt && to == statusFailed:
		source = sourceVerification
	case rec.Status == statusVerified && to == statusApproved:
		source = sourceApproval
	case rec.Status == statusVerified && to == statusFailed:
		source = sourcePromotion
	case rec.Status == statusApproved && to == statusPublished:
		source = sourcePromotion
	case rec.Status == statusApproved && to == statusFailed:
		source = sourcePromotion
	default:
		return fmt.Errorf("transition %s -> %s is not allowed", rec.Status, to)
	}

	switch to {
	case statusVerified:
		if verificationSummary == "" {
			return errors.New("-verification-summary is required for -to verified")
		}
		if approver != "" || environment != "" || approvedAt != "" || failureReason != "" ||
			publicationProgressPath != "" || promotionProofPath != "" {
			return errors.New("unexpected flags for -to verified")
		}
	case statusApproved:
		if approver == "" || environment == "" || approvedAt == "" {
			return errors.New("-approver, -environment and -approved-at are required for -to approved")
		}
		if verificationSummary != "" || failureReason != "" || publicationProgressPath != "" || promotionProofPath != "" {
			return errors.New("unexpected flags for -to approved")
		}
	case statusPublished:
		if publicationProgressPath == "" || promotionProofPath == "" {
			return errors.New("-promotion-proof and -publication-progress are required for -to published")
		}
		if verificationSummary != "" || approver != "" || environment != "" || approvedAt != "" || failureReason != "" {
			return errors.New("unexpected flags for -to published")
		}
	case statusFailed:
		if failureReason == "" {
			return errors.New("-failure-reason is required for -to failed")
		}
		if verificationSummary != "" || approver != "" || environment != "" || approvedAt != "" {
			return errors.New("unexpected flags for -to failed")
		}
		if rec.Status == statusApproved {
			if publicationProgressPath == "" {
				return errors.New("-publication-progress is required for approved -> failed")
			}
		} else if publicationProgressPath != "" || promotionProofPath != "" {
			return errors.New("-publication-progress and -promotion-proof are only allowed for approved -> failed")
		}
	default:
		return fmt.Errorf("unsupported -to target %q", to)
	}

	atTime := nowUTC()
	at := formatRFC3339UTC(atTime)
	prevEvent := rec.StatusHistory[len(rec.StatusHistory)-1]
	prevTime, ok := parseRFC3339UTC(prevEvent.At)
	if !ok {
		return errors.New("source record last event time is invalid")
	}
	if atTime.Before(prevTime) {
		return errors.New("current time precedes last status event time")
	}

	newRec := rec
	newRec.Status = to
	newRec.StatusHistory = append(append([]StatusEvent(nil), rec.StatusHistory...), StatusEvent{
		Status: to,
		At:     at,
		RunID:  runID,
		Source: source,
	})

	switch {
	case rec.Status == statusBuilt && to == statusVerified:
		newRec.Verification = &Verification{Result: "passed", Summary: verificationSummary, WorkflowRunID: runID}
	case rec.Status == statusBuilt && to == statusFailed:
		newRec.Failure = &Failure{Reason: failureReason, WorkflowRunID: runID}
	case rec.Status == statusVerified && to == statusApproved:
		approvedTime, ok := parseRFC3339UTC(approvedAt)
		if !ok {
			return errors.New("-approved-at must be RFC3339 UTC (Z)")
		}
		verifiedTime, ok := parseRFC3339UTC(rec.StatusHistory[1].At)
		if !ok {
			return errors.New("source verified event time is invalid")
		}
		if approvedTime.Before(verifiedTime) || approvedTime.After(atTime) {
			return errors.New("-approved-at must be between verified and approved event times")
		}
		newRec.Approval = &Approval{
			Approver:      approver,
			ApprovedAt:    approvedAt,
			Environment:   environment,
			WorkflowRunID: runID,
		}
	case rec.Status == statusVerified && to == statusFailed:
		newRec.Failure = &Failure{Reason: failureReason, WorkflowRunID: runID}
	case rec.Status == statusApproved && to == statusPublished:
		proof, proofSHA, err := readPromotionProof(promotionProofPath)
		if err != nil {
			return err
		}
		if err := validateProofAgainstIdentity(proof, rec.Identity, runID); err != nil {
			return err
		}
		pub, err := readPublicationProgress(publicationProgressPath)
		if err != nil {
			return err
		}
		if err := requireCurrentPublicationProgress(pub, "new transition -to published"); err != nil {
			return err
		}
		if err := validatePublicationForRecord(pub, rec.Identity, runID); err != nil {
			return err
		}
		if !allStepsCompleted(pub.Steps) {
			return errors.New("published requires all publication steps completed")
		}
		newRec.Promotion = &PromotionBinding{ProofVersion: proof.ProofVersion, ProofSHA256: proofSHA}
		newRec.Publication = &pub
	case rec.Status == statusApproved && to == statusFailed:
		pub, err := readPublicationProgress(publicationProgressPath)
		if err != nil {
			return err
		}
		if err := requireCurrentPublicationProgress(pub, "new transition approved -> failed"); err != nil {
			return err
		}
		if err := validatePublicationForRecord(pub, rec.Identity, runID); err != nil {
			return err
		}
		if allStepsCompleted(pub.Steps) {
			return errors.New("approved -> failed requires an incomplete publication snapshot")
		}
		if pub.Steps.FormalTagDigestVerified == stepCompleted {
			if promotionProofPath == "" {
				return errors.New("-promotion-proof is required when formal_tag_digest_verified is completed")
			}
			proof, proofSHA, err := readPromotionProof(promotionProofPath)
			if err != nil {
				return err
			}
			if err := validateProofAgainstIdentity(proof, rec.Identity, runID); err != nil {
				return err
			}
			newRec.Promotion = &PromotionBinding{ProofVersion: proof.ProofVersion, ProofSHA256: proofSHA}
		} else if promotionProofPath != "" {
			return errors.New("-promotion-proof must not be provided unless formal_tag_digest_verified is completed")
		}
		newRec.Failure = &Failure{Reason: failureReason, WorkflowRunID: runID}
		newRec.Publication = &pub
	}

	if err := validateRecord(&newRec); err != nil {
		return err
	}
	data, err := marshalRecord(newRec)
	if err != nil {
		return err
	}
	return writeNewAtomic(out, data)
}
