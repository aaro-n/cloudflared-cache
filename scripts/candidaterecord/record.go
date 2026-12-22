package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

const (
	statusBuilt     = "built"
	statusVerified  = "verified"
	statusApproved  = "approved"
	statusPublished = "published"
	statusFailed    = "failed"

	sourceBuild        = "build"
	sourceVerification = "verification"
	sourceApproval     = "approval"
	sourcePromotion    = "promotion"
)

const (
	pathBuilt                          = "built"
	pathBuiltVerified                  = "built-verified"
	pathBuiltVerifiedApproved          = "built-verified-approved"
	pathBuiltVerifiedApprovedPublished = "built-verified-approved-published"
	pathBuiltFailed                    = "built-failed"
	pathBuiltVerifiedFailed            = "built-verified-failed"
	pathBuiltVerifiedApprovedFailed    = "built-verified-approved-failed"
)

type CandidateRecord struct {
	RecordVersion  string            `json:"record_version"`
	CreatedAt      string            `json:"created_at"`
	Identity       Identity          `json:"identity"`
	IdentitySHA256 string            `json:"identity_sha256"`
	Status         string            `json:"status"`
	StatusHistory  []StatusEvent     `json:"status_history"`
	Verification   *Verification     `json:"verification,omitempty"`
	Approval       *Approval         `json:"approval,omitempty"`
	Promotion      *PromotionBinding `json:"promotion,omitempty"`
	Publication    *Publication      `json:"publication,omitempty"`
	Failure        *Failure          `json:"failure,omitempty"`
}

type StatusEvent struct {
	Status string `json:"status"`
	At     string `json:"at"`
	RunID  string `json:"run_id"`
	Source string `json:"source"`
}

type Approval struct {
	Approver      string `json:"approver"`
	ApprovedAt    string `json:"approved_at"`
	Environment   string `json:"environment"`
	WorkflowRunID string `json:"workflow_run_id"`
}

type PromotionBinding struct {
	ProofVersion string `json:"proof_version"`
	ProofSHA256  string `json:"proof_sha256"`
}

type Failure struct {
	Reason        string `json:"reason"`
	WorkflowRunID string `json:"workflow_run_id"`
}

type legalPathDef struct {
	name     string
	statuses []string
	sources  []string
}

var legalPaths = []legalPathDef{
	{pathBuilt, []string{statusBuilt}, []string{sourceBuild}},
	{pathBuiltVerified, []string{statusBuilt, statusVerified}, []string{sourceBuild, sourceVerification}},
	{pathBuiltVerifiedApproved, []string{statusBuilt, statusVerified, statusApproved}, []string{sourceBuild, sourceVerification, sourceApproval}},
	{pathBuiltVerifiedApprovedPublished, []string{statusBuilt, statusVerified, statusApproved, statusPublished}, []string{sourceBuild, sourceVerification, sourceApproval, sourcePromotion}},
	{pathBuiltFailed, []string{statusBuilt, statusFailed}, []string{sourceBuild, sourceVerification}},
	{pathBuiltVerifiedFailed, []string{statusBuilt, statusVerified, statusFailed}, []string{sourceBuild, sourceVerification, sourcePromotion}},
	{pathBuiltVerifiedApprovedFailed, []string{statusBuilt, statusVerified, statusApproved, statusFailed}, []string{sourceBuild, sourceVerification, sourceApproval, sourcePromotion}},
}

var candidateRecordJSONKeys = collectJSONKeys(CandidateRecord{})

func decodeCandidateRecord(data []byte) (CandidateRecord, error) {
	var rec CandidateRecord
	if err := decodeStrict(data, candidateRecordJSONKeys, &rec); err != nil {
		return CandidateRecord{}, err
	}
	if err := validateRecord(&rec); err != nil {
		return CandidateRecord{}, err
	}
	return rec, nil
}

func readCandidateRecord(path string) (CandidateRecord, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return CandidateRecord{}, nil, fmt.Errorf("read record %s: %w", path, err)
	}
	rec, err := decodeCandidateRecord(data)
	if err != nil {
		return CandidateRecord{}, nil, fmt.Errorf("record %s: %w", path, err)
	}
	return rec, data, nil
}

