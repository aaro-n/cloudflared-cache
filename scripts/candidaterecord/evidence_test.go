package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestGitProjectTagAuditValidation(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	dir := filepath.Join(f.dir, "tag-audit")
	recordPath := filepath.Join(dir, "candidate-record-v2.json")
	f.createRecord(t, recordPath)
	rec := loadRecord(t, recordPath)
	id := rec.Identity
	tagRef := "refs/tags/" + derivedFormalTag(id.Project.Version)
	pre := GitProjectTagVerification{
		Repository:     id.Project.Repository,
		TagRef:         tagRef,
		ExpectedCommit: id.Project.Commit,
		ResolvedCommit: id.Project.Commit,
		WorkflowRunID:  publishRunID,
		CheckedAt:      formatRFC3339UTC(nowUTC()),
		Result:         tagAuditPassed,
	}
	if err := validatePreReleaseGitProjectTagAudit(pre, id, publishRunID); err != nil {
		t.Fatalf("valid pre-release audit rejected: %v", err)
	}
	prePath := filepath.Join(dir, "pre-audit.json")
	writeJSONFile(t, prePath, pre)
	if _, err := readGitProjectTagVerification(prePath); err != nil {
		t.Fatalf("read valid pre-release audit failed: %v", err)
	}

	post := GitProjectTagVerification{
		Repository:                id.Project.Repository,
		TagRef:                    tagRef,
		ExpectedCommit:            id.Project.Commit,
		ResolvedCommit:            id.Project.Commit,
		PublicationWorkflowRunID:  publishRunID,
		VerificationWorkflowRunID: recoveryRunID1,
		Release: &GitProjectTagRelease{
			Repository: id.Project.Repository,
			Tag:        derivedFormalTag(id.Project.Version),
			ReleaseID:  42,
		},
		CheckedAt: formatRFC3339UTC(nowUTC()),
		Result:    tagAuditPassed,
	}
	if err := validatePostReleaseGitProjectTagAudit(post, id, publishRunID, recoveryRunID1); err != nil {
		t.Fatalf("valid post-release audit rejected: %v", err)
	}

	preMutations := []struct {
		name   string
		mutate func(*GitProjectTagVerification)
		want   string
	}{
		{"repo", func(a *GitProjectTagVerification) { a.Repository = "other/repo" }, "repository does not match"},
		{"tag-ref", func(a *GitProjectTagVerification) { a.TagRef = "refs/tags/v0.2.0" }, "tag_ref does not match"},
		{"expected", func(a *GitProjectTagVerification) { a.ExpectedCommit = strings.Repeat("9", 40) }, "expected_commit does not match"},
		{"passed-mismatch", func(a *GitProjectTagVerification) { a.ResolvedCommit = strings.Repeat("9", 40) }, "resolved_commit equal"},
		{"run", func(a *GitProjectTagVerification) { a.WorkflowRunID = "other-run" }, "workflow_run_id does not match"},
		{"post-fields", func(a *GitProjectTagVerification) {
			a.Release = &GitProjectTagRelease{Repository: "example/repo", Tag: "v0.1.0", ReleaseID: 1}
		}, "must not contain post-release fields"},
	}
	for _, tc := range preMutations {
		t.Run("pre-"+tc.name, func(t *testing.T) {
			a := pre
			tc.mutate(&a)
			if err := validatePreReleaseGitProjectTagAudit(a, id, publishRunID); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v want substring %q", err, tc.want)
			}
		})
	}

	postMutations := []struct {
		name   string
		mutate func(*GitProjectTagVerification)
		want   string
	}{
		{"run", func(a *GitProjectTagVerification) { a.VerificationWorkflowRunID = "other-run" }, "verification_workflow_run_id does not match"},
		{"pub-run", func(a *GitProjectTagVerification) { a.PublicationWorkflowRunID = "other-run" }, "publication_workflow_run_id does not match"},
		{"legacy-run-field", func(a *GitProjectTagVerification) { a.WorkflowRunID = publishRunID }, "must use publication/verification run fields"},
		{"release-missing", func(a *GitProjectTagVerification) { a.Release = nil }, "requires release identity"},
		{"release-repo", func(a *GitProjectTagVerification) { a.Release.Repository = "other/repo" }, "release.repository does not match"},
		{"release-tag", func(a *GitProjectTagVerification) { a.Release.Tag = "v0.2.0" }, "release.tag does not match"},
		{"release-id", func(a *GitProjectTagVerification) { a.Release.ReleaseID = 0 }, "release_id"},
	}
	for _, tc := range postMutations {
		t.Run("post-"+tc.name, func(t *testing.T) {
			a := post
			a.Release = nil
			if tc.name != "release-missing" {
				rel := *post.Release
				a.Release = &rel
			}
			tc.mutate(&a)
			if err := validatePostReleaseGitProjectTagAudit(a, id, publishRunID, recoveryRunID1); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v want substring %q", err, tc.want)
			}
		})
	}
}

