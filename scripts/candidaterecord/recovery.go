package main

import (
	"errors"
	"fmt"
	"os"
)

const (
	recoveryEvidenceVersion    = "recovery-evidence-v1"
	promotionCompletionVersion = "promotion-completion-v1"
)

type RecoveryCandidate struct {
	RecordSHA256   string `json:"record_sha256"`
	IdentitySHA256 string `json:"identity_sha256"`
	Digest         string `json:"digest"`
}

type RecoveryOriginalAttempt struct {
	WorkflowRunID      string `json:"workflow_run_id"`
	FormalTag          string `json:"formal_tag"`
	FormalTagReference string `json:"formal_tag_reference"`
	PublicationSHA256  string `json:"publication_sha256"`
}

type RecoveryProofBinding struct {
	ProofVersion       string `json:"proof_version"`
	ProofSHA256        string `json:"proof_sha256"`
	CandidateDigest    string `json:"candidate_digest"`
	FormalTag          string `json:"formal_tag"`
	FormalTagReference string `json:"formal_tag_reference"`
	ResolvedDigest     string `json:"resolved_digest"`
	WorkflowRunID      string `json:"workflow_run_id"`
}

type RecoveryLatest struct {
	Reference      string `json:"reference"`
	ObservedDigest string `json:"observed_digest"`
}

