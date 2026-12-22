package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyV2RecordAndAssets(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	record := filepath.Join(f.dir, "candidate-record-v2.json")
	f.createRecord(t, record)

	if got := f.verifyRecordOnly(t, record); got != "{\"record_valid\":true,\"assets_verified\":false}\n" {
		t.Fatalf("verify record-only output=%q", got)
	}
	if got := f.verifyFull(t, record); got != "{\"record_valid\":true,\"assets_verified\":true}\n" {
		t.Fatalf("verify full output=%q", got)
	}

	// Asset flags must be supplied together.
	mustFailWith(t, "must be provided together", "verify", "-record", record, "-manifest", f.manifest)
	mustFailWith(t, "must be provided together", "verify", "-record", record, "-binary", f.binary)

	// Removed governance flags must no longer be accepted.
	mustFail(t, f.verifyArgs(record, "-require-promotable")...)
	mustFail(t, f.verifyArgs(record, "-promotion-proof", filepath.Join(f.dir, "proof.json"))...)

	// Self-consistent but different identity fails once assets are verified.
	rec := loadRecord(t, record)
	rec.Identity.Project.Commit = strings.Repeat("9", 40)
	rec.IdentitySHA256 = identitySHA(rec.Identity)
	drift := filepath.Join(f.dir, "drift.json")
	writeRecord(t, drift, rec)
	f.verifyRecordOnly(t, drift)
	mustFailWith(t, "does not match verified assets", f.verifyArgs(drift)...)
}

func TestVerifyRejectsLegacyV1AsNewRecord(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	legacy := legacyV1RecordFixture(t, f, filepath.Join(f.dir, "candidate-record-v1.json"))
	mustFailWith(t, "historical read-only", "verify", "-record", legacy)
}

func TestVerifyRecordTampering(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	record := filepath.Join(f.dir, "candidate-record-v2.json")
	f.createRecord(t, record)
	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	tampered := filepath.Join(f.dir, "tampered.json")
	writeRawFile(t, tampered, strings.Replace(string(raw), f.m.Project.Commit, strings.Repeat("9", 40), 1))
	mustFailWith(t, "identity_sha256 does not match", "verify", "-record", tampered)
}
