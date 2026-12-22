package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	publicationProgressVersionV1 = "publication-progress-v1"
	publicationProgressVersionV2 = "publication-progress-v2"
	// publicationProgressVersion remains the historical v1 identifier used by
	// legacy fixtures and read-only compatibility paths.
	publicationProgressVersion = publicationProgressVersionV1
	promotionProofVersion      = "promotion-proof-v1"

	stepPending   = "pending"
	stepCompleted = "completed"
	stepFailed    = "failed"
)

type Publication struct {
	ProgressVersion    string              `json:"progress_version"`
	WorkflowRunID      string              `json:"workflow_run_id"`
	Digest             string              `json:"digest"`
	FormalTag          string              `json:"formal_tag"`
	FormalTagReference string              `json:"formal_tag_reference"`
	Steps              PublicationSteps    `json:"steps"`
	Release            *PublicationRelease `json:"release,omitempty"`
	Latest             *PublicationLatest  `json:"latest,omitempty"`
}

type PublicationSteps struct {
	FormalTagCreated        string `json:"formal_tag_created"`
	FormalTagDigestVerified string `json:"formal_tag_digest_verified"`
	LatestUpdated           string `json:"latest_updated"`
	ReleaseCreated          string `json:"release_created"`
}

type PublicationRelease struct {
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	URL        string `json:"url"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

type PublicationLatest struct {
	Reference      string `json:"reference"`
	ObservedDigest string `json:"observed_digest"`
}

type PromotionProof struct {
	ProofVersion       string `json:"proof_version"`
	CandidateDigest    string `json:"candidate_digest"`
	FormalTag          string `json:"formal_tag"`
	FormalTagReference string `json:"formal_tag_reference"`
	ResolvedDigest     string `json:"resolved_digest"`
	WorkflowRunID      string `json:"workflow_run_id"`
}

type publicationV1JSON struct {
	ProgressVersion    string `json:"progress_version"`
	WorkflowRunID      string `json:"workflow_run_id"`
	Digest             string `json:"digest"`
	FormalTag          string `json:"formal_tag"`
	FormalTagReference string `json:"formal_tag_reference"`
	Steps              struct {
		FormalTagCreated        string `json:"formal_tag_created"`
		FormalTagDigestVerified string `json:"formal_tag_digest_verified"`
		LatestUpdated           string `json:"latest_updated"`
		ReleaseCreated          string `json:"release_created"`
	} `json:"steps"`
}

type publicationV2JSON struct {
	ProgressVersion    string `json:"progress_version"`
	WorkflowRunID      string `json:"workflow_run_id"`
	Digest             string `json:"digest"`
	FormalTag          string `json:"formal_tag"`
	FormalTagReference string `json:"formal_tag_reference"`
	Steps              struct {
		FormalTagCreated        string `json:"formal_tag_created"`
		FormalTagDigestVerified string `json:"formal_tag_digest_verified"`
		ReleaseCreated          string `json:"release_created"`
		LatestUpdated           string `json:"latest_updated"`
	} `json:"steps"`
	Release *PublicationRelease `json:"release,omitempty"`
	Latest  *PublicationLatest  `json:"latest,omitempty"`
}

func (p Publication) MarshalJSON() ([]byte, error) {
	if p.ProgressVersion == publicationProgressVersionV2 {
		out := publicationV2JSON{
			ProgressVersion:    p.ProgressVersion,
			WorkflowRunID:      p.WorkflowRunID,
			Digest:             p.Digest,
			FormalTag:          p.FormalTag,
			FormalTagReference: p.FormalTagReference,
			Release:            p.Release,
			Latest:             p.Latest,
		}
		out.Steps.FormalTagCreated = p.Steps.FormalTagCreated
		out.Steps.FormalTagDigestVerified = p.Steps.FormalTagDigestVerified
		out.Steps.ReleaseCreated = p.Steps.ReleaseCreated
		out.Steps.LatestUpdated = p.Steps.LatestUpdated
		return json.Marshal(out)
	}
	out := publicationV1JSON{
		ProgressVersion:    p.ProgressVersion,
		WorkflowRunID:      p.WorkflowRunID,
		Digest:             p.Digest,
		FormalTag:          p.FormalTag,
		FormalTagReference: p.FormalTagReference,
	}
	out.Steps.FormalTagCreated = p.Steps.FormalTagCreated
	out.Steps.FormalTagDigestVerified = p.Steps.FormalTagDigestVerified
	out.Steps.LatestUpdated = p.Steps.LatestUpdated
	out.Steps.ReleaseCreated = p.Steps.ReleaseCreated
	return json.Marshal(out)
}

var (
	publicationJSONKeys    = collectJSONKeys(Publication{})
	promotionProofJSONKeys = collectJSONKeys(PromotionProof{})
)

type publicationStepField struct {
	name  string
	value string
}

func publicationStepFields(version string, steps PublicationSteps) ([]publicationStepField, error) {
	switch version {
	case publicationProgressVersionV1:
		return []publicationStepField{
			{"formal_tag_created", steps.FormalTagCreated},
			{"formal_tag_digest_verified", steps.FormalTagDigestVerified},
			{"latest_updated", steps.LatestUpdated},
			{"release_created", steps.ReleaseCreated},
		}, nil
	case publicationProgressVersionV2:
		return []publicationStepField{
			{"formal_tag_created", steps.FormalTagCreated},
			{"formal_tag_digest_verified", steps.FormalTagDigestVerified},
			{"release_created", steps.ReleaseCreated},
			{"latest_updated", steps.LatestUpdated},
		}, nil
	default:
		return nil, fmt.Errorf("unsupported progress_version %q", version)
	}
}

func validateStepsValuesForVersion(version string, steps PublicationSteps) error {
	fields, err := publicationStepFields(version, steps)
	if err != nil {
		return err
	}
	seenNonCompleted := false
	for _, f := range fields {
		switch f.value {
		case stepCompleted:
			if seenNonCompleted {
				return fmt.Errorf("invalid publication step order: %s completed after a non-completed step", f.name)
			}
		case stepFailed:
			if seenNonCompleted {
				return fmt.Errorf("invalid publication step order: %s failed after a pending/failed step", f.name)
			}
			seenNonCompleted = true
		case stepPending:
			seenNonCompleted = true
		default:
			return fmt.Errorf("invalid publication step %s=%q", f.name, f.value)
		}
	}
	return nil
}

// validateStepsValues retains the historical v1 default for compatibility
// helpers; all new-flow validation uses validateStepsValuesForVersion.
func validateStepsValues(steps PublicationSteps) error {
	return validateStepsValuesForVersion(publicationProgressVersionV1, steps)
}

func allStepsCompleted(steps PublicationSteps) bool {
	return steps.FormalTagCreated == stepCompleted &&
		steps.FormalTagDigestVerified == stepCompleted &&
		steps.LatestUpdated == stepCompleted &&
		steps.ReleaseCreated == stepCompleted
}

func validatePublicationCommon(pub Publication) error {
	if !validRunID(pub.WorkflowRunID) {
		return errors.New("publication workflow_run_id is invalid")
	}
	if !isDigest(pub.Digest) {
		return errors.New("publication digest is invalid")
	}
	if !validFormalTag(pub.FormalTag) {
		return errors.New("publication formal_tag is invalid")
	}
	if !validFormalTagReference(pub.FormalTagReference, pub.FormalTag) {
		return errors.New("publication formal_tag_reference is invalid")
	}
	return nil
}

func validatePublicationRelease(release *PublicationRelease, formalTag string) error {
	if release == nil {
		return errors.New("release evidence is missing")
	}
	if !validRepo(release.Repository) {
		return errors.New("release.repository is invalid")
	}
	if !validFormalTag(release.Tag) || release.Tag != formalTag {
		return errors.New("release.tag must equal the formal tag")
	}
	wantURL := "https://github.com/" + release.Repository + "/releases/tag/" + release.Tag
	if release.URL != wantURL {
		return errors.New("release.url must be derived from repository and tag")
	}
	if release.Draft || release.Prerelease {
		return errors.New("release must not be draft or prerelease")
	}
	return nil
}

func validatePublicationLatest(latest *PublicationLatest, digest string) error {
	if latest == nil {
		return errors.New("latest evidence is missing")
	}
	if !validLatestReference(latest.Reference) {
		return errors.New("latest.reference is invalid")
	}
	if !isDigest(latest.ObservedDigest) {
		return errors.New("latest.observed_digest is invalid")
	}
	if latest.ObservedDigest != digest {
		return errors.New("latest.observed_digest must equal publication digest")
	}
	return nil
}

func validateProgressShape(pub Publication) error {
	switch pub.ProgressVersion {
	case publicationProgressVersionV1:
		if pub.Release != nil || pub.Latest != nil {
			return errors.New("publication-progress-v1 must not contain release or latest evidence")
		}
		if err := validatePublicationCommon(pub); err != nil {
			return err
		}
		return validateStepsValuesForVersion(publicationProgressVersionV1, pub.Steps)
	case publicationProgressVersionV2:
		if err := validatePublicationCommon(pub); err != nil {
			return err
		}
		if err := validateStepsValuesForVersion(publicationProgressVersionV2, pub.Steps); err != nil {
			return err
		}
		releaseRequired := pub.Steps.ReleaseCreated == stepCompleted
		if releaseRequired != (pub.Release != nil) {
			return errors.New("release evidence must exist exactly when release_created is completed")
		}
		if pub.Release != nil {
			if err := validatePublicationRelease(pub.Release, pub.FormalTag); err != nil {
				return err
			}
		}
		latestRequired := pub.Steps.LatestUpdated == stepCompleted
		if latestRequired != (pub.Latest != nil) {
			return errors.New("latest evidence must exist exactly when latest_updated is completed")
		}
		if pub.Latest != nil {
			if err := validatePublicationLatest(pub.Latest, pub.Digest); err != nil {
				return err
			}
			wantLatestRef := strings.TrimSuffix(pub.FormalTagReference, ":"+pub.FormalTag) + ":latest"
			if pub.Latest.Reference != wantLatestRef {
				return errors.New("latest.reference does not match publication image repository")
			}
		}
		return nil
	default:
		return fmt.Errorf("progress_version must be %s or %s (got %q)", publicationProgressVersionV1, publicationProgressVersionV2, pub.ProgressVersion)
	}
}

func validatePublicationForRecord(pub Publication, id Identity, expectedRunID string) error {
	if err := validateProgressShape(pub); err != nil {
		return err
	}
	if pub.WorkflowRunID != expectedRunID {
		return errors.New("publication.workflow_run_id must equal the published/failed event run_id")
	}
	if pub.Digest != id.Image.Digest {
		return errors.New("publication.digest must equal candidate image digest")
	}
	if pub.FormalTag != derivedFormalTag(id.Project.Version) {
		return errors.New("publication.formal_tag must equal v<project.version>")
	}
	wantRef := repoFromImageReference(id.Image.Reference) + ":" + pub.FormalTag
	if pub.FormalTagReference != wantRef {
		return errors.New("publication.formal_tag_reference does not match candidate image repository")
	}
	if pub.ProgressVersion == publicationProgressVersionV2 {
		if pub.Release != nil {
			if pub.Release.Repository != id.Project.Repository {
				return errors.New("publication.release.repository must equal candidate project repository")
			}
			if pub.Release.Tag != derivedFormalTag(id.Project.Version) {
				return errors.New("publication.release.tag must equal v<project.version>")
			}
		}
		if pub.Latest != nil {
			if pub.Latest.Reference != derivedLatestReference(id.Image.Reference) {
				return errors.New("publication.latest.reference does not match candidate image repository")
			}
			if pub.Latest.ObservedDigest != id.Image.Digest {
				return errors.New("publication.latest.observed_digest must equal candidate image digest")
			}
		}
	}
	return nil
}

func requireCurrentPublicationProgress(pub Publication, context string) error {
	if pub.ProgressVersion == publicationProgressVersionV2 {
		return nil
	}
	return fmt.Errorf("%s requires %s; %s is historical read-only", context, publicationProgressVersionV2, publicationProgressVersionV1)
}

func validateProofShape(p PromotionProof) error {
	if p.ProofVersion != promotionProofVersion {
		return errors.New("proof_version must be promotion-proof-v1")
	}
	if !isDigest(p.CandidateDigest) {
		return errors.New("candidate_digest is invalid")
	}
	if !validFormalTag(p.FormalTag) {
		return errors.New("formal_tag is invalid")
	}
	if !validFormalTagReference(p.FormalTagReference, p.FormalTag) {
		return errors.New("formal_tag_reference is invalid")
	}
	if !isDigest(p.ResolvedDigest) {
		return errors.New("resolved_digest is invalid")
	}
	if !validRunID(p.WorkflowRunID) {
		return errors.New("workflow_run_id is invalid")
	}
	return nil
}

func validateProofAgainstIdentity(p PromotionProof, id Identity, expectedRunID string) error {
	if err := validateProofShape(p); err != nil {
		return err
	}
	if p.CandidateDigest != id.Image.Digest {
		return errors.New("proof candidate_digest does not match candidate image digest")
	}
	if p.ResolvedDigest != id.Image.Digest {
		return errors.New("proof resolved_digest does not match candidate image digest")
	}
	if p.FormalTag != derivedFormalTag(id.Project.Version) {
		return errors.New("proof formal_tag must equal v<project.version>")
	}
	wantRef := repoFromImageReference(id.Image.Reference) + ":" + p.FormalTag
	if p.FormalTagReference != wantRef {
		return errors.New("proof formal_tag_reference does not match candidate image repository")
	}
	if p.WorkflowRunID != expectedRunID {
		return errors.New("proof workflow_run_id must equal the transition/event run_id")
	}
	return nil
}

func decodePromotionProof(data []byte) (PromotionProof, error) {
	var p PromotionProof
	if err := decodeStrict(data, promotionProofJSONKeys, &p); err != nil {
		return PromotionProof{}, err
	}
	if err := validateProofShape(p); err != nil {
		return PromotionProof{}, err
	}
	return p, nil
}

func readPromotionProof(path string) (PromotionProof, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return PromotionProof{}, "", fmt.Errorf("read promotion proof %s: %w", path, err)
	}
	p, err := decodePromotionProof(data)
	if err != nil {
		return PromotionProof{}, "", fmt.Errorf("promotion proof %s: %w", path, err)
	}
	return p, sha256Hex(data), nil
}

func decodePublicationProgress(data []byte) (Publication, error) {
	var pub Publication
	if err := decodeStrict(data, publicationJSONKeys, &pub); err != nil {
		return Publication{}, err
	}
	if err := validateProgressShape(pub); err != nil {
		return Publication{}, err
	}
	return pub, nil
}

func readPublicationProgress(path string) (Publication, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Publication{}, fmt.Errorf("read publication progress %s: %w", path, err)
	}
	pub, err := decodePublicationProgress(data)
	if err != nil {
		return Publication{}, fmt.Errorf("publication progress %s: %w", path, err)
	}
	return pub, nil
}

func canonicalPublicationBytes(pub Publication) []byte {
	b, err := json.Marshal(pub)
	if err != nil {
		panic("candidaterecord: marshal canonical publication: " + err.Error())
	}
	return b
}

func canonicalPublicationSHA(pub Publication) string {
	return sha256Hex(canonicalPublicationBytes(pub))
}
