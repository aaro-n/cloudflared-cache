package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

const (
	tagAuditPending = "pending"
	tagAuditPassed  = "passed"
	tagAuditFailed  = "failed"
)

// GitProjectTagRelease is the Release identity carried by a post-release
// ordinary Git project tag audit record. It is not a versioned schema.
type GitProjectTagRelease struct {
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	ReleaseID  int64  `json:"release_id"`
}

// GitProjectTagVerification is the ordinary audit record for Git project tag
// verification. Pre-release records use workflow_run_id; post-release records
// use publication_workflow_run_id, verification_workflow_run_id and release.
// It deliberately has no *_version field and is not a versioned schema.
type GitProjectTagVerification struct {
	Repository                string                `json:"repository"`
	TagRef                    string                `json:"tag_ref"`
	ExpectedCommit            string                `json:"expected_commit"`
	ResolvedCommit            string                `json:"resolved_commit"`
	WorkflowRunID             string                `json:"workflow_run_id,omitempty"`
	PublicationWorkflowRunID  string                `json:"publication_workflow_run_id,omitempty"`
	VerificationWorkflowRunID string                `json:"verification_workflow_run_id,omitempty"`
	Release                   *GitProjectTagRelease `json:"release,omitempty"`
	CheckedAt                 string                `json:"checked_at"`
	Result                    string                `json:"result"`
}

var gitProjectTagVerificationJSONKeys = collectJSONKeys(GitProjectTagVerification{})

func validateGitProjectTagVerificationFields(a GitProjectTagVerification) error {
	if !validRepo(a.Repository) {
		return errors.New("git tag audit repository is invalid")
	}
	if !strings.HasPrefix(a.TagRef, "refs/tags/") || !validFormalTag(strings.TrimPrefix(a.TagRef, "refs/tags/")) {
		return errors.New("git tag audit tag_ref must be refs/tags/v<project.version>")
	}
	if !isCommit(a.ExpectedCommit) {
		return errors.New("git tag audit expected_commit is invalid")
	}
	if _, ok := parseRFC3339UTC(a.CheckedAt); !ok {
		return errors.New("git tag audit checked_at must be RFC3339 UTC (Z)")
	}
	if a.WorkflowRunID != "" && !validRunID(a.WorkflowRunID) {
		return errors.New("git tag audit workflow_run_id is invalid")
	}
	if a.PublicationWorkflowRunID != "" && !validRunID(a.PublicationWorkflowRunID) {
		return errors.New("git tag audit publication_workflow_run_id is invalid")
	}
	if a.VerificationWorkflowRunID != "" && !validRunID(a.VerificationWorkflowRunID) {
		return errors.New("git tag audit verification_workflow_run_id is invalid")
	}
	if a.Release != nil {
		if !validRepo(a.Release.Repository) {
			return errors.New("git tag audit release.repository is invalid")
		}
		if !validFormalTag(a.Release.Tag) {
			return errors.New("git tag audit release.tag is invalid")
		}
		if a.Release.ReleaseID <= 0 {
			return errors.New("git tag audit release.release_id must be positive")
		}
	}
	if a.ResolvedCommit != "" && !isCommit(a.ResolvedCommit) {
		return errors.New("git tag audit resolved_commit is invalid")
	}
	return nil
}

func validateGitProjectTagVerificationResult(a GitProjectTagVerification) error {
	switch a.Result {
	case tagAuditPending:
		// API unavailable: resolved_commit may be omitted or still be a commit.
	case tagAuditPassed:
		if a.ResolvedCommit == "" || a.ResolvedCommit != a.ExpectedCommit {
			return errors.New("passed git tag audit requires resolved_commit equal to expected_commit")
		}
	case tagAuditFailed:
		if a.ResolvedCommit == "" || a.ResolvedCommit == a.ExpectedCommit {
			return errors.New("failed git tag audit requires a resolved commit different from expected_commit")
		}
	default:
		return fmt.Errorf("git tag audit result must be pending, passed or failed (got %q)", a.Result)
	}
	return nil
}

func validateGitProjectTagVerificationShape(a GitProjectTagVerification) error {
	if err := validateGitProjectTagVerificationFields(a); err != nil {
		return err
	}
	return validateGitProjectTagVerificationResult(a)
}

