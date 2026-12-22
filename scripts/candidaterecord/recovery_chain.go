package main

import (
	"errors"
	"fmt"
	"io"
)

type chainResult struct {
	record         CandidateRecord
	recordRaw      []byte
	recordSHA      string
	publicationSHA string
	evidences      []RecoveryEvidence
	evidenceRaw    [][]byte
	proof          *PromotionProof
	proofRawSHA    string
	finalCompleted bool
}

func loadRecoveryCandidateRecord(recordPath string) (CandidateRecord, []byte, error) {
	rec, raw, err := readCandidateRecord(recordPath)
	if err != nil {
		return CandidateRecord{}, nil, err
	}
	hist := rec.StatusHistory
	if rec.Status != statusFailed || len(hist) != 4 ||
		hist[0].Status != statusBuilt || hist[0].Source != sourceBuild ||
		hist[1].Status != statusVerified || hist[1].Source != sourceVerification ||
		hist[2].Status != statusApproved || hist[2].Source != sourceApproval ||
		hist[3].Status != statusFailed || hist[3].Source != sourcePromotion {
		return CandidateRecord{}, nil, errors.New("recovery requires a failed record with built -> verified -> approved -> failed status history")
	}
	if rec.Publication == nil {
		return CandidateRecord{}, nil, errors.New("failed candidate record is missing publication snapshot")
	}
	if rec.Failure == nil {
		return CandidateRecord{}, nil, errors.New("failed candidate record is missing failure record")
	}
	return rec, raw, nil
}

func publicationProgressVersionOf(rec CandidateRecord) (string, error) {
	if rec.Publication == nil {
		return "", errors.New("failed candidate record is missing publication snapshot")
	}
	switch rec.Publication.ProgressVersion {
	case publicationProgressVersionV1, publicationProgressVersionV2:
		return rec.Publication.ProgressVersion, nil
	default:
		return "", fmt.Errorf("unsupported publication progress_version %q", rec.Publication.ProgressVersion)
	}
}

// requireNewRecoveryCandidate enforces the 2C rule that new recovery attempts
// must bind a current v2 candidate record; historical v1 records remain
// read-only validation inputs.
func requireNewRecoveryCandidate(rec CandidateRecord) error {
	version, err := publicationProgressVersionOf(rec)
	if err != nil {
		return err
	}
	if version != publicationProgressVersionV2 {
		return fmt.Errorf("new recovery requires %s original candidate record; %s is historical read-only", publicationProgressVersionV2, publicationProgressVersionV1)
	}
	return nil
}

// classifyReleaseCreatedRecovery classifies the release_created state before a
// recovery attempt. For v2, transient uncertainty must remain pending (which
// is retryable), completed allows continuing independent steps, and failed
// represents a confirmed unrecoverable mismatch and is rejected. Historical
// v1 records keep their old read-only/recovery semantics.
func classifyReleaseCreatedRecovery(version, step string) (bool, error) {
	switch step {
	case stepPending:
		return true, nil
	case stepCompleted:
		return true, nil
	case stepFailed:
		if version == publicationProgressVersionV2 {
			return false, errors.New("release_created=failed indicates a confirmed unrecoverable mismatch and cannot be recovered automatically")
		}
		return true, nil
	default:
		return false, fmt.Errorf("invalid release_created step %q", step)
	}
}

