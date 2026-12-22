package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func legacyV1RecordFixture(t *testing.T, f *fixture, path string) string {
	t.Helper()
	assets, err := verifyAssets(f.manifest, f.manifestSHA, f.binary, f.imageRecord)
	if err != nil {
		t.Fatal(err)
	}
	id, err := buildIdentity(assets, "0.1.0-rc.1")
	if err != nil {
		t.Fatal(err)
	}
	created := "2026-12-19T00:00:00Z"
	rec := CandidateRecord{
		RecordVersion:  candidateRecordVersion,
		CreatedAt:      created,
		Identity:       id,
		IdentitySHA256: identitySHA(id),
		Status:         statusPublished,
		StatusHistory: []StatusEvent{
			{Status: statusBuilt, At: created, RunID: buildRunID, Source: sourceBuild},
			{Status: statusVerified, At: "2026-12-19T00:01:00Z", RunID: verifyRunID, Source: sourceVerification},
			{Status: statusApproved, At: "2026-12-19T00:02:00Z", RunID: "run-approve-3", Source: sourceApproval},
			{Status: statusPublished, At: "2026-12-19T00:03:00Z", RunID: publishRunID, Source: sourcePromotion},
		},
		Verification: &Verification{
			Result: "passed", Summary: "tests passed", WorkflowRunID: verifyRunID,
		},
		Approval: &Approval{
			Approver: "reviewer", ApprovedAt: "2026-12-19T00:02:00Z",
			Environment: releasePromotionEnvironment, WorkflowRunID: "run-approve-3",
		},
		Promotion: &PromotionBinding{
			ProofVersion: promotionProofVersion, ProofSHA256: strings.Repeat("a", 64),
		},
		Publication: &Publication{
			ProgressVersion:    publicationProgressVersionV2,
			WorkflowRunID:      publishRunID,
			Digest:             id.Image.Digest,
			FormalTag:          "v0.1.0",
			FormalTagReference: testImageRepo + ":v0.1.0",
			Steps: PublicationSteps{
				FormalTagCreated:        stepCompleted,
				FormalTagDigestVerified: stepCompleted,
				ReleaseCreated:          stepCompleted,
				LatestUpdated:           stepCompleted,
			},
			Release: &PublicationRelease{
				Repository: id.Project.Repository,
				Tag:        "v0.1.0",
				URL:        "https://github.com/example/repo/releases/tag/v0.1.0",
			},
			Latest: &PublicationLatest{
				Reference:      testImageRepo + ":latest",
				ObservedDigest: id.Image.Digest,
			},
		},
	}
	data, err := marshalRecord(rec)
	if err != nil {
		t.Fatal(err)
	}
	writeRawBytes(t, path, data)
	return path
}

func TestHistoricalV1RecordReadOnly(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	path := legacyV1RecordFixture(t, f, filepath.Join(f.dir, "candidate-record-v1.json"))

	rec, raw, err := readHistoricalCandidateRecordV1(path)
	if err != nil {
		t.Fatalf("historical candidate-record-v1 read failed: %v", err)
	}
	if rec.RecordVersion != candidateRecordVersion || rec.Status != statusPublished {
		t.Fatalf("unexpected historical record: version=%q status=%q", rec.RecordVersion, rec.Status)
	}
	if len(raw) == 0 {
		t.Fatalf("historical record raw bytes missing")
	}

	// Legacy v1 strict JSON remains enforced for historical reads.
	unknown := filepath.Join(f.dir, "legacy-unknown.json")
	writeRawFile(t, unknown, strings.Replace(string(raw),
		`"record_version": "candidate-record-v1",`,
		`"record_version": "candidate-record-v1",`+"\n  \"unknown\": true,", 1))
	if _, _, err := readHistoricalCandidateRecordV1(unknown); err == nil {
		t.Fatalf("historical v1 record with unknown field accepted")
	}
	mutatedVersion := filepath.Join(f.dir, "legacy-version.json")
	writeRawFile(t, mutatedVersion, strings.Replace(string(raw),
		`"record_version": "candidate-record-v1"`, `"record_version": "candidate-record-v0"`, 1))
	if _, _, err := readHistoricalCandidateRecordV1(mutatedVersion); err == nil {
		t.Fatalf("historical v1 record with wrong record_version accepted")
	}

	// The new v2 flow must not accept a legacy v1 record as a new candidate.
	if _, _, err := readCandidateRecordV2(path); err == nil || !strings.Contains(err.Error(), "historical read-only") {
		t.Fatalf("v2 read accepted legacy v1 record: %v", err)
	}
}

func TestHistoricalV1RecordCannotBeCreatedOrVerifiedByNewFlow(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	path := legacyV1RecordFixture(t, f, filepath.Join(f.dir, "candidate-record-v1.json"))
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	mustFailWith(t, "historical read-only", "verify", "-record", path)
}