func decodeGitProjectTagVerification(data []byte) (GitProjectTagVerification, error) {
	var audit GitProjectTagVerification
	if err := decodeStrict(data, gitProjectTagVerificationJSONKeys, &audit); err != nil {
		return GitProjectTagVerification{}, err
	}
	if err := validateGitProjectTagVerificationShape(audit); err != nil {
		return GitProjectTagVerification{}, err
	}
	return audit, nil
}

func readGitProjectTagVerification(path string) (GitProjectTagVerification, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return GitProjectTagVerification{}, fmt.Errorf("read git tag audit %s: %w", path, err)
	}
	audit, err := decodeGitProjectTagVerification(data)
	if err != nil {
		return GitProjectTagVerification{}, fmt.Errorf("git tag audit %s: %w", path, err)
	}
	return audit, nil
}

func validatePreReleaseGitProjectTagAuditIdentity(a GitProjectTagVerification, id Identity) error {
	if err := validateGitProjectTagVerificationFields(a); err != nil {
		return err
	}
	if a.Repository != id.Project.Repository {
		return errors.New("pre-release git tag audit repository does not match candidate project")
	}
	wantRef := "refs/tags/" + derivedFormalTag(id.Project.Version)
	if a.TagRef != wantRef {
		return errors.New("pre-release git tag audit tag_ref does not match candidate project version")
	}
	if a.ExpectedCommit != id.Project.Commit {
		return errors.New("pre-release git tag audit expected_commit does not match candidate project commit")
	}
	return nil
}

func validatePreReleaseGitProjectTagAudit(a GitProjectTagVerification, id Identity, expectedRunID string) error {
	if err := validatePreReleaseGitProjectTagAuditIdentity(a, id); err != nil {
		return err
	}
	if a.WorkflowRunID != expectedRunID {
		return errors.New("pre-release git tag audit workflow_run_id does not match publication run")
	}
	if a.PublicationWorkflowRunID != "" || a.VerificationWorkflowRunID != "" || a.Release != nil {
		return errors.New("pre-release git tag audit must not contain post-release fields")
	}
	return validateGitProjectTagVerificationResult(a)
}

// validateReusedPreReleaseGitProjectTagAudit validates an existing pre-release
// Git project tag audit reused by recovery. The original run ID stays bound to
// the record and does not need to equal the current recovery run ID.
func validateReusedPreReleaseGitProjectTagAudit(a GitProjectTagVerification, id Identity) error {
	if err := validatePreReleaseGitProjectTagAuditIdentity(a, id); err != nil {
		return err
	}
	if a.WorkflowRunID == "" {
		return errors.New("reused pre-release git tag audit workflow_run_id is required")
	}
	if a.PublicationWorkflowRunID != "" || a.VerificationWorkflowRunID != "" || a.Release != nil {
		return errors.New("pre-release git tag audit must not contain post-release fields")
	}
	return validateGitProjectTagVerificationResult(a)
}

func validatePostReleaseGitProjectTagAudit(a GitProjectTagVerification, id Identity, publicationRunID, verificationRunID string) error {
	if err := validateGitProjectTagVerificationFields(a); err != nil {
		return err
	}
	if a.Repository != id.Project.Repository {
		return errors.New("post-release git tag audit repository does not match candidate project")
	}
	wantRef := "refs/tags/" + derivedFormalTag(id.Project.Version)
	if a.TagRef != wantRef {
		return errors.New("post-release git tag audit tag_ref does not match candidate project version")
	}
	if a.ExpectedCommit != id.Project.Commit {
		return errors.New("post-release git tag audit expected_commit does not match candidate project commit")
	}
	if a.WorkflowRunID != "" {
		return errors.New("post-release git tag audit must use publication/verification run fields")
	}
	if a.PublicationWorkflowRunID != publicationRunID {
		return errors.New("post-release git tag audit publication_workflow_run_id does not match original run")
	}
	if a.VerificationWorkflowRunID != verificationRunID {
		return errors.New("post-release git tag audit verification_workflow_run_id does not match verification run")
	}
	if a.Release == nil {
		return errors.New("post-release git tag audit requires release identity")
	}
	if a.Release.Repository != id.Project.Repository {
		return errors.New("post-release git tag audit release.repository does not match candidate project")
	}
	if a.Release.Tag != derivedFormalTag(id.Project.Version) {
		return errors.New("post-release git tag audit release.tag does not match candidate project version")
	}
	if a.Release.ReleaseID <= 0 {
		return errors.New("post-release git tag audit release.release_id must be positive")
	}
	return validateGitProjectTagVerificationResult(a)
}