func validateRecoveryTransitionForVersion(before, after PublicationSteps, version string) error {
	if before.FormalTagCreated != stepCompleted || after.FormalTagCreated != stepCompleted {
		return errors.New("formal_tag_created must remain completed during recovery")
	}
	if before.FormalTagDigestVerified == stepFailed {
		return errors.New("formal_tag_digest_verified=failed cannot be recovered")
	}
	if _, err := classifyReleaseCreatedRecovery(version, before.ReleaseCreated); err != nil {
		return err
	}
	regress := func(name, b, a string) error {
		if b == stepCompleted && a != stepCompleted {
			return fmt.Errorf("%s cannot regress from completed to %s", name, a)
		}
		return nil
	}
	if err := regress("formal_tag_created", before.FormalTagCreated, after.FormalTagCreated); err != nil {
		return err
	}
	if err := regress("formal_tag_digest_verified", before.FormalTagDigestVerified, after.FormalTagDigestVerified); err != nil {
		return err
	}
	if err := regress("latest_updated", before.LatestUpdated, after.LatestUpdated); err != nil {
		return err
	}
	if err := regress("release_created", before.ReleaseCreated, after.ReleaseCreated); err != nil {
		return err
	}
	if before.LatestUpdated == stepFailed && after.LatestUpdated != stepFailed && after.LatestUpdated != stepCompleted {
		return errors.New("latest_updated failed must retry to completed or fail again")
	}
	if version == publicationProgressVersionV1 && before.ReleaseCreated == stepFailed && after.ReleaseCreated != stepFailed && after.ReleaseCreated != stepCompleted {
		return errors.New("release_created failed must retry to completed or fail again")
	}
	return nil
}

func validateRecoveryTransition(before, after PublicationSteps) error {
	return validateRecoveryTransitionForVersion(before, after, publicationProgressVersionV1)
}

func validateEvidenceProof(ev *RecoveryEvidence, i int, prev *RecoveryEvidence, rec CandidateRecord, proof *PromotionProof, proofRawSHA string) error {
	if ev.Proof == nil {
		return nil
	}
	b := ev.Proof
	if proof == nil {
		return errors.New("promotion proof file is required")
	}
	if proofRawSHA != b.ProofSHA256 {
		return errors.New("proof file SHA-256 does not match proof binding")
	}
	if proof.ProofVersion != b.ProofVersion || proof.CandidateDigest != b.CandidateDigest ||
		proof.FormalTag != b.FormalTag || proof.FormalTagReference != b.FormalTagReference ||
		proof.ResolvedDigest != b.ResolvedDigest || proof.WorkflowRunID != b.WorkflowRunID {
		return errors.New("promotion proof file fields do not match proof binding")
	}
	switch ev.StateBefore.FormalTagDigestVerified {
	case stepCompleted:
		if i == 0 {
			if rec.Promotion == nil {
				return errors.New("original failed record must contain promotion binding when digest verification was completed")
			}
			if rec.Promotion.ProofVersion != b.ProofVersion || rec.Promotion.ProofSHA256 != b.ProofSHA256 {
				return errors.New("proof does not match original promotion binding")
			}
			if b.WorkflowRunID != ev.OriginalAttempt.WorkflowRunID {
				return errors.New("reused proof workflow_run_id must equal the original attempt run")
			}
		} else {
			if prev == nil || prev.Proof == nil {
				return errors.New("previous recovery evidence must contain the reused proof binding")
			}
			if *b != *prev.Proof {
				return errors.New("proof binding must be reused unchanged")
			}
		}
	case stepPending:
		if ev.StateAfter.FormalTagDigestVerified != stepCompleted {
			return errors.New("proof binding requires completed digest verification")
		}
		if b.WorkflowRunID != ev.WorkflowRunID {
			return errors.New("newly generated proof workflow_run_id must equal the recovery run")
		}
		if rec.Promotion != nil {
			return errors.New("new proof cannot be generated when the original record already has a promotion binding")
		}
		if i > 0 && prev != nil && prev.Proof != nil {
			return errors.New("new proof cannot reuse an existing recovery proof binding")
		}
	default:
		return errors.New("formal_tag_digest_verified=failed cannot carry recovery proof")
	}
	return nil
}

