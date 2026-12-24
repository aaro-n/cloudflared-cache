package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var (
	ErrRegistryReferenceNotFound = errors.New("registry reference not found")
	ErrRetagTargetConflict       = errors.New("retag target tag already points to different digest")
	// ErrPublishedLatestRollback reports a latest update or published-release
	// verification that would roll back or cannot prove the ordering of latest.
	ErrPublishedLatestRollback = errors.New("published latest tag cannot be safely changed")
)

// ExactDigestRegistry is the minimal local contract for exact-digest retags.
// ResolveDigest must return the raw top-level manifest or OCI index digest for
// the reference (never a child manifest digest). TagExactDigest must copy the
// manifest/index under the target tag without rebuilding or changing its
// digest. Real GHCR tool selection and behavior remain O-3 Pending.
type ExactDigestRegistry interface {
	ResolveDigest(reference string) (string, error)
	TagExactDigest(reference, digest string) error
}

type ExactDigestRetagResult struct {
	SourceReference    string
	TargetReference    string
	ExpectedDigest     string
	TargetDigestBefore string
	TargetDigestAfter  string
	TargetPreexisting  bool
	AlreadyPointed     bool
	TargetTagWritten   bool
	NewerReleaseTag    string
}

func parseImageTagReference(ref string) (repository, tag string, ok bool) {
	if !validTagRef(ref) {
		return "", "", false
	}
	idx := strings.LastIndex(ref, ":")
	if idx <= 0 || idx == len(ref)-1 {
		return "", "", false
	}
	return ref[:idx], ref[idx+1:], true
}

type retagWriteGuard func(targetBefore string) error

func retagExactDigest(client ExactDigestRegistry, sourceDigestRef, targetReference, expectedDigest string, createOnly bool) (ExactDigestRetagResult, error) {
	return retagExactDigestWithGuard(client, sourceDigestRef, targetReference, expectedDigest, createOnly, nil)
}

func retagExactDigestWithGuard(client ExactDigestRegistry, sourceDigestRef, targetReference, expectedDigest string, createOnly bool, guard retagWriteGuard) (ExactDigestRetagResult, error) {
	result := ExactDigestRetagResult{
		SourceReference: sourceDigestRef,
		TargetReference: targetReference,
		ExpectedDigest:  expectedDigest,
	}
	if client == nil {
		return result, errors.New("exact digest registry client is required")
	}
	if !isDigest(expectedDigest) {
		return result, errors.New("expected candidate digest is invalid")
	}
	if !validImageReference(sourceDigestRef) {
		return result, errors.New("source digest reference must be <image repository>@sha256:<digest>")
	}
	sourceRepo, sourceDigest, _ := strings.Cut(sourceDigestRef, "@")
	if sourceDigest != expectedDigest {
		return result, errors.New("source reference digest does not match expected candidate digest")
	}
	targetRepo, _, ok := parseImageTagReference(targetReference)
	if !ok {
		return result, errors.New("target tag reference is invalid")
	}
	if targetRepo != sourceRepo {
		return result, errors.New("target tag reference repository must equal source repository")
	}

	sourceResolved, err := client.ResolveDigest(sourceDigestRef)
	if err != nil {
		return result, fmt.Errorf("resolve source digest reference: %w", err)
	}
	if sourceResolved != expectedDigest {
		return result, errors.New("source digest reference does not resolve to expected candidate digest")
	}

	targetBefore, err := client.ResolveDigest(targetReference)
	targetExists := true
	if err != nil {
		if !errors.Is(err, ErrRegistryReferenceNotFound) {
			return result, fmt.Errorf("resolve target tag reference: %w", err)
		}
		targetExists = false
		targetBefore = ""
	}
	result.TargetPreexisting = targetExists
	result.TargetDigestBefore = targetBefore

	needWrite := false
	if targetExists {
		if targetBefore == expectedDigest {
			result.AlreadyPointed = true
		} else if createOnly {
			return result, fmt.Errorf("%w: %s points to %s", ErrRetagTargetConflict, targetReference, targetBefore)
		} else {
			needWrite = true
		}
	} else {
		needWrite = true
	}
	if needWrite {
		// The guard runs after the final target resolve and immediately
		// before the write, so it inspects the exact digest that would be
		// overwritten instead of an earlier snapshot.
		if targetExists && guard != nil {
			if err := guard(targetBefore); err != nil {
				return result, err
			}
		}
		if err := client.TagExactDigest(targetReference, expectedDigest); err != nil {
			return result, fmt.Errorf("exact digest retag failed: %w", err)
		}
		result.TargetTagWritten = true
	}

	sourceAfter, err := client.ResolveDigest(sourceDigestRef)
	if err != nil {
		return result, fmt.Errorf("re-query source digest reference: %w", err)
	}
	if sourceAfter != expectedDigest {
		return result, errors.New("source digest reference changed after retag verification")
	}
	targetAfter, err := client.ResolveDigest(targetReference)
	if err != nil {
		return result, fmt.Errorf("re-query target tag reference: %w", err)
	}
	result.TargetDigestAfter = targetAfter
	if targetAfter != expectedDigest {
		return result, errors.New("target tag digest does not equal candidate digest after retag")
	}
	return result, nil
}