// validateReleaseCreatedGitTagAudits enforces the release_created=completed
// precondition: pre-release and post-release audit records must both pass and
// resolve the candidate project commit.
func validateReleaseCreatedGitTagAudits(pre, post GitProjectTagVerification, id Identity, publicationRunID, verificationRunID string) error {
	if err := validatePreReleaseGitProjectTagAudit(pre, id, publicationRunID); err != nil {
		return err
	}
	if err := validatePostReleaseGitProjectTagAudit(post, id, publicationRunID, verificationRunID); err != nil {
		return err
	}
	if pre.Result != tagAuditPassed || post.Result != tagAuditPassed {
		return errors.New("release_created=completed requires passed pre-release and post-release git tag audits")
	}
	return nil
}

// EvidenceBundleFile is a byte-exact file entry in a final evidence bundle.
type EvidenceBundleFile struct {
	Path    string
	Content []byte
}

const (
	evidenceFileCandidateRecord   = "candidate-record-v1.json"
	evidenceFileProgressV2        = "publication-progress-v2.json"
	evidenceFileRecoveryEvidence  = "recovery-evidence-v1.json"
	evidenceFileCompletion        = "promotion-completion-v1.json"
	evidenceFilePostReleaseGitTag = "git-project-tag-post-release.json"
)

func validateFinalPostReleaseGitProjectTagAudit(auditRaw []byte, id Identity, publicationRunID, verificationRunID, releaseRepository, releaseTag string) (GitProjectTagVerification, error) {
	audit, err := decodeGitProjectTagVerification(auditRaw)
	if err != nil {
		return GitProjectTagVerification{}, fmt.Errorf("final post-release git project tag audit: %w", err)
	}
	if err := validatePostReleaseGitProjectTagAudit(audit, id, publicationRunID, verificationRunID); err != nil {
		return GitProjectTagVerification{}, err
	}
	if audit.Result != tagAuditPassed {
		return GitProjectTagVerification{}, errors.New("final post-release git project tag audit must be passed")
	}
	if audit.Release == nil || audit.Release.Repository != releaseRepository || audit.Release.Tag != releaseTag {
		return GitProjectTagVerification{}, errors.New("post-release git project tag audit release identity does not match final publication release")
	}
	return audit, nil
}

// NormalFinalEvidenceFiles validates and returns the byte-exact files for a
// normal completion bundle: final published candidate record, canonical
// full-completed publication-progress-v2 and post-release Git project tag
// audit. No remote operations are performed.
func NormalFinalEvidenceFiles(candidateRecordRaw, progressRaw, postReleaseAuditRaw []byte) ([]EvidenceBundleFile, error) {
	rec, err := decodeCandidateRecord(candidateRecordRaw)
	if err != nil {
		return nil, fmt.Errorf("final candidate record: %w", err)
	}
	if rec.Status != statusPublished || rec.Publication == nil {
		return nil, errors.New("normal final evidence requires a published candidate record with publication snapshot")
	}
	if err := requireCurrentPublicationProgress(*rec.Publication, "normal final evidence bundle"); err != nil {
		return nil, err
	}
	progress, err := decodePublicationProgress(progressRaw)
	if err != nil {
		return nil, fmt.Errorf("final publication progress: %w", err)
	}
	if err := requireCurrentPublicationProgress(progress, "normal final evidence bundle"); err != nil {
		return nil, err
	}
	if !allStepsCompleted(progress.Steps) {
		return nil, errors.New("normal final publication progress must have all steps completed")
	}
	last := rec.StatusHistory[len(rec.StatusHistory)-1]
	if err := validatePublicationForRecord(progress, rec.Identity, last.RunID); err != nil {
		return nil, err
	}
	if !bytes.Equal(canonicalPublicationBytes(progress), canonicalPublicationBytes(*rec.Publication)) {
		return nil, errors.New("final publication progress does not match candidate record embedded publication")
	}
	if progress.Release == nil {
		return nil, errors.New("normal final publication progress requires release evidence")
	}
	if _, err := validateFinalPostReleaseGitProjectTagAudit(postReleaseAuditRaw, rec.Identity, progress.WorkflowRunID, progress.WorkflowRunID, progress.Release.Repository, progress.Release.Tag); err != nil {
		return nil, err
	}
	return []EvidenceBundleFile{
		{Path: evidenceFileCandidateRecord, Content: append([]byte(nil), candidateRecordRaw...)},
		{Path: evidenceFileProgressV2, Content: append([]byte(nil), progressRaw...)},
		{Path: evidenceFilePostReleaseGitTag, Content: append([]byte(nil), postReleaseAuditRaw...)},
	}, nil
}