type RecoveryRelease struct {
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	URL        string `json:"url"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

type RecoveryEvidence struct {
	EvidenceVersion        string                  `json:"evidence_version"`
	Attempt                int                     `json:"attempt"`
	CompletionID           *string                 `json:"completion_id,omitempty"`
	WorkflowRunID          string                  `json:"workflow_run_id"`
	RecoveredAt            string                  `json:"recovered_at"`
	Candidate              RecoveryCandidate       `json:"candidate"`
	OriginalAttempt        RecoveryOriginalAttempt `json:"original_attempt"`
	PreviousEvidenceSHA256 *string                 `json:"previous_evidence_sha256,omitempty"`
	StateBefore            PublicationSteps        `json:"state_before"`
	StateAfter             PublicationSteps        `json:"state_after"`
	Proof                  *RecoveryProofBinding   `json:"proof,omitempty"`
	Latest                 *RecoveryLatest         `json:"latest,omitempty"`
	Release                *RecoveryRelease        `json:"release,omitempty"`
	Result                 string                  `json:"result"`
	RemainingSteps         []string                `json:"remaining_steps"`
	FailureReason          *string                 `json:"failure_reason,omitempty"`
}

type CompletionFinalEvidence struct {
	Attempt        int    `json:"attempt"`
	EvidenceSHA256 string `json:"evidence_sha256"`
	WorkflowRunID  string `json:"workflow_run_id"`
}

type CompletionLatest struct {
	Reference string `json:"reference"`
	Digest    string `json:"digest"`
}

type PromotionCompletion struct {
	CompletionVersion string                  `json:"completion_version"`
	CompletionID      string                  `json:"completion_id"`
	Result            string                  `json:"result"`
	CompletedAt       string                  `json:"completed_at"`
	WorkflowRunID     string                  `json:"workflow_run_id"`
	Candidate         RecoveryCandidate       `json:"candidate"`
	FinalEvidence     CompletionFinalEvidence `json:"final_evidence"`
	Proof             RecoveryProofBinding    `json:"proof"`
	Latest            CompletionLatest        `json:"latest"`
	Release           RecoveryRelease         `json:"release"`
}

var (
	recoveryEvidenceJSONKeys    = collectJSONKeys(RecoveryEvidence{})
	promotionCompletionJSONKeys = collectJSONKeys(PromotionCompletion{})
)

func remainingStepsForVersion(steps PublicationSteps, version string) []string {
	fields, err := publicationStepFields(version, steps)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, f := range fields {
		if f.value != stepCompleted {
			out = append(out, f.name)
		}
	}
	return out
}

func remainingStepsFor(steps PublicationSteps) []string {
	return remainingStepsForVersion(steps, publicationProgressVersionV1)
}

func validateRecoveryProofBinding(pb *RecoveryProofBinding, candidateDigest string) error {
	if pb == nil {
		return errors.New("proof binding is missing")
	}
	if pb.ProofVersion != promotionProofVersion {
		return errors.New("proof.proof_version must be promotion-proof-v1")
	}
	if !isSHA(pb.ProofSHA256) {
		return errors.New("proof.proof_sha256 is invalid")
	}
	if !isDigest(pb.CandidateDigest) {
		return errors.New("proof.candidate_digest is invalid")
	}
	if !validFormalTag(pb.FormalTag) {
		return errors.New("proof.formal_tag is invalid")
	}
	if !validFormalTagReference(pb.FormalTagReference, pb.FormalTag) {
		return errors.New("proof.formal_tag_reference is invalid")
	}
	if !isDigest(pb.ResolvedDigest) {
		return errors.New("proof.resolved_digest is invalid")
	}
	if !validRunID(pb.WorkflowRunID) {
		return errors.New("proof.workflow_run_id is invalid")
	}
	if pb.CandidateDigest != candidateDigest || pb.ResolvedDigest != candidateDigest {
		return errors.New("proof digests must equal candidate digest")
	}
	return nil
}

func validateRecoveryLatest(l *RecoveryLatest, candidateDigest string) error {
	if l == nil {
		return errors.New("latest evidence is missing")
	}
	if !validLatestReference(l.Reference) {
		return errors.New("latest.reference is invalid")
	}
	if !isDigest(l.ObservedDigest) {
		return errors.New("latest.observed_digest is invalid")
	}
	if l.ObservedDigest != candidateDigest {
		return errors.New("latest.observed_digest must equal candidate digest")
	}
	return nil
}

func validateRecoveryRelease(r *RecoveryRelease, expectedTag string) error {
	if r == nil {
		return errors.New("release evidence is missing")
	}
	if !validRepo(r.Repository) {
		return errors.New("release.repository is invalid")
	}
	if r.Tag != expectedTag || !validFormalTag(r.Tag) {
		return errors.New("release.tag must equal the original formal tag")
	}
	if r.URL != "https://github.com/"+r.Repository+"/releases/tag/"+r.Tag {
		return errors.New("release.url must be derived from repository and tag")
	}
	if r.Draft || r.Prerelease {
		return errors.New("release must not be draft or prerelease")
	}
	return nil
}

func validateEvidenceSchema(ev *RecoveryEvidence) error {
	return validateEvidenceSchemaForVersion(ev, publicationProgressVersionV1)
}

func validateEvidenceSchemaForVersion(ev *RecoveryEvidence, version string) error {
	if ev.EvidenceVersion != recoveryEvidenceVersion {
		return errors.New("evidence_version must be recovery-evidence-v1")
	}
	if ev.Attempt < 1 {
		return errors.New("attempt must be a positive integer")
	}
	if !isSHA(ev.Candidate.RecordSHA256) || !isSHA(ev.Candidate.IdentitySHA256) || !isDigest(ev.Candidate.Digest) {
		return errors.New("candidate binding fields are invalid")
	}
	oa := ev.OriginalAttempt
	if !validRunID(oa.WorkflowRunID) || !validFormalTag(oa.FormalTag) ||
		!validFormalTagReference(oa.FormalTagReference, oa.FormalTag) || !isSHA(oa.PublicationSHA256) {
		return errors.New("original_attempt fields are invalid")
	}
	if !validRunID(ev.WorkflowRunID) {
		return errors.New("workflow_run_id is invalid")
	}
	if _, ok := parseRFC3339UTC(ev.RecoveredAt); !ok {
		return errors.New("recovered_at must be RFC3339 UTC (Z)")
	}
	if ev.Attempt == 1 {
		if ev.PreviousEvidenceSHA256 != nil {
			return errors.New("attempt 1 must omit previous_evidence_sha256")
		}
	} else {
		if ev.PreviousEvidenceSHA256 == nil || !isSHA(*ev.PreviousEvidenceSHA256) {
			return errors.New("attempt > 1 requires a valid previous_evidence_sha256")
		}
	}
	if err := validateStepsValuesForVersion(version, ev.StateBefore); err != nil {
		return fmt.Errorf("state_before: %w", err)
	}
	if err := validateStepsValuesForVersion(version, ev.StateAfter); err != nil {
		return fmt.Errorf("state_after: %w", err)
	}
	if ev.Result != "completed" && ev.Result != "failed" {
		return errors.New("result must be completed or failed")
	}
	allDone := allStepsCompleted(ev.StateAfter)
	if (ev.Result == "completed") != allDone {
		return errors.New("result must be completed when and only when all state_after steps are completed")
	}
	if ev.Result == "completed" {
		if ev.CompletionID == nil || !validUUIDv4(*ev.CompletionID) {
			return errors.New("completed evidence requires a canonical lowercase UUIDv4 completion_id")
		}
		if ev.FailureReason != nil {
			return errors.New("completed evidence must omit failure_reason")
		}
	} else {
		if ev.CompletionID != nil {
			return errors.New("failed evidence must omit completion_id")
		}
		if ev.FailureReason == nil || !validSpaceText(*ev.FailureReason, 512) {
			return errors.New("failed evidence requires a valid failure_reason")
		}
	}
	if ev.RemainingSteps == nil {
		return errors.New("remaining_steps is required")
	}
	if !equalStrings(ev.RemainingSteps, remainingStepsForVersion(ev.StateAfter, version)) {
		return errors.New("remaining_steps must equal the non-completed state_after steps in fixed order")
	}
	if ev.StateAfter.FormalTagDigestVerified == stepCompleted {
		if ev.Proof == nil {
			return errors.New("completed digest verification requires a proof binding")
		}
		if err := validateRecoveryProofBinding(ev.Proof, ev.Candidate.Digest); err != nil {
			return err
		}
		if ev.Proof.FormalTag != oa.FormalTag || ev.Proof.FormalTagReference != oa.FormalTagReference {
			return errors.New("proof binding must match original_attempt formal tag/reference")
		}
	} else if ev.Proof != nil {
		return errors.New("proof binding is only allowed when formal_tag_digest_verified is completed")
	}
	newlyLatest := ev.StateBefore.LatestUpdated != stepCompleted && ev.StateAfter.LatestUpdated == stepCompleted
	if (ev.Latest != nil) != newlyLatest {
		return errors.New("latest evidence must exist exactly when latest_updated is newly completed")
	}
	if ev.Latest != nil {
		if err := validateRecoveryLatest(ev.Latest, ev.Candidate.Digest); err != nil {
			return err
		}
	}
	newlyRelease := ev.StateBefore.ReleaseCreated != stepCompleted && ev.StateAfter.ReleaseCreated == stepCompleted
	if (ev.Release != nil) != newlyRelease {
		return errors.New("release evidence must exist exactly when release_created is newly completed")
	}
	if ev.Release != nil {
		if err := validateRecoveryRelease(ev.Release, oa.FormalTag); err != nil {
			return err
		}
	}
	if ev.Result == "completed" && version == publicationProgressVersionV1 && ev.Release == nil {
		return errors.New("completed recovery evidence must include release verification")
	}
	return nil
}

func validateCompletionSchema(c *PromotionCompletion) error {
	if c.CompletionVersion != promotionCompletionVersion {
		return errors.New("completion_version must be promotion-completion-v1")
	}
	if !validUUIDv4(c.CompletionID) {
		return errors.New("completion_id must be a canonical lowercase UUIDv4")
	}
	if c.Result != "completed" {
		return errors.New("completion result must be completed")
	}
	if _, ok := parseRFC3339UTC(c.CompletedAt); !ok {
		return errors.New("completed_at must be RFC3339 UTC (Z)")
	}
	if !validRunID(c.WorkflowRunID) {
		return errors.New("workflow_run_id is invalid")
	}
	if !isSHA(c.Candidate.RecordSHA256) || !isSHA(c.Candidate.IdentitySHA256) || !isDigest(c.Candidate.Digest) {
		return errors.New("candidate binding fields are invalid")
	}
	if c.FinalEvidence.Attempt < 1 || !isSHA(c.FinalEvidence.EvidenceSHA256) || !validRunID(c.FinalEvidence.WorkflowRunID) {
		return errors.New("final_evidence fields are invalid")
	}
	if err := validateRecoveryProofBinding(&c.Proof, c.Candidate.Digest); err != nil {
		return err
	}
	if !validLatestReference(c.Latest.Reference) || !isDigest(c.Latest.Digest) {
		return errors.New("latest fields are invalid")
	}
	if c.Latest.Digest != c.Candidate.Digest {
		return errors.New("latest.digest must equal candidate digest")
	}
	return validateRecoveryRelease(&c.Release, c.Proof.FormalTag)
}

func readRecoveryEvidence(path string) (RecoveryEvidence, []byte, error) {
	return readRecoveryEvidenceForVersion(path, publicationProgressVersionV1)
}

func readRecoveryEvidenceForVersion(path, version string) (RecoveryEvidence, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return RecoveryEvidence{}, nil, fmt.Errorf("read recovery evidence %s: %w", path, err)
	}
	var ev RecoveryEvidence
	if err := decodeStrict(data, recoveryEvidenceJSONKeys, &ev); err != nil {
		return RecoveryEvidence{}, nil, fmt.Errorf("recovery evidence %s: %w", path, err)
	}
	if err := validateEvidenceSchemaForVersion(&ev, version); err != nil {
		return RecoveryEvidence{}, nil, fmt.Errorf("recovery evidence %s: %w", path, err)
	}
	return ev, data, nil
}

func readPromotionCompletion(path string) (PromotionCompletion, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return PromotionCompletion{}, nil, fmt.Errorf("read promotion completion %s: %w", path, err)
	}
	var c PromotionCompletion
	if err := decodeStrict(data, promotionCompletionJSONKeys, &c); err != nil {
		return PromotionCompletion{}, nil, fmt.Errorf("promotion completion %s: %w", path, err)
	}
	if err := validateCompletionSchema(&c); err != nil {
		return PromotionCompletion{}, nil, fmt.Errorf("promotion completion %s: %w", path, err)
	}
	return c, data, nil
}
