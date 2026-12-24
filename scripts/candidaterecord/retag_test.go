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
	formalTags      map[string]map[string]string
	listErr         error
	onList          func(repository string)
	listCalls       []string
}

func (r *fakeExactRegistry) ListFormalTagDigests(repository string) (map[string]string, error) {
	r.listCalls = append(r.listCalls, repository)
	if r.onList != nil {
		r.onList(repository)
	}
	if r.listErr != nil {
		return nil, r.listErr
	}
	out := make(map[string]string)
	for tag, digest := range r.formalTags[repository] {
		out[tag] = digest
	}
	return out, nil
}

// exactOnlyRegistry implements only ExactDigestRegistry so tests can prove
// fail-closed behavior when formal tag enumeration is unavailable.
type exactOnlyRegistry struct {
	inner *fakeExactRegistry
}

func (r exactOnlyRegistry) ResolveDigest(reference string) (string, error) {
	return r.inner.ResolveDigest(reference)
}

func (r exactOnlyRegistry) TagExactDigest(reference, digest string) error {
	return r.inner.TagExactDigest(reference, digest)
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

func TestPublishedLatestVerificationIsReadOnly(t *testing.T) {
	sourceRef := testImageReference
	latestRef := testImageRepo + ":latest"
	repo := testImageRepo
	newerDigest := "sha256:" + strings.Repeat("3", 64)
	olderDigest := "sha256:" + strings.Repeat("4", 64)
	unknownDigest := "sha256:" + strings.Repeat("5", 64)

	// latest already equals the candidate digest: idempotent success, no writes.
	current := &fakeExactRegistry{refs: map[string]string{sourceRef: testImageDigest, latestRef: testImageDigest}}
	result, err := VerifyPublishedLatestImageTag(current, sourceRef, latestRef, testImageDigest, "0.1.0")
	if err != nil || !result.AlreadyPointed || result.TargetTagWritten || len(current.tagCalls) != 0 || len(current.listCalls) != 0 {
		t.Fatalf("current latest verify result=%+v err=%v calls=%v list=%v", result, err, current.tagCalls, current.listCalls)
	}

	// latest points to a strictly newer formal release: success, remains untouched.
	newer := &fakeExactRegistry{
		refs: map[string]string{sourceRef: testImageDigest, latestRef: newerDigest},
		formalTags: map[string]map[string]string{repo: {
			"v0.1.0": testImageDigest,
			"v0.2.0": newerDigest,
		}},
	}
	result, err = VerifyPublishedLatestImageTag(newer, sourceRef, latestRef, testImageDigest, "0.1.0")
	if err != nil || result.NewerReleaseTag != "v0.2.0" || result.TargetTagWritten || result.AlreadyPointed ||
		result.TargetDigestBefore != newerDigest || result.TargetDigestAfter != newerDigest || len(newer.tagCalls) != 0 {
		t.Fatalf("newer latest verify result=%+v err=%v calls=%v", result, err, newer.tagCalls)
	}

	// latest matching an older/same formal release or no formal tag cannot be
	// proven newer: fail closed without writing.
	older := &fakeExactRegistry{
		refs:       map[string]string{sourceRef: testImageDigest, latestRef: olderDigest},
		formalTags: map[string]map[string]string{repo: {"v0.0.9": olderDigest, "v0.1.0": testImageDigest}},
	}
	if _, err := VerifyPublishedLatestImageTag(older, sourceRef, latestRef, testImageDigest, "0.1.0"); !errors.Is(err, ErrPublishedLatestRollback) || len(older.tagCalls) != 0 {
		t.Fatalf("older latest accepted: err=%v calls=%v", err, older.tagCalls)
	}
	unknown := &fakeExactRegistry{
		refs:       map[string]string{sourceRef: testImageDigest, latestRef: unknownDigest},
		formalTags: map[string]map[string]string{repo: {"v0.2.0": newerDigest}},
	}
	if _, err := VerifyPublishedLatestImageTag(unknown, sourceRef, latestRef, testImageDigest, "0.1.0"); !errors.Is(err, ErrPublishedLatestRollback) || len(unknown.tagCalls) != 0 {
		t.Fatalf("unknown latest digest accepted: err=%v calls=%v", err, unknown.tagCalls)
	}

	// Missing latest, registry errors, missing lister and changed latest fail closed.
	missing := &fakeExactRegistry{refs: map[string]string{sourceRef: testImageDigest}}
	if _, err := VerifyPublishedLatestImageTag(missing, sourceRef, latestRef, testImageDigest, "0.1.0"); !errors.Is(err, ErrPublishedLatestRollback) {
		t.Fatalf("missing latest error=%v", err)
	}
	resolveErr := &fakeExactRegistry{
		refs:        map[string]string{sourceRef: testImageDigest},
		resolveErrs: map[string]error{latestRef: errors.New("registry timeout")},
	}
	if _, err := VerifyPublishedLatestImageTag(resolveErr, sourceRef, latestRef, testImageDigest, "0.1.0"); err == nil {
		t.Fatal("latest resolve error accepted")
	}
	noLister := exactOnlyRegistry{inner: &fakeExactRegistry{refs: map[string]string{sourceRef: testImageDigest, latestRef: newerDigest}}}
	if _, err := VerifyPublishedLatestImageTag(noLister, sourceRef, latestRef, testImageDigest, "0.1.0"); !errors.Is(err, ErrPublishedLatestRollback) {
		t.Fatalf("missing lister error=%v", err)
	}
	listErr := &fakeExactRegistry{
		refs:    map[string]string{sourceRef: testImageDigest, latestRef: newerDigest},
		listErr: errors.New("tag list failed"),
	}
	if _, err := VerifyPublishedLatestImageTag(listErr, sourceRef, latestRef, testImageDigest, "0.1.0"); err == nil {
		t.Fatal("tag list error accepted")
	}
	changed := &fakeExactRegistry{
		refs:       map[string]string{sourceRef: testImageDigest, latestRef: newerDigest},
		formalTags: map[string]map[string]string{repo: {"v0.2.0": newerDigest}},
	}
	changed.onList = func(string) { changed.refs[latestRef] = unknownDigest }
	if _, err := VerifyPublishedLatestImageTag(changed, sourceRef, latestRef, testImageDigest, "0.1.0"); err == nil {
		t.Fatal("latest change during verification accepted")
	}
	if _, err := VerifyPublishedLatestImageTag(newer, sourceRef, latestRef, expectedDigestWithOtherSource(), "0.1.0"); err == nil {
		t.Fatal("source digest mismatch accepted")
	}
	if _, err := VerifyPublishedLatestImageTag(newer, sourceRef, latestRef, testImageDigest, "bad"); err == nil {
		t.Fatal("invalid candidate version accepted")
	}
}

func expectedDigestWithOtherSource() string {
	return "sha256:" + strings.Repeat("9", 64)
}

func TestLatestGuardedRefusesNewerLatest(t *testing.T) {
	sourceRef := testImageReference
	latestRef := testImageRepo + ":latest"
	repo := testImageRepo
	newerDigest := "sha256:" + strings.Repeat("6", 64)
	olderDigest := "sha256:" + strings.Repeat("7", 64)
	unknownDigest := "sha256:" + strings.Repeat("8", 64)

	// latest already points to a newer formal release: refuse before any write.
	newer := &fakeExactRegistry{
		refs:       map[string]string{sourceRef: testImageDigest, latestRef: newerDigest},
		formalTags: map[string]map[string]string{repo: {"v0.2.0": newerDigest}},
	}
	if _, err := UpdateLatestImageTagGuarded(newer, sourceRef, latestRef, testImageDigest, "0.1.0"); !errors.Is(err, ErrPublishedLatestRollback) || len(newer.tagCalls) != 0 {
		t.Fatalf("overwrite newer latest accepted: err=%v calls=%v", err, newer.tagCalls)
	}

	// latest pointing older: forward update allowed.
	older := &fakeExactRegistry{
		refs:       map[string]string{sourceRef: testImageDigest, latestRef: olderDigest},
		formalTags: map[string]map[string]string{repo: {"v0.0.9": olderDigest}},
	}
	result, err := UpdateLatestImageTagGuarded(older, sourceRef, latestRef, testImageDigest, "0.1.0")
	if err != nil || !result.TargetTagWritten || len(older.tagCalls) != 1 || older.refs[latestRef] != testImageDigest {
		t.Fatalf("older latest forward update result=%+v err=%v calls=%v", result, err, older.tagCalls)
	}

	// Unknown digest that matches no formal tag is allowed forward (e.g. the
	// maintenance latest channel), while inability to enumerate tags fails closed.
	unknown := &fakeExactRegistry{
		refs:       map[string]string{sourceRef: testImageDigest, latestRef: unknownDigest},
		formalTags: map[string]map[string]string{repo: {"v0.2.0": newerDigest}},
	}
	if _, err := UpdateLatestImageTagGuarded(unknown, sourceRef, latestRef, testImageDigest, "0.1.0"); err != nil || len(unknown.tagCalls) != 1 {
		t.Fatalf("unknown latest forward update err=%v calls=%v", err, unknown.tagCalls)
	}
	noLister := exactOnlyRegistry{inner: &fakeExactRegistry{refs: map[string]string{sourceRef: testImageDigest, latestRef: newerDigest}}}
	if _, err := UpdateLatestImageTagGuarded(noLister, sourceRef, latestRef, testImageDigest, "0.1.0"); !errors.Is(err, ErrPublishedLatestRollback) {
		t.Fatalf("missing lister error=%v", err)
	}
	// Without candidate version the legacy update path is preserved.
	legacy := &fakeExactRegistry{refs: map[string]string{sourceRef: testImageDigest, latestRef: newerDigest}}
	if _, err := UpdateLatestImageTagGuarded(legacy, sourceRef, latestRef, testImageDigest, ""); err != nil || len(legacy.tagCalls) != 1 {
		t.Fatalf("legacy update err=%v calls=%v", err, legacy.tagCalls)
	}
	// Already at expected digest: idempotent no write.
	already := &fakeExactRegistry{refs: map[string]string{sourceRef: testImageDigest, latestRef: testImageDigest}}
	result, err = UpdateLatestImageTagGuarded(already, sourceRef, latestRef, testImageDigest, "0.1.0")
	if err != nil || !result.AlreadyPointed || len(already.tagCalls) != 0 {
		t.Fatalf("already latest result=%+v err=%v calls=%v", result, err, already.tagCalls)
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