func RetagFormalImageTag(client ExactDigestRegistry, sourceDigestRef, formalTagReference, expectedDigest string) (ExactDigestRetagResult, error) {
	return retagExactDigest(client, sourceDigestRef, formalTagReference, expectedDigest, true)
}

func UpdateLatestImageTag(client ExactDigestRegistry, sourceDigestRef, latestReference, expectedDigest string) (ExactDigestRetagResult, error) {
	return retagExactDigest(client, sourceDigestRef, latestReference, expectedDigest, false)
}

// FormalTagLister optionally enumerates formal release tags (vX.Y.Z) and their
// top-level manifest digests. It is used to prove that latest already points
// to a newer release before refusing or applying a latest write.
type FormalTagLister interface {
	ListFormalTagDigests(repository string) (map[string]string, error)
}

type formalVersion struct {
	major int
	minor int
	patch int
}

func parseVersionTriplet(value string) (formalVersion, bool) {
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return formalVersion{}, false
	}
	var nums [3]int
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') || strings.Trim(part, "0123456789") != "" {
			return formalVersion{}, false
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return formalVersion{}, false
		}
		nums[i] = n
	}
	return formalVersion{major: nums[0], minor: nums[1], patch: nums[2]}, true
}

func parseFormalTagVersion(tag string) (formalVersion, bool) {
	if !strings.HasPrefix(tag, "v") {
		return formalVersion{}, false
	}
	return parseVersionTriplet(strings.TrimPrefix(tag, "v"))
}

func compareFormalVersion(a, b formalVersion) int {
	for _, pair := range [][2]int{{a.major, b.major}, {a.minor, b.minor}, {a.patch, b.patch}} {
		if pair[0] < pair[1] {
			return -1
		}
		if pair[0] > pair[1] {
			return 1
		}
	}
	return 0
}

