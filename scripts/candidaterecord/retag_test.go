package main

import (
	"errors"
	"strings"
	"testing"
)

type fakeExactRegistry struct {
	refs            map[string]string
	resolveErrs     map[string]error
	tagErrs         map[string]error
	corruptAfterTag map[string]string
	onTag           func(reference, digest string)
	resolveCalls    []string
	tagCalls        []string
}

func (r *fakeExactRegistry) ResolveDigest(reference string) (string, error) {
	r.resolveCalls = append(r.resolveCalls, reference)
	if err := r.resolveErrs[reference]; err != nil {
		return "", err
	}
	if digest, ok := r.refs[reference]; ok {
		return digest, nil
	}
	return "", ErrRegistryReferenceNotFound
}

func (r *fakeExactRegistry) TagExactDigest(reference, digest string) error {
	r.tagCalls = append(r.tagCalls, reference+"="+digest)
	if err := r.tagErrs[reference]; err != nil {
		return err
	}
	r.refs[reference] = digest
	if r.onTag != nil {
		r.onTag(reference, digest)
	}
	if wrong, ok := r.corruptAfterTag[reference]; ok {
		r.refs[reference] = wrong
	}
	return nil
}

func TestFormalImageTagRetagExactDigest(t *testing.T) {
	sourceRef := testImageReference
	formalRef := testImageRepo + ":v0.1.0"
	otherDigest := "sha256:" + strings.Repeat("1", 64)

	// Absent formal tag: create with exact digest and re-query both refs.
	registry := &fakeExactRegistry{
		refs: map[string]string{sourceRef: testImageDigest},
	}
	result, err := RetagFormalImageTag(registry, sourceRef, formalRef, testImageDigest)
	if err != nil {
		t.Fatalf("formal retag failed: %v", err)
	}
	if registry.refs[formalRef] != testImageDigest || registry.refs[sourceRef] != testImageDigest {
		t.Fatalf("registry refs not set correctly: %+v", registry.refs)
	}
	if len(registry.tagCalls) != 1 || registry.tagCalls[0] != formalRef+"="+testImageDigest {
		t.Fatalf("unexpected tag calls: %v", registry.tagCalls)
	}
	if !result.TargetTagWritten || result.AlreadyPointed || result.TargetPreexisting || result.TargetDigestBefore != "" || result.TargetDigestAfter != testImageDigest {
		t.Fatalf("unexpected result: %+v", result)
	}
	if len(registry.resolveCalls) < 4 {
		t.Fatalf("expected pre/post source and target queries, got %v", registry.resolveCalls)
	}

	// Existing formal tag pointing to candidate digest is idempotent: no write,
	// but both refs are still re-queried.
	idempotent := &fakeExactRegistry{
		refs: map[string]string{sourceRef: testImageDigest, formalRef: testImageDigest},
	}
	result, err = RetagFormalImageTag(idempotent, sourceRef, formalRef, testImageDigest)
	if err != nil {
		t.Fatalf("idempotent formal retag failed: %v", err)
	}
	if len(idempotent.tagCalls) != 0 || !result.TargetPreexisting || !result.AlreadyPointed || result.TargetTagWritten {
		t.Fatalf("idempotent formal retag wrote or misreported: result=%+v calls=%v", result, idempotent.tagCalls)
	}

	// Existing formal tag pointing elsewhere must fail closed without moving it.
	conflict := &fakeExactRegistry{
		refs: map[string]string{sourceRef: testImageDigest, formalRef: otherDigest},
	}
	result, err = RetagFormalImageTag(conflict, sourceRef, formalRef, testImageDigest)
	if !errors.Is(err, ErrRetagTargetConflict) {
		t.Fatalf("conflict error=%v want ErrRetagTargetConflict", err)
	}
	if len(conflict.tagCalls) != 0 || conflict.refs[formalRef] != otherDigest {
		t.Fatalf("conflict moved existing formal tag: refs=%+v calls=%v", conflict.refs, conflict.tagCalls)
	}
	if result.TargetDigestBefore != otherDigest || result.TargetTagWritten {
		t.Fatalf("unexpected conflict result: %+v", result)
	}

	// Source digest mismatch/absence, target format/repo errors, transient
	// errors, and post-write verification failures all fail closed.
	mismatchSource := &fakeExactRegistry{refs: map[string]string{sourceRef: otherDigest}}
	if _, err := RetagFormalImageTag(mismatchSource, sourceRef, formalRef, testImageDigest); err == nil {
		t.Fatalf("source digest mismatch accepted")
	}
	missingSource := &fakeExactRegistry{refs: map[string]string{}}
	if _, err := RetagFormalImageTag(missingSource, sourceRef, formalRef, testImageDigest); !errors.Is(err, ErrRegistryReferenceNotFound) {
		t.Fatalf("missing source error=%v", err)
	}
	badTargetRepo := "ghcr.io/other/repo:v0.1.0"
	if _, err := RetagFormalImageTag(registry, sourceRef, badTargetRepo, testImageDigest); err == nil {
		t.Fatalf("cross-repository target accepted")
	}
	badTargetRef := testImageRepo + ":bad tag"
	if _, err := RetagFormalImageTag(registry, sourceRef, badTargetRef, testImageDigest); err == nil {
		t.Fatalf("invalid target tag reference accepted")
	}
	targetResolveErr := &fakeExactRegistry{
		refs:        map[string]string{sourceRef: testImageDigest},
		resolveErrs: map[string]error{formalRef: errors.New("registry timeout")},
	}
	if _, err := RetagFormalImageTag(targetResolveErr, sourceRef, formalRef, testImageDigest); err == nil {
		t.Fatalf("target resolve error accepted")
	}
	tagErr := &fakeExactRegistry{
		refs:    map[string]string{sourceRef: testImageDigest},
		tagErrs: map[string]error{formalRef: errors.New("registry write failed")},
	}
	if _, err := RetagFormalImageTag(tagErr, sourceRef, formalRef, testImageDigest); err == nil {
		t.Fatalf("tag write error accepted")
	}
	if _, ok := tagErr.refs[formalRef]; ok {
		t.Fatalf("failed tag write created target ref")
	}
	postVerifyMismatch := &fakeExactRegistry{
		refs:            map[string]string{sourceRef: testImageDigest},
		corruptAfterTag: map[string]string{formalRef: otherDigest},
	}
	result, err = RetagFormalImageTag(postVerifyMismatch, sourceRef, formalRef, testImageDigest)
	if err == nil {
		t.Fatalf("post-retag target digest mismatch accepted")
	}
	if !result.TargetTagWritten || result.TargetDigestAfter != otherDigest {
		t.Fatalf("post-retag failure result did not report written tag/observed digest: %+v", result)
	}
}