// RecoveryFinalEvidenceFiles validates and returns the byte-exact files for a
// v2 recovery completion bundle: final completed recovery-evidence-v1,
// promotion-completion-v1 and post-release Git project tag audit. Full
// chain/original-record cross-checks remain in verify-completion; this local
// check validates bundle self-consistency.
func RecoveryFinalEvidenceFiles(evidenceRaw, completionRaw, postReleaseAuditRaw []byte, id Identity) ([]EvidenceBundleFile, error) {
	var ev RecoveryEvidence
	if err := decodeStrict(evidenceRaw, recoveryEvidenceJSONKeys, &ev); err != nil {
		return nil, fmt.Errorf("final recovery evidence: %w", err)
	}
	if err := validateEvidenceSchemaForVersion(&ev, publicationProgressVersionV2); err != nil {
		return nil, fmt.Errorf("final recovery evidence: %w", err)
	}
	if ev.Result != "completed" || ev.CompletionID == nil {
		return nil, errors.New("final recovery evidence must be completed with completion_id")
	}
	var comp PromotionCompletion
	if err := decodeStrict(completionRaw, promotionCompletionJSONKeys, &comp); err != nil {
		return nil, fmt.Errorf("final promotion completion: %w", err)
	}
	if err := validateCompletionSchema(&comp); err != nil {
		return nil, fmt.Errorf("final promotion completion: %w", err)
	}
	if *ev.CompletionID != comp.CompletionID {
		return nil, errors.New("completion_id does not match final recovery evidence")
	}
	if comp.Candidate != ev.Candidate {
		return nil, errors.New("completion candidate does not match final recovery evidence")
	}
	if comp.FinalEvidence.Attempt != ev.Attempt || comp.FinalEvidence.EvidenceSHA256 != sha256Hex(evidenceRaw) || comp.FinalEvidence.WorkflowRunID != ev.WorkflowRunID {
		return nil, errors.New("completion final_evidence binding does not match final recovery evidence bytes")
	}
	if comp.WorkflowRunID != ev.WorkflowRunID {
		return nil, errors.New("completion workflow_run_id does not match final recovery evidence")
	}
	if ev.Proof == nil || comp.Proof != *ev.Proof {
		return nil, errors.New("completion proof does not match final recovery evidence")
	}
	completedAt, ok := parseRFC3339UTC(comp.CompletedAt)
	if !ok {
		return nil, errors.New("completion completed_at is invalid")
	}
	recoveredAt, ok := parseRFC3339UTC(ev.RecoveredAt)
	if !ok || completedAt.Before(recoveredAt) {
		return nil, errors.New("completion completed_at must not precede final recovery evidence recovered_at")
	}
	if ev.Release != nil {
		if comp.Release != *ev.Release {
			return nil, errors.New("completion release does not match final recovery evidence release")
		}
	} else if ev.StateBefore.ReleaseCreated != stepCompleted || ev.StateAfter.ReleaseCreated != stepCompleted {
		// Final recovery evidence may omit release only when release_created was
		// already completed before this attempt; completion.release remains a
		// required 2B field sourced from the original snapshot/earlier evidence.
		return nil, errors.New("final recovery evidence omits release evidence without prior completed release_created")
	}
	if ev.Latest == nil {
		// With v2 step ordering, a completed final recovery attempt must newly
		// complete latest_updated; completion.latest is always required by 2B.
		return nil, errors.New("final recovery evidence must include latest evidence completed by the final attempt")
	}
	if comp.Latest.Reference != ev.Latest.Reference || comp.Latest.Digest != ev.Latest.ObservedDigest {
		return nil, errors.New("completion latest does not match final recovery evidence latest")
	}
	if err := validateIdentityShape(id); err != nil {
		return nil, fmt.Errorf("final recovery candidate identity: %w", err)
	}
	if identitySHA(id) != ev.Candidate.IdentitySHA256 || id.Image.Digest != ev.Candidate.Digest {
		return nil, errors.New("candidate identity does not match final recovery evidence candidate")
	}
	if _, err := validateFinalPostReleaseGitProjectTagAudit(postReleaseAuditRaw, id, ev.OriginalAttempt.WorkflowRunID, ev.WorkflowRunID, comp.Release.Repository, comp.Release.Tag); err != nil {
		return nil, err
	}
	return []EvidenceBundleFile{
		{Path: evidenceFileRecoveryEvidence, Content: append([]byte(nil), evidenceRaw...)},
		{Path: evidenceFileCompletion, Content: append([]byte(nil), completionRaw...)},
		{Path: evidenceFilePostReleaseGitTag, Content: append([]byte(nil), postReleaseAuditRaw...)},
	}, nil
}