// VerifyPublishedLatestImageTag is the read-only latest branch for recovering an
// already published formal Release. It never writes the latest tag:
//   - latest must exist and resolve to a digest;
//   - latest == expectedDigest is an idempotent success;
//   - a different latest digest must match a formal tag with a strictly newer
//     semantic version than candidateVersion, proving latest already points to
//     a newer release;
//   - any inability to prove that ordering fails closed.
func VerifyPublishedLatestImageTag(client ExactDigestRegistry, sourceDigestRef, latestReference, expectedDigest, candidateVersion string) (ExactDigestRetagResult, error) {
	result := ExactDigestRetagResult{
		SourceReference: sourceDigestRef,
		TargetReference: latestReference,
		ExpectedDigest:  expectedDigest,
	}
	if client == nil {
		return result, errors.New("exact digest registry client is required")
	}
	if !isDigest(expectedDigest) {
		return result, errors.New("expected candidate digest is invalid")
	}
	if !validImageReference(sourceDigestRef) {
		return result, errors.New("source digest reference must be <image repository>@sha256:<digest>")
	}
	sourceRepo, sourceDigest, _ := strings.Cut(sourceDigestRef, "@")
	if sourceDigest != expectedDigest {
		return result, errors.New("source reference digest does not match expected candidate digest")
	}
	targetRepo, _, ok := parseImageTagReference(latestReference)
	if !ok {
		return result, errors.New("target tag reference is invalid")
	}
	if targetRepo != sourceRepo {
		return result, errors.New("target tag reference repository must equal source repository")
	}
	candidate, ok := parseVersionTriplet(candidateVersion)
	if !ok {
		return result, errors.New("candidate version must be x.y.z")
	}

	sourceResolved, err := client.ResolveDigest(sourceDigestRef)
	if err != nil {
		return result, fmt.Errorf("resolve source digest reference: %w", err)
	}
	if sourceResolved != expectedDigest {
		return result, errors.New("source digest reference does not resolve to expected candidate digest")
	}

	targetBefore, err := client.ResolveDigest(latestReference)
	if err != nil {
		if errors.Is(err, ErrRegistryReferenceNotFound) {
			return result, fmt.Errorf("%w: published latest tag is missing", ErrPublishedLatestRollback)
		}
		return result, fmt.Errorf("resolve latest tag reference: %w", err)
	}
	result.TargetPreexisting = true
	result.TargetDigestBefore = targetBefore
	result.TargetDigestAfter = targetBefore
	if targetBefore == expectedDigest {
		result.AlreadyPointed = true
		return result, nil
	}

	lister, ok := client.(FormalTagLister)
	if !ok {
		return result, fmt.Errorf("%w: cannot determine whether latest %s is newer than %s", ErrPublishedLatestRollback, targetBefore, candidateVersion)
	}
	tags, err := lister.ListFormalTagDigests(targetRepo)
	if err != nil {
		return result, fmt.Errorf("list formal tags for latest verification: %w", err)
	}
	newerTag := ""
	var newerVersion formalVersion
	for tag, digest := range tags {
		if digest != targetBefore {
			continue
		}
		version, ok := parseFormalTagVersion(tag)
		if !ok || compareFormalVersion(version, candidate) <= 0 {
			continue
		}
		if newerTag == "" || compareFormalVersion(version, newerVersion) > 0 {
			newerTag = tag
			newerVersion = version
		}
	}
	if newerTag == "" {
		return result, fmt.Errorf("%w: latest digest %s does not match the expected candidate or a newer formal release", ErrPublishedLatestRollback, targetBefore)
	}
	targetAfter, err := client.ResolveDigest(latestReference)
	if err != nil {
		return result, fmt.Errorf("re-query latest tag reference: %w", err)
	}
	if targetAfter != targetBefore {
		return result, fmt.Errorf("%w: latest tag changed during verification", ErrPublishedLatestRollback)
	}
	result.NewerReleaseTag = newerTag
	return result, nil
}

// UpdateLatestImageTagGuarded updates latest only after proving it does not
// already point to a newer formal release than candidateVersion. Without a
// candidateVersion it preserves the legacy exact-digest update contract.
func UpdateLatestImageTagGuarded(client ExactDigestRegistry, sourceDigestRef, latestReference, expectedDigest, candidateVersion string) (ExactDigestRetagResult, error) {
	if candidateVersion == "" {
		return UpdateLatestImageTag(client, sourceDigestRef, latestReference, expectedDigest)
	}
	result := ExactDigestRetagResult{
		SourceReference: sourceDigestRef,
		TargetReference: latestReference,
		ExpectedDigest:  expectedDigest,
	}
	if client == nil {
		return result, errors.New("exact digest registry client is required")
	}
	candidate, ok := parseVersionTriplet(candidateVersion)
	if !ok {
		return result, errors.New("candidate version must be x.y.z")
	}
	targetRepo, _, ok := parseImageTagReference(latestReference)
	if !ok {
		return result, errors.New("target tag reference is invalid")
	}
	guard := func(targetBefore string) error {
		lister, ok := client.(FormalTagLister)
		if !ok {
			return fmt.Errorf("%w: cannot determine whether latest %s is newer than %s", ErrPublishedLatestRollback, targetBefore, candidateVersion)
		}
		tags, err := lister.ListFormalTagDigests(targetRepo)
		if err != nil {
			return fmt.Errorf("list formal tags before latest update: %w", err)
		}
		for tag, digest := range tags {
			if digest != targetBefore {
				continue
			}
			version, ok := parseFormalTagVersion(tag)
			if ok && compareFormalVersion(version, candidate) > 0 {
				return fmt.Errorf("%w: latest already points to newer formal release %s", ErrPublishedLatestRollback, tag)
			}
		}
		return nil
	}
	return retagExactDigestWithGuard(client, sourceDigestRef, latestReference, expectedDigest, false, guard)
}