func verifyRecoveryChain(recordPath string, evidencePaths []string, proofPath string, requireCompleted bool) (*chainResult, error) {
	if len(evidencePaths) == 0 {
		return nil, errors.New("at least one -evidence is required")
	}
	rec, recRaw, err := loadRecoveryCandidateRecord(recordPath)
	if err != nil {
		return nil, err
	}
	version, err := publicationProgressVersionOf(rec)
	if err != nil {
		return nil, err
	}
	recordSHA := sha256Hex(recRaw)
	publicationSHA := canonicalPublicationSHA(*rec.Publication)

	evs := make([]RecoveryEvidence, 0, len(evidencePaths))
	raws := make([][]byte, 0, len(evidencePaths))
	for i, p := range evidencePaths {
		ev, raw, err := readRecoveryEvidenceForVersion(p, version)
		if err != nil {
			return nil, err
		}
		if ev.Attempt != i+1 {
			return nil, fmt.Errorf("evidence %d has attempt %d, want %d", i+1, ev.Attempt, i+1)
		}
		evs = append(evs, ev)
		raws = append(raws, raw)
	}

	needProof := false
	for i := range evs {
		if evs[i].Proof != nil {
			needProof = true
		}
	}
	if needProof && proofPath == "" {
		return nil, errors.New("promotion proof file is required for evidence carrying a proof binding")
	}
	if !needProof && proofPath != "" {
		return nil, errors.New("unexpected promotion proof file for evidence without proof binding")
	}
	var proof *PromotionProof
	var proofRawSHA string
	if needProof {
		p, h, err := readPromotionProof(proofPath)
		if err != nil {
			return nil, err
		}
		proof = &p
		proofRawSHA = h
	}

	expectedCandidate := RecoveryCandidate{
		RecordSHA256:   recordSHA,
		IdentitySHA256: rec.IdentitySHA256,
		Digest:         rec.Identity.Image.Digest,
	}
	expectedOriginal := RecoveryOriginalAttempt{
		WorkflowRunID:      rec.Publication.WorkflowRunID,
		FormalTag:          rec.Publication.FormalTag,
		FormalTagReference: rec.Publication.FormalTagReference,
		PublicationSHA256:  publicationSHA,
	}
	failedTime, ok := parseRFC3339UTC(rec.StatusHistory[3].At)
	if !ok {
		return nil, errors.New("failed event time is invalid")
	}
	seenRuns := map[string]bool{expectedOriginal.WorkflowRunID: true}
	var prev *RecoveryEvidence
	var prevRaw []byte
	var prevRecoveredAt = failedTime

	for i := range evs {
		ev := &evs[i]
		if ev.Candidate != expectedCandidate {
			return nil, fmt.Errorf("evidence %d candidate binding mismatch", i+1)
		}
		if ev.OriginalAttempt != expectedOriginal {
			return nil, fmt.Errorf("evidence %d original_attempt binding mismatch", i+1)
		}
		recoveredAt, ok := parseRFC3339UTC(ev.RecoveredAt)
		if !ok {
			return nil, fmt.Errorf("evidence %d recovered_at is invalid", i+1)
		}
		if i == 0 {
			if ev.StateBefore != rec.Publication.Steps {
				return nil, errors.New("attempt 1 state_before must equal the original publication snapshot")
			}
			if recoveredAt.Before(failedTime) {
				return nil, errors.New("attempt 1 recovered_at must not precede the failed event time")
			}
		} else {
			if ev.PreviousEvidenceSHA256 == nil || *ev.PreviousEvidenceSHA256 != sha256Hex(prevRaw) {
				return nil, fmt.Errorf("evidence %d previous_evidence_sha256 mismatch", i+1)
			}
			if prev.Result != "failed" {
				return nil, errors.New("cannot continue a recovery chain after a completed attempt")
			}
			if prev.StateAfter.FormalTagDigestVerified == stepFailed {
				return nil, errors.New("cannot continue recovery after confirmed digest mismatch")
			}
			if ev.StateBefore != prev.StateAfter {
				return nil, fmt.Errorf("evidence %d state_before must equal previous state_after", i+1)
			}
			if recoveredAt.Before(prevRecoveredAt) {
				return nil, fmt.Errorf("evidence %d recovered_at must be non-decreasing", i+1)
			}
		}
		if ev.StateBefore.FormalTagCreated != stepCompleted {
			return nil, fmt.Errorf("evidence %d cannot recover when formal_tag_created is not completed", i+1)
		}
		if ev.StateBefore.FormalTagDigestVerified == stepFailed {
			return nil, fmt.Errorf("evidence %d cannot recover after confirmed digest mismatch", i+1)
		}
		if seenRuns[ev.WorkflowRunID] {
			return nil, fmt.Errorf("evidence %d reuses workflow_run_id %q", i+1, ev.WorkflowRunID)
		}
		seenRuns[ev.WorkflowRunID] = true
		if err := validateRecoveryTransitionForVersion(ev.StateBefore, ev.StateAfter, version); err != nil {
			return nil, fmt.Errorf("evidence %d: %w", i+1, err)
		}
		if err := validateEvidenceProof(ev, i, prev, rec, proof, proofRawSHA); err != nil {
			return nil, fmt.Errorf("evidence %d: %w", i+1, err)
		}
		if ev.Latest != nil && ev.Latest.Reference != derivedLatestReference(rec.Identity.Image.Reference) {
			return nil, fmt.Errorf("evidence %d latest.reference does not match candidate image repository", i+1)
		}
		if ev.Release != nil && ev.Release.Repository != rec.Identity.Project.Repository {
			return nil, fmt.Errorf("evidence %d release.repository does not match project repository", i+1)
		}
		prev = ev
		prevRaw = raws[i]
		prevRecoveredAt = recoveredAt
	}

	final := evs[len(evs)-1]
	if requireCompleted && final.Result != "completed" {
		return nil, errors.New("final recovery evidence must be completed")
	}
	return &chainResult{
		record:         rec,
		recordRaw:      recRaw,
		recordSHA:      recordSHA,
		publicationSHA: publicationSHA,
		evidences:      evs,
		evidenceRaw:    raws,
		proof:          proof,
		proofRawSHA:    proofRawSHA,
		finalCompleted: final.Result == "completed",
	}, nil
}