func TestReusedPreReleaseGitProjectTagAuditValidation(t *testing.T) {
	useClock(t)
	f := newFixture(t)
	dir := filepath.Join(f.dir, "reused-tag-audit")
	recordPath := filepath.Join(dir, "candidate-record-v2.json")
	f.createRecord(t, recordPath)
	rec := loadRecord(t, recordPath)
	id := rec.Identity
	pre := GitProjectTagVerification{
		Repository:     id.Project.Repository,
		TagRef:         "refs/tags/" + derivedFormalTag(id.Project.Version),
		ExpectedCommit: id.Project.Commit,
		ResolvedCommit: id.Project.Commit,
		WorkflowRunID:  publishRunID,
		CheckedAt:      formatRFC3339UTC(nowUTC()),
		Result:         tagAuditPassed,
	}
	if err := validateReusedPreReleaseGitProjectTagAudit(pre, id); err != nil {
		t.Fatalf("valid reused pre-release audit rejected: %v", err)
	}
	// The reused original run ID is not required to match the current recovery run.
	if err := validatePreReleaseGitProjectTagAudit(pre, id, recoveryRunID1); err == nil || !strings.Contains(err.Error(), "workflow_run_id does not match") {
		t.Fatalf("strict publication run validation accepted original audit: %v", err)
	}

	mutations := []struct {
		name   string
		mutate func(*GitProjectTagVerification)
		want   string
	}{
		{"repo", func(a *GitProjectTagVerification) { a.Repository = "other/repo" }, "repository does not match"},
		{"tag-ref", func(a *GitProjectTagVerification) { a.TagRef = "refs/tags/v0.2.0" }, "tag_ref does not match"},
		{"expected", func(a *GitProjectTagVerification) { a.ExpectedCommit = strings.Repeat("9", 40) }, "expected_commit does not match"},
		{"empty-run", func(a *GitProjectTagVerification) { a.WorkflowRunID = "" }, "workflow_run_id is required"},
		{"invalid-run", func(a *GitProjectTagVerification) { a.WorkflowRunID = "bad run" }, "workflow_run_id is invalid"},
		{"post-fields", func(a *GitProjectTagVerification) {
			a.Release = &GitProjectTagRelease{Repository: "example/repo", Tag: "v0.1.0", ReleaseID: 1}
		}, "must not contain post-release fields"},
		{"passed-mismatch", func(a *GitProjectTagVerification) { a.ResolvedCommit = strings.Repeat("9", 40) }, "resolved_commit equal"},
		{"bad-result", func(a *GitProjectTagVerification) { a.Result = "unknown" }, "result must be pending, passed or failed"},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			a := pre
			tc.mutate(&a)
			if err := validateReusedPreReleaseGitProjectTagAudit(a, id); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v want substring %q", err, tc.want)
			}
		})
	}
}