// EvidenceBundleDigest returns a deterministic local content identity for a
// bundle's paths and file bytes. It is a local fake-storage/validation input,
// not a replacement for O-2 create-only Git ref guarantees.
func EvidenceBundleDigest(files []EvidenceBundleFile) (string, error) {
	if len(files) == 0 {
		return "", errors.New("evidence bundle is empty")
	}
	sorted := make([]EvidenceBundleFile, len(files))
	copy(sorted, files)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	seen := map[string]bool{}
	var buf bytes.Buffer
	for _, f := range sorted {
		if f.Path == "" || seen[f.Path] {
			return "", fmt.Errorf("invalid or duplicate evidence bundle path %q", f.Path)
		}
		seen[f.Path] = true
		buf.WriteString(f.Path)
		buf.WriteByte(0)
		buf.WriteString(sha256Hex(f.Content))
		buf.WriteByte('\n')
	}
	return sha256Hex(buf.Bytes()), nil
}

// validateFinalizationRetryInputs validates the local inputs permitted for a
// normal finalization retry after all four external steps completed. It does
// not read or write external state.
func validateFinalizationRetryInputs(approvedRecordRaw, proofRaw, progressRaw []byte, runID string) (CandidateRecord, PromotionProof, Publication, error) {
	rec, err := decodeCandidateRecord(approvedRecordRaw)
	if err != nil {
		return CandidateRecord{}, PromotionProof{}, Publication{}, fmt.Errorf("approved source record: %w", err)
	}
	if rec.Status != statusApproved || rec.Publication != nil || rec.Promotion != nil || rec.Failure != nil {
		return CandidateRecord{}, PromotionProof{}, Publication{}, errors.New("finalization retry requires an approved source record without publication/promotion/failure")
	}
	proof, err := decodePromotionProof(proofRaw)
	if err != nil {
		return CandidateRecord{}, PromotionProof{}, Publication{}, fmt.Errorf("promotion proof: %w", err)
	}
	if err := validateProofAgainstIdentity(proof, rec.Identity, runID); err != nil {
		return CandidateRecord{}, PromotionProof{}, Publication{}, err
	}
	progress, err := decodePublicationProgress(progressRaw)
	if err != nil {
		return CandidateRecord{}, PromotionProof{}, Publication{}, fmt.Errorf("publication progress: %w", err)
	}
	if err := requireCurrentPublicationProgress(progress, "normal finalization retry"); err != nil {
		return CandidateRecord{}, PromotionProof{}, Publication{}, err
	}
	if err := validatePublicationForRecord(progress, rec.Identity, runID); err != nil {
		return CandidateRecord{}, PromotionProof{}, Publication{}, err
	}
	if !allStepsCompleted(progress.Steps) {
		return CandidateRecord{}, PromotionProof{}, Publication{}, errors.New("normal finalization retry requires all four publication steps completed")
	}
	return rec, proof, progress, nil
}