func cmdVerifyRecoveryChain(args []string, stderr io.Writer) error {
	var candidateRecord, promotionProof string
	var evidence stringList
	fs := newFlagSet("verify-recovery-chain", stderr)
	fs.StringVar(&candidateRecord, "candidate-record", "", "original failed candidate record path")
	fs.Var(&evidence, "evidence", "recovery-evidence-v1 path (repeatable, attempt order)")
	fs.StringVar(&promotionProof, "promotion-proof", "", "promotion-proof-v1 path (required when evidence carries a proof binding)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if candidateRecord == "" {
		return errors.New("-candidate-record is required")
	}
	if len(evidence) == 0 {
		return errors.New("at least one -evidence is required")
	}
	_, err := verifyRecoveryChain(candidateRecord, []string(evidence), promotionProof, false)
	return err
}

func cmdVerifyCompletion(args []string, stderr io.Writer) error {
	var candidateRecord, promotionProof, completionPath string
	var evidence stringList
	fs := newFlagSet("verify-completion", stderr)
	fs.StringVar(&candidateRecord, "candidate-record", "", "original failed candidate record path")
	fs.Var(&evidence, "evidence", "recovery-evidence-v1 path (repeatable, attempt order)")
	fs.StringVar(&completionPath, "completion", "", "promotion-completion-v1 path")
	fs.StringVar(&promotionProof, "promotion-proof", "", "promotion-proof-v1 path (required when evidence carries a proof binding)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if candidateRecord == "" {
		return errors.New("-candidate-record is required")
	}
	if len(evidence) == 0 {
		return errors.New("at least one -evidence is required")
	}
	if completionPath == "" {
		return errors.New("-completion is required")
	}
	chain, err := verifyRecoveryChain(candidateRecord, []string(evidence), promotionProof, true)
	if err != nil {
		return err
	}
	comp, _, err := readPromotionCompletion(completionPath)
	if err != nil {
		return err
	}
	finalIdx := len(chain.evidences) - 1
	final := &chain.evidences[finalIdx]
	finalRaw := chain.evidenceRaw[finalIdx]
	if final.Result != "completed" || final.CompletionID == nil {
		return errors.New("final recovery evidence must be completed with completion_id")
	}
	if *final.CompletionID != comp.CompletionID {
		return errors.New("completion_id must match the final recovery evidence")
	}
	if comp.Candidate != final.Candidate {
		return errors.New("completion candidate does not match final evidence")
	}
	if comp.FinalEvidence.Attempt != final.Attempt {
		return errors.New("final_evidence.attempt does not match final evidence")
	}
	if comp.FinalEvidence.EvidenceSHA256 != sha256Hex(finalRaw) {
		return errors.New("final_evidence.evidence_sha256 does not match final evidence bytes")
	}
	if comp.FinalEvidence.WorkflowRunID != final.WorkflowRunID || comp.WorkflowRunID != final.WorkflowRunID {
		return errors.New("completion workflow_run_id does not match final evidence")
	}
	completedAt, ok := parseRFC3339UTC(comp.CompletedAt)
	if !ok {
		return errors.New("completed_at is invalid")
	}
	finalRecoveredAt, ok := parseRFC3339UTC(final.RecoveredAt)
	if !ok || completedAt.Before(finalRecoveredAt) {
		return errors.New("completed_at must not precede final evidence recovered_at")
	}
	if final.Proof == nil || comp.Proof != *final.Proof {
		return errors.New("completion proof does not match final evidence proof binding")
	}
	expectedRelease, err := expectedCompletionRelease(chain)
	if err != nil {
		return err
	}
	if comp.Release != expectedRelease {
		return errors.New("completion release does not match final evidence release")
	}
	derivedLatest := derivedLatestReference(chain.record.Identity.Image.Reference)
	if comp.Latest.Reference != derivedLatest {
		return errors.New("completion latest.reference does not match candidate image repository")
	}
	if comp.Latest.Digest != chain.record.Identity.Image.Digest {
		return errors.New("completion latest.digest does not match candidate image digest")
	}
	if chain.record.Publication.Steps.LatestUpdated == stepCompleted {
		for i := range chain.evidences {
			if chain.evidences[i].Latest != nil {
				return errors.New("recovery evidence must not contain latest when original publication snapshot already completed latest_updated")
			}
		}
		if chain.record.Publication.ProgressVersion == publicationProgressVersionV2 && chain.record.Publication.Latest == nil {
			return errors.New("original v2 publication snapshot completed latest_updated without latest evidence")
		}
		if comp.Latest.Digest != chain.record.Publication.Digest {
			return errors.New("completion latest.digest must equal original publication digest")
		}
	} else {
		var latestEv *RecoveryEvidence
		count := 0
		for i := range chain.evidences {
			ev := &chain.evidences[i]
			if ev.StateBefore.LatestUpdated != stepCompleted && ev.StateAfter.LatestUpdated == stepCompleted {
				count++
				latestEv = ev
			}
		}
		if count != 1 || latestEv == nil || latestEv.Latest == nil {
			return errors.New("recovery chain must contain exactly one first transition completing latest_updated with latest evidence")
		}
		if comp.Latest.Reference != latestEv.Latest.Reference || comp.Latest.Digest != latestEv.Latest.ObservedDigest {
			return errors.New("completion latest must match the recovery evidence that first completed latest_updated")
		}
	}
	return nil
}

func expectedCompletionRelease(chain *chainResult) (RecoveryRelease, error) {
	if chain.record.Publication.Steps.ReleaseCreated == stepCompleted {
		pubRelease := chain.record.Publication.Release
		if pubRelease == nil {
			return RecoveryRelease{}, errors.New("original publication snapshot completed release_created without release evidence")
		}
		return RecoveryRelease{
			Repository: pubRelease.Repository,
			Tag:        pubRelease.Tag,
			URL:        pubRelease.URL,
			Draft:      pubRelease.Draft,
			Prerelease: pubRelease.Prerelease,
		}, nil
	}
	var releaseEv *RecoveryEvidence
	count := 0
	for i := range chain.evidences {
		ev := &chain.evidences[i]
		if ev.StateBefore.ReleaseCreated != stepCompleted && ev.StateAfter.ReleaseCreated == stepCompleted {
			count++
			releaseEv = ev
		}
	}
	if count != 1 || releaseEv == nil || releaseEv.Release == nil {
		return RecoveryRelease{}, errors.New("recovery chain must contain exactly one first transition completing release_created with release evidence")
	}
	return *releaseEv.Release, nil
}