// readHistoricalCandidateRecordV1 parses and validates a legacy
// candidate-record-v1 record for read-only compatibility. It never creates,
// transitions or converts records.
func readHistoricalCandidateRecordV1(path string) (CandidateRecord, []byte, error) {
	return readCandidateRecord(path)
}

func marshalRecord(rec CandidateRecord) ([]byte, error) {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func matchLegalPath(hist []StatusEvent) (string, error) {
	for _, p := range legalPaths {
		if len(p.statuses) != len(hist) {
			continue
		}
		ok := true
		for i := range hist {
			if hist[i].Status != p.statuses[i] || hist[i].Source != p.sources[i] {
				ok = false
				break
			}
		}
		if ok {
			return p.name, nil
		}
	}
	return "", errors.New("invalid status_history transition path or source")
}

func validateRecord(rec *CandidateRecord) error {
	if rec.RecordVersion != candidateRecordVersion {
		return fmt.Errorf("record_version must be %s", candidateRecordVersion)
	}
	if err := validateIdentityShape(rec.Identity); err != nil {
		return err
	}
	if rec.IdentitySHA256 != identitySHA(rec.Identity) {
		return errors.New("identity_sha256 does not match canonical identity")
	}
	if _, ok := parseRFC3339UTC(rec.CreatedAt); !ok {
		return errors.New("created_at must be RFC3339 UTC (Z)")
	}
	if len(rec.StatusHistory) < 1 || len(rec.StatusHistory) > 4 {
		return errors.New("status_history must contain 1-4 events")
	}
	times := make([]time.Time, 0, len(rec.StatusHistory))
	for i := range rec.StatusHistory {
		ev := rec.StatusHistory[i]
		if ev.Status == "" || ev.Source == "" {
			return fmt.Errorf("status_history[%d] is missing status or source", i)
		}
		if !validRunID(ev.RunID) {
			return fmt.Errorf("status_history[%d].run_id is invalid", i)
		}
		t, ok := parseRFC3339UTC(ev.At)
		if !ok {
			return fmt.Errorf("status_history[%d].at must be RFC3339 UTC (Z)", i)
		}
		if i == 0 {
			if ev.Status != statusBuilt || ev.Source != sourceBuild {
				return errors.New("first status event must be built with source build")
			}
			if ev.At != rec.CreatedAt {
				return errors.New("created_at must equal first status_history event time")
			}
		} else if t.Before(times[i-1]) {
			return errors.New("status_history timestamps must be non-decreasing")
		}
		times = append(times, t)
	}
	path, err := matchLegalPath(rec.StatusHistory)
	if err != nil {
		return err
	}
	last := rec.StatusHistory[len(rec.StatusHistory)-1]
	if rec.Status != last.Status {
		return errors.New("status must equal last status_history event status")
	}

	hasV := rec.Verification != nil
	hasA := rec.Approval != nil
	hasP := rec.Promotion != nil
	hasPub := rec.Publication != nil
	hasF := rec.Failure != nil

	wantV, wantA, wantP, wantPub, wantF := false, false, false, false, false
	switch path {
	case pathBuilt:
	case pathBuiltVerified:
		wantV = true
	case pathBuiltVerifiedApproved:
		wantV, wantA = true, true
	case pathBuiltVerifiedApprovedPublished:
		wantV, wantA, wantP, wantPub = true, true, true, true
	case pathBuiltFailed:
		wantF = true
	case pathBuiltVerifiedFailed:
		wantV, wantF = true, true
	case pathBuiltVerifiedApprovedFailed:
		wantV, wantA, wantPub, wantF = true, true, true, true
	}

	if hasV != wantV {
		return errors.New("verification presence does not match status path")
	}
	if hasA != wantA {
		return errors.New("approval presence does not match status path")
	}
	if hasPub != wantPub {
		return errors.New("publication presence does not match status path")
	}
	if hasF != wantF {
		return errors.New("failure presence does not match status path")
	}
	if path != pathBuiltVerifiedApprovedFailed && hasP != wantP {
		return errors.New("promotion presence does not match status path")
	}

	if hasV {
		if err := validateVerification(rec.Verification, rec.StatusHistory); err != nil {
			return err
		}
	}
	if hasA {
		if err := validateApproval(rec.Approval, rec.StatusHistory); err != nil {
			return err
		}
	}
	if hasF {
		if err := validateFailure(rec.Failure, rec.StatusHistory); err != nil {
			return err
		}
	}
	if hasPub {
		if err := validatePublicationForRecord(*rec.Publication, rec.Identity, last.RunID); err != nil {
			return err
		}
		switch path {
		case pathBuiltVerifiedApprovedPublished:
			if !allStepsCompleted(rec.Publication.Steps) {
				return errors.New("published requires all publication steps completed")
			}
		case pathBuiltVerifiedApprovedFailed:
			if allStepsCompleted(rec.Publication.Steps) {
				return errors.New("approved->failed cannot contain a fully completed publication snapshot")
			}
		}
	}
	if hasP {
		if err := validatePromotionBinding(rec.Promotion); err != nil {
			return err
		}
	}
	if path == pathBuiltVerifiedApprovedFailed {
		want := rec.Publication != nil && rec.Publication.Steps.FormalTagDigestVerified == stepCompleted
		if hasP != want {
			return errors.New("promotion binding must exist exactly when formal_tag_digest_verified is completed")
		}
	}
	return nil
}

func validateVerification(v *Verification, hist []StatusEvent) error {
	if v.Result != "passed" {
		return errors.New("verification.result must be passed")
	}
	if !validSpaceText(v.Summary, 512) {
		return errors.New("verification.summary is invalid")
	}
	if !validRunID(v.WorkflowRunID) {
		return errors.New("verification.workflow_run_id is invalid")
	}
	found := false
	for _, ev := range hist {
		if ev.Status == statusVerified {
			if ev.RunID != v.WorkflowRunID {
				return errors.New("verification.workflow_run_id must match verified event run_id")
			}
			found = true
		}
	}
	if !found {
		return errors.New("verification requires a verified status event")
	}
	return nil
}

func validateApproval(a *Approval, hist []StatusEvent) error {
	if !validSpaceText(a.Approver, 128) {
		return errors.New("approval.approver is invalid")
	}
	if !validSpaceText(a.Environment, 128) {
		return errors.New("approval.environment is invalid")
	}
	approvedAt, ok := parseRFC3339UTC(a.ApprovedAt)
	if !ok {
		return errors.New("approval.approved_at must be RFC3339 UTC (Z)")
	}
	if !validRunID(a.WorkflowRunID) {
		return errors.New("approval.workflow_run_id is invalid")
	}
	var verifiedAt, approvedEventAt time.Time
	var approvedRun string
	foundV, foundA := false, false
	for _, ev := range hist {
		switch ev.Status {
		case statusVerified:
			t, ok := parseRFC3339UTC(ev.At)
			if !ok {
				return errors.New("verified event time is invalid")
			}
			verifiedAt = t
			foundV = true
		case statusApproved:
			t, ok := parseRFC3339UTC(ev.At)
			if !ok {
				return errors.New("approved event time is invalid")
			}
			approvedEventAt = t
			approvedRun = ev.RunID
			foundA = true
		}
	}
	if !foundV || !foundA {
		return errors.New("approval requires verified and approved events")
	}
	if a.WorkflowRunID != approvedRun {
		return errors.New("approval.workflow_run_id must match approved event run_id")
	}
	if approvedAt.Before(verifiedAt) || approvedAt.After(approvedEventAt) {
		return errors.New("approval.approved_at must be between verified and approved event times")
	}
	return nil
}

func validateFailure(f *Failure, hist []StatusEvent) error {
	if !validSpaceText(f.Reason, 512) {
		return errors.New("failure.reason is invalid")
	}
	if !validRunID(f.WorkflowRunID) {
		return errors.New("failure.workflow_run_id is invalid")
	}
	if len(hist) == 0 {
		return errors.New("failure requires a failed status event")
	}
	last := hist[len(hist)-1]
	if last.Status != statusFailed || last.RunID != f.WorkflowRunID {
		return errors.New("failure.workflow_run_id must match failed event run_id")
	}
	return nil
}

func validatePromotionBinding(pb *PromotionBinding) error {
	if pb == nil {
		return errors.New("promotion binding is missing")
	}
	if pb.ProofVersion != promotionProofVersion {
		return errors.New("promotion.proof_version must be promotion-proof-v1")
	}
	if !isSHA(pb.ProofSHA256) {
		return errors.New("promotion.proof_sha256 is invalid")
	}
	return nil
}
