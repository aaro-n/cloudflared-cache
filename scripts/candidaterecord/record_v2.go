package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

const (
	candidateRecordVersion   = "candidate-record-v1"
	candidateRecordVersionV2 = "candidate-record-v2"
	candidateRecordFileV2    = "candidate-record-v2.json"
)

// Verification is the build/verification result and workflow run binding.
type Verification struct {
	Result        string `json:"result"`
	Summary       string `json:"summary"`
	WorkflowRunID string `json:"workflow_run_id"`
}

// CandidateRecordV2 is the current candidate identity and verification result
// record. It intentionally carries no approval, promotion, publication,
// recovery or completion state.
type CandidateRecordV2 struct {
	RecordVersion  string       `json:"record_version"`
	CreatedAt      string       `json:"created_at"`
	Identity       Identity     `json:"identity"`
	IdentitySHA256 string       `json:"identity_sha256"`
	Verification   Verification `json:"verification"`
}

var candidateRecordV2JSONKeys = collectJSONKeys(CandidateRecordV2{})

func validateCandidateRecordV2(rec *CandidateRecordV2) error {
	if rec.RecordVersion != candidateRecordVersionV2 {
		return fmt.Errorf("record_version must be %s", candidateRecordVersionV2)
	}
	if _, ok := parseRFC3339UTC(rec.CreatedAt); !ok {
		return errors.New("created_at must be RFC3339 UTC (Z)")
	}
	if err := validateIdentityShape(rec.Identity); err != nil {
		return err
	}
	if rec.IdentitySHA256 != identitySHA(rec.Identity) {
		return errors.New("identity_sha256 does not match canonical identity")
	}
	if rec.Verification.Result != "passed" {
		return errors.New("verification.result must be passed")
	}
	if !validSpaceText(rec.Verification.Summary, 512) {
		return errors.New("verification.summary is invalid")
	}
	if !validRunID(rec.Verification.WorkflowRunID) {
		return errors.New("verification.workflow_run_id is invalid")
	}
	return nil
}

func decodeCandidateRecordV2(data []byte) (CandidateRecordV2, error) {
	if err := checkStrictJSONObject(data); err != nil {
		return CandidateRecordV2{}, err
	}
	var probe struct {
		RecordVersion string `json:"record_version"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return CandidateRecordV2{}, fmt.Errorf("parse record_version: %w", err)
	}
	if probe.RecordVersion == candidateRecordVersion {
		return CandidateRecordV2{}, errors.New("candidate-record-v1 is historical read-only and not accepted by the candidate-record-v2 flow")
	}
	if probe.RecordVersion != candidateRecordVersionV2 {
		return CandidateRecordV2{}, fmt.Errorf("record_version must be %s", candidateRecordVersionV2)
	}
	var rec CandidateRecordV2
	if err := decodeStrict(data, candidateRecordV2JSONKeys, &rec); err != nil {
		return CandidateRecordV2{}, err
	}
	if err := validateCandidateRecordV2(&rec); err != nil {
		return CandidateRecordV2{}, err
	}
	return rec, nil
}

func readCandidateRecordV2(path string) (CandidateRecordV2, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return CandidateRecordV2{}, nil, fmt.Errorf("read record %s: %w", path, err)
	}
	rec, err := decodeCandidateRecordV2(data)
	if err != nil {
		return CandidateRecordV2{}, nil, fmt.Errorf("record %s: %w", path, err)
	}
	return rec, data, nil
}

func marshalCandidateRecordV2(rec CandidateRecordV2) ([]byte, error) {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
