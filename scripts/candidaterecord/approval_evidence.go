package main

import (
	"errors"
	"fmt"
	"os"
)

const (
	approvalEvidenceVersion     = "approval-evidence-v1"
	releasePromotionEnvironment = "release-promotion"
	approvalEvidenceSourceKind  = "github-actions-approval"
)

type ApprovalEvidenceCandidate struct {
	RecordSHA256   string `json:"record_sha256"`
	IdentitySHA256 string `json:"identity_sha256"`
	Digest         string `json:"digest"`
}

type ApprovalEvidenceSource struct {
	Kind          string `json:"kind"`
	WorkflowRunID string `json:"workflow_run_id"`
	RecordID      string `json:"record_id"`
}

type ApprovalEvidence struct {
	EvidenceVersion string                    `json:"evidence_version"`
	Repository      string                    `json:"repository"`
	Candidate       ApprovalEvidenceCandidate `json:"candidate"`
	Environment     string                    `json:"environment"`
	WorkflowRunID   string                    `json:"workflow_run_id"`
	Approver        string                    `json:"approver"`
	ApprovedAt      string                    `json:"approved_at"`
	ApprovalSource  ApprovalEvidenceSource    `json:"approval_source"`
}

var approvalEvidenceJSONKeys = collectJSONKeys(ApprovalEvidence{})

func validateApprovalEvidenceShape(ev ApprovalEvidence) error {
	if ev.EvidenceVersion != approvalEvidenceVersion {
		return errors.New("evidence_version must be approval-evidence-v1")
	}
	if !validRepo(ev.Repository) {
		return errors.New("approval evidence repository is invalid")
	}
	if !isSHA(ev.Candidate.RecordSHA256) {
		return errors.New("approval evidence candidate.record_sha256 is invalid")
	}
	if !isSHA(ev.Candidate.IdentitySHA256) {
		return errors.New("approval evidence candidate.identity_sha256 is invalid")
	}
	if !isDigest(ev.Candidate.Digest) {
		return errors.New("approval evidence candidate.digest is invalid")
	}
	if ev.Environment != releasePromotionEnvironment {
		return fmt.Errorf("approval evidence environment must be %s", releasePromotionEnvironment)
	}
	if !validRunID(ev.WorkflowRunID) {
		return errors.New("approval evidence workflow_run_id is invalid")
	}
	if !validSpaceText(ev.Approver, 128) {
		return errors.New("approval evidence approver is invalid")
	}
	if _, ok := parseRFC3339UTC(ev.ApprovedAt); !ok {
		return errors.New("approval evidence approved_at must be RFC3339 UTC (Z)")
	}
	if ev.ApprovalSource.Kind != approvalEvidenceSourceKind {
		return errors.New("approval evidence approval_source.kind must be github-actions-approval")
	}
	if !validRunID(ev.ApprovalSource.WorkflowRunID) {
		return errors.New("approval evidence approval_source.workflow_run_id is invalid")
	}
	if ev.ApprovalSource.WorkflowRunID != ev.WorkflowRunID {
		return errors.New("approval evidence approval_source.workflow_run_id must equal workflow_run_id")
	}
	if !validSpaceText(ev.ApprovalSource.RecordID, 128) {
		return errors.New("approval evidence approval_source.record_id is invalid")
	}
	return nil
}

func decodeApprovalEvidence(data []byte) (ApprovalEvidence, error) {
	var ev ApprovalEvidence
	if err := decodeStrict(data, approvalEvidenceJSONKeys, &ev); err != nil {
		return ApprovalEvidence{}, err
	}
	if err := validateApprovalEvidenceShape(ev); err != nil {
		return ApprovalEvidence{}, err
	}
	return ev, nil
}

func readApprovalEvidence(path string) (ApprovalEvidence, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ApprovalEvidence{}, nil, fmt.Errorf("read approval evidence %s: %w", path, err)
	}
	ev, err := decodeApprovalEvidence(data)
	if err != nil {
		return ApprovalEvidence{}, nil, fmt.Errorf("approval evidence %s: %w", path, err)
	}
	return ev, data, nil
}

func validateApprovalEvidenceForRecord(ev ApprovalEvidence, rec CandidateRecord, recordRaw []byte) error {
	if err := validateApprovalEvidenceShape(ev); err != nil {
		return err
	}
	if rec.Approval == nil {
		return errors.New("candidate record has no approval to bind approval evidence")
	}
	if ev.Repository != rec.Identity.Project.Repository {
		return errors.New("approval evidence repository does not match candidate project")
	}
	if ev.Candidate.RecordSHA256 != sha256Hex(recordRaw) {
		return errors.New("approval evidence candidate.record_sha256 does not match candidate record bytes")
	}
	if ev.Candidate.IdentitySHA256 != rec.IdentitySHA256 || ev.Candidate.IdentitySHA256 != identitySHA(rec.Identity) {
		return errors.New("approval evidence candidate.identity_sha256 does not match candidate identity")
	}
	if ev.Candidate.Digest != rec.Identity.Image.Digest {
		return errors.New("approval evidence candidate.digest does not match candidate image digest")
	}
	if ev.Environment != rec.Approval.Environment {
		return errors.New("approval evidence environment does not match candidate approval")
	}
	if ev.WorkflowRunID != rec.Approval.WorkflowRunID {
		return errors.New("approval evidence workflow_run_id does not match candidate approval")
	}
	if ev.Approver != rec.Approval.Approver {
		return errors.New("approval evidence approver does not match candidate approval")
	}
	evApprovedAt, ok := parseRFC3339UTC(ev.ApprovedAt)
	if !ok {
		return errors.New("approval evidence approved_at is invalid")
	}
	recApprovedAt, ok := parseRFC3339UTC(rec.Approval.ApprovedAt)
	if !ok || !evApprovedAt.Equal(recApprovedAt) {
		return errors.New("approval evidence approved_at does not match candidate approval")
	}
	return nil
}
