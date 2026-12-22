package main

import (
	"encoding/json"
	"errors"
	"fmt"
)

func buildPreReleaseGitProjectTagAudit(id Identity, runID, resolvedCommit, checkedAt, result string) (GitProjectTagVerification, error) {
	audit := GitProjectTagVerification{
		Repository:     id.Project.Repository,
		TagRef:         "refs/tags/" + derivedFormalTag(id.Project.Version),
		ExpectedCommit: id.Project.Commit,
		ResolvedCommit: resolvedCommit,
		WorkflowRunID:  runID,
		CheckedAt:      checkedAt,
		Result:         result,
	}
	if err := validatePreReleaseGitProjectTagAudit(audit, id, runID); err != nil {
		return GitProjectTagVerification{}, err
	}
	return audit, nil
}

func buildPostReleaseGitProjectTagAudit(id Identity, publicationRunID, verificationRunID string, releaseID int64, resolvedCommit, checkedAt, result string) (GitProjectTagVerification, error) {
	audit := GitProjectTagVerification{
		Repository:                id.Project.Repository,
		TagRef:                    "refs/tags/" + derivedFormalTag(id.Project.Version),
		ExpectedCommit:            id.Project.Commit,
		ResolvedCommit:            resolvedCommit,
		PublicationWorkflowRunID:  publicationRunID,
		VerificationWorkflowRunID: verificationRunID,
		Release: &GitProjectTagRelease{
			Repository: id.Project.Repository,
			Tag:        derivedFormalTag(id.Project.Version),
			ReleaseID:  releaseID,
		},
		CheckedAt: checkedAt,
		Result:    result,
	}
	if err := validatePostReleaseGitProjectTagAudit(audit, id, publicationRunID, verificationRunID); err != nil {
		return GitProjectTagVerification{}, err
	}
	return audit, nil
}

func marshalGitProjectTagAudit(audit GitProjectTagVerification) ([]byte, error) {
	data, err := json.MarshalIndent(audit, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func writePreReleaseGitProjectTagAudit(path string, audit GitProjectTagVerification, id Identity, publicationRunID string) error {
	if path == "" {
		return errors.New("git tag audit output path is required")
	}
	if err := validatePreReleaseGitProjectTagAudit(audit, id, publicationRunID); err != nil {
		return err
	}
	data, err := marshalGitProjectTagAudit(audit)
	if err != nil {
		return fmt.Errorf("marshal git tag audit: %w", err)
	}
	return writeNewAtomic(path, data)
}

func writePostReleaseGitProjectTagAudit(path string, audit GitProjectTagVerification, id Identity, publicationRunID, verificationRunID string) error {
	if path == "" {
		return errors.New("git tag audit output path is required")
	}
	if err := validatePostReleaseGitProjectTagAudit(audit, id, publicationRunID, verificationRunID); err != nil {
		return err
	}
	data, err := marshalGitProjectTagAudit(audit)
	if err != nil {
		return fmt.Errorf("marshal git tag audit: %w", err)
	}
	return writeNewAtomic(path, data)
}