func TestLatestImageTagExactDigestUpdate(t *testing.T) {
	sourceRef := testImageReference
	latestRef := testImageRepo + ":latest"
	otherDigest := "sha256:" + strings.Repeat("2", 64)

	// Updating an existing latest tag to the new candidate digest is allowed
	// and verified by re-querying source and latest.
	registry := &fakeExactRegistry{
		refs: map[string]string{sourceRef: testImageDigest, latestRef: otherDigest},
	}
	result, err := UpdateLatestImageTag(registry, sourceRef, latestRef, testImageDigest)
	if err != nil {
		t.Fatalf("latest update failed: %v", err)
	}
	if registry.refs[latestRef] != testImageDigest || len(registry.tagCalls) != 1 {
		t.Fatalf("latest update did not retag exact digest: refs=%+v calls=%v", registry.refs, registry.tagCalls)
	}
	if !result.TargetPreexisting || result.AlreadyPointed || !result.TargetTagWritten ||
		result.TargetDigestBefore != otherDigest || result.TargetDigestAfter != testImageDigest {
		t.Fatalf("unexpected latest result: %+v", result)
	}

	// Already pointing at candidate digest: idempotent, no tag write.
	already := &fakeExactRegistry{
		refs: map[string]string{sourceRef: testImageDigest, latestRef: testImageDigest},
	}
	result, err = UpdateLatestImageTag(already, sourceRef, latestRef, testImageDigest)
	if err != nil {
		t.Fatalf("idempotent latest update failed: %v", err)
	}
	if len(already.tagCalls) != 0 || !result.AlreadyPointed || result.TargetTagWritten {
		t.Fatalf("idempotent latest update wrote or misreported: result=%+v calls=%v", result, already.tagCalls)
	}

	// Absent latest tag is created with exact digest.
	absent := &fakeExactRegistry{refs: map[string]string{sourceRef: testImageDigest}}
	result, err = UpdateLatestImageTag(absent, sourceRef, latestRef, testImageDigest)
	if err != nil || !result.TargetTagWritten || result.TargetPreexisting {
		t.Fatalf("absent latest update failed: result=%+v err=%v", result, err)
	}

	// Update succeeds but post-verification detects source changed: fail closed.
	sourceChanged := &fakeExactRegistry{refs: map[string]string{sourceRef: testImageDigest}}
	sourceChanged.onTag = func(reference, digest string) {
		if reference == latestRef {
			sourceChanged.refs[sourceRef] = otherDigest
		}
	}
	result, err = UpdateLatestImageTag(sourceChanged, sourceRef, latestRef, testImageDigest)
	if err == nil {
		t.Fatalf("source change after latest update not detected")
	}
	if !result.TargetTagWritten {
		t.Fatalf("source-change failure did not report target write: %+v", result)
	}

	if _, err := UpdateLatestImageTag(nil, sourceRef, latestRef, testImageDigest); err == nil {
		t.Fatalf("nil registry accepted")
	}
}
