package main

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrRegistryReferenceNotFound = errors.New("registry reference not found")
	ErrRetagTargetConflict       = errors.New("retag target tag already points to different digest")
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

func retagExactDigest(client ExactDigestRegistry, sourceDigestRef, targetReference, expectedDigest string, createOnly bool) (ExactDigestRetagResult, error) {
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
