package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestGitProjectTagAuditBuildersAndNoClobberWrite(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	dir := filepath.Join(f.dir, "git-tag-audit")
	recordPath := filepath.Join(dir, "candidate-record-v2.json")
	f.createRecord(t, recordPath)
	rec := loadRecord(t, recordPath)
	id := rec.Identity
	checkedAt := formatRFC3339UTC(nowUTC())

	pre, err := buildPreReleaseGitProjectTagAudit(id, publishRunID, id.Project.Commit, checkedAt, tagAuditPassed)
	if err != nil {
		t.Fatalf("valid pre-release audit build rejected: %v", err)
	}
	if pre.Repository != id.Project.Repository || pre.TagRef != "refs/tags/"+derivedFormalTag(id.Project.Version) ||
		pre.ExpectedCommit != id.Project.Commit || pre.ResolvedCommit != id.Project.Commit ||
		pre.WorkflowRunID != publishRunID || pre.Result != tagAuditPassed {
		t.Fatalf("unexpected pre-release audit fields: %+v", pre)
	}
	prePath := filepath.Join(dir, "git-project-tag-pre-release.json")
	if err := writePreReleaseGitProjectTagAudit(prePath, pre, id, publishRunID); err != nil {
		t.Fatalf("write pre-release audit failed: %v", err)
	}
	readPre, err := readGitProjectTagVerification(prePath)
	if err != nil || readPre != pre {
		t.Fatalf("read written pre-release audit mismatch: %v", err)
	}
	beforeBytes, err := os.ReadFile(prePath)
	if err != nil {
		t.Fatal(err)
	}

	// Invalid builds are rejected before any file is written.
	if _, err := buildPreReleaseGitProjectTagAudit(id, publishRunID, strings.Repeat("9", 40), checkedAt, tagAuditPassed); err == nil {
		t.Fatalf("pre-release passed audit with mismatched resolved commit accepted")
	}
	if _, err := buildPreReleaseGitProjectTagAudit(id, publishRunID, id.Project.Commit, checkedAt, tagAuditFailed); err == nil {
		t.Fatalf("pre-release failed audit with equal resolved commit accepted")
	}
	if _, err := buildPreReleaseGitProjectTagAudit(id, publishRunID, id.Project.Commit, "not-a-time", tagAuditPassed); err == nil {
		t.Fatalf("pre-release audit with invalid checked_at accepted")
	}
	badPath := filepath.Join(dir, "invalid-pre.json")
	if err := writePreReleaseGitProjectTagAudit(badPath, GitProjectTagVerification{
		Repository: id.Project.Repository, TagRef: "refs/tags/" + derivedFormalTag(id.Project.Version),
		ExpectedCommit: id.Project.Commit, ResolvedCommit: id.Project.Commit,
		WorkflowRunID: publishRunID, CheckedAt: "bad", Result: tagAuditPassed,
	}, id, publishRunID); err == nil {
		t.Fatalf("invalid pre-release audit write accepted")
	}
	if fileExists(badPath) {
		t.Fatalf("invalid pre-release audit created output file")
	}

	// No-clobber: writing a different valid audit to an existing path fails
	// and leaves the original bytes unchanged.
	otherPre, err := buildPreReleaseGitProjectTagAudit(id, "run-other", id.Project.Commit, checkedAt, tagAuditPassed)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePreReleaseGitProjectTagAudit(prePath, otherPre, id, "run-other"); err == nil {
		t.Fatalf("existing pre-release audit was overwritten")
	}
	afterBytes, err := os.ReadFile(prePath)
	if err != nil || string(afterBytes) != string(beforeBytes) {
		t.Fatalf("existing pre-release audit bytes changed after rejected write")
	}

	post, err := buildPostReleaseGitProjectTagAudit(id, publishRunID, recoveryRunID1, 42, id.Project.Commit, checkedAt, tagAuditPassed)
	if err != nil {
		t.Fatalf("valid post-release audit build rejected: %v", err)
	}
	if post.WorkflowRunID != "" || post.PublicationWorkflowRunID != publishRunID ||
		post.VerificationWorkflowRunID != recoveryRunID1 || post.Release == nil || post.Release.ReleaseID != 42 {
		t.Fatalf("unexpected post-release audit fields: %+v", post)
	}
	postPath := filepath.Join(dir, "git-project-tag-post-release.json")
	if err := writePostReleaseGitProjectTagAudit(postPath, post, id, publishRunID, recoveryRunID1); err != nil {
		t.Fatalf("write post-release audit failed: %v", err)
	}
	readPost, err := readGitProjectTagVerification(postPath)
	if err != nil || !reflect.DeepEqual(readPost, post) {
		t.Fatalf("read written post-release audit mismatch: %v", err)
	}
	if _, err := buildPostReleaseGitProjectTagAudit(id, publishRunID, recoveryRunID1, 0, id.Project.Commit, checkedAt, tagAuditPassed); err == nil {
		t.Fatalf("post-release audit with release_id=0 accepted")
	}
	if _, err := buildPostReleaseGitProjectTagAudit(id, publishRunID, recoveryRunID1, 42, "", checkedAt, tagAuditPending); err != nil {
		t.Fatalf("pending post-release audit rejected: %v", err)
	}
	if err := writePostReleaseGitProjectTagAudit(postPath, post, id, publishRunID, "run-other"); err == nil {
		t.Fatalf("existing post-release audit was overwritten")
	}
	afterPost, err := os.ReadFile(postPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterPost) == "" {
		t.Fatalf("post-release audit file unexpectedly empty")
	}
}
