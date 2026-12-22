package main

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"
)

var (
	ErrEvidenceRefAlreadyExists   = errors.New("evidence ref already exists")
	ErrEvidenceRefConflict        = errors.New("evidence ref conflict")
	ErrEvidenceRefOrphanedVersion = errors.New("version authority ref exists without completion_id ref")
)

// EvidenceBundleCommit is the local deterministic representation of one final
// evidence commit/tree. TreeSHA256 and CommitSHA256 are local content
// fingerprints for fake-storage/validation tests, not GitHub Git object IDs;
// real ref creation and O-2 behavior remain pending.
type EvidenceBundleCommit struct {
	Files        []EvidenceBundleFile
	TreeSHA256   string
	CommitSHA256 string
}

type EvidenceRefState struct {
	Exists bool
	Commit EvidenceBundleCommit
}

type EvidenceRefStore interface {
	Get(ref string) (EvidenceRefState, error)
	CreateOnly(ref string, commit EvidenceBundleCommit) error
}

func validBundleFilePath(path string) bool {
	return isCleanRel(path) && !strings.Contains(path, "/./")
}

func BuildEvidenceBundleCommit(files []EvidenceBundleFile) (EvidenceBundleCommit, error) {
	if len(files) == 0 {
		return EvidenceBundleCommit{}, errors.New("evidence bundle is empty")
	}
	sorted := make([]EvidenceBundleFile, len(files))
	seen := map[string]bool{}
	for i, f := range files {
		if !validBundleFilePath(f.Path) {
			return EvidenceBundleCommit{}, fmt.Errorf("invalid evidence bundle path %q", f.Path)
		}
		if seen[f.Path] {
			return EvidenceBundleCommit{}, fmt.Errorf("duplicate evidence bundle path %q", f.Path)
		}
		seen[f.Path] = true
		sorted[i] = EvidenceBundleFile{
			Path:    f.Path,
			Content: append([]byte(nil), f.Content...),
		}
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	treeSHA, err := EvidenceBundleDigest(sorted)
	if err != nil {
		return EvidenceBundleCommit{}, err
	}
	commitSHA := sha256Hex([]byte("evidence-bundle-commit-v1\n" + treeSHA))
	return EvidenceBundleCommit{
		Files:        sorted,
		TreeSHA256:   treeSHA,
		CommitSHA256: commitSHA,
	}, nil
}

func validateEvidenceBundleCommit(commit EvidenceBundleCommit) (EvidenceBundleCommit, error) {
	if commit.TreeSHA256 == "" || commit.CommitSHA256 == "" {
		return EvidenceBundleCommit{}, errors.New("evidence bundle commit digest is missing")
	}
	rebuilt, err := BuildEvidenceBundleCommit(commit.Files)
	if err != nil {
		return EvidenceBundleCommit{}, err
	}
	if rebuilt.TreeSHA256 != commit.TreeSHA256 || rebuilt.CommitSHA256 != commit.CommitSHA256 {
		return EvidenceBundleCommit{}, errors.New("evidence bundle commit digest does not match files")
	}
	return rebuilt, nil
}

func sameEvidenceBundleCommit(a, b EvidenceBundleCommit) bool {
	av, err := validateEvidenceBundleCommit(a)
	if err != nil {
		return false
	}
	bv, err := validateEvidenceBundleCommit(b)
	if err != nil {
		return false
	}
	if av.TreeSHA256 != bv.TreeSHA256 || av.CommitSHA256 != bv.CommitSHA256 {
		return false
	}
	if len(av.Files) != len(bv.Files) {
		return false
	}
	for i := range av.Files {
		if av.Files[i].Path != bv.Files[i].Path || !bytes.Equal(av.Files[i].Content, bv.Files[i].Content) {
			return false
		}
	}
	return true
}

func BuildNormalEvidenceCommit(candidateRecordRaw, progressRaw, postReleaseAuditRaw []byte) (EvidenceBundleCommit, error) {
	files, err := NormalFinalEvidenceFiles(candidateRecordRaw, progressRaw, postReleaseAuditRaw)
	if err != nil {
		return EvidenceBundleCommit{}, err
	}
	return BuildEvidenceBundleCommit(files)
}

func BuildRecoveryEvidenceCommit(evidenceRaw, completionRaw, postReleaseAuditRaw []byte, id Identity) (EvidenceBundleCommit, error) {
	files, err := RecoveryFinalEvidenceFiles(evidenceRaw, completionRaw, postReleaseAuditRaw, id)
	if err != nil {
		return EvidenceBundleCommit{}, err
	}
	return BuildEvidenceBundleCommit(files)
}

func validEvidenceRefName(ref, label string) error {
	if ref == "" || len(ref) > 256 {
		return fmt.Errorf("%s is invalid", label)
	}
	for i := 0; i < len(ref); i++ {
		if ref[i] < 0x21 || ref[i] > 0x7e {
			return fmt.Errorf("%s is invalid", label)
		}
	}
	return nil
}

func createOnlyVerifiedEvidenceRef(store EvidenceRefStore, ref string, commit EvidenceBundleCommit) error {
	err := store.CreateOnly(ref, commit)
	if err == nil {
		return nil
	}
	if !errors.Is(err, ErrEvidenceRefAlreadyExists) {
		return err
	}
	state, getErr := store.Get(ref)
	if getErr != nil {
		return getErr
	}
	if !state.Exists {
		return fmt.Errorf("evidence ref %s reported existing but lookup returned absent: %w", ref, ErrEvidenceRefConflict)
	}
	if !sameEvidenceBundleCommit(state.Commit, commit) {
		return fmt.Errorf("evidence ref %s already exists with different content: %w", ref, ErrEvidenceRefConflict)
	}
	return nil
}

func FinalizeNormalEvidenceBundle(store EvidenceRefStore, versionAuthorityRef string, commit EvidenceBundleCommit) error {
	if store == nil {
		return errors.New("evidence ref store is required")
	}
	if err := validEvidenceRefName(versionAuthorityRef, "version authority ref"); err != nil {
		return err
	}
	if _, err := validateEvidenceBundleCommit(commit); err != nil {
		return err
	}
	if err := createOnlyVerifiedEvidenceRef(store, versionAuthorityRef, commit); err != nil {
		return fmt.Errorf("finalize normal evidence: %w", err)
	}
	return nil
}

func FinalizeRecoveryEvidenceBundle(store EvidenceRefStore, versionAuthorityRef, completionIDRef string, commit EvidenceBundleCommit) error {
	if store == nil {
		return errors.New("evidence ref store is required")
	}
	if err := validEvidenceRefName(versionAuthorityRef, "version authority ref"); err != nil {
		return err
	}
	if err := validEvidenceRefName(completionIDRef, "completion_id ref"); err != nil {
		return err
	}
	if versionAuthorityRef == completionIDRef {
		return errors.New("version authority ref and completion_id ref must be different")
	}
	if _, err := validateEvidenceBundleCommit(commit); err != nil {
		return err
	}
	versionState, err := store.Get(versionAuthorityRef)
	if err != nil {
		return fmt.Errorf("lookup version authority ref: %w", err)
	}
	completionState, err := store.Get(completionIDRef)
	if err != nil {
		return fmt.Errorf("lookup completion_id ref: %w", err)
	}
	if versionState.Exists && !completionState.Exists {
		// Only version authority ref exists: stop for manual audit without
		// creating another completion evidence ref.
		return fmt.Errorf("%w: %s exists without %s", ErrEvidenceRefOrphanedVersion, versionAuthorityRef, completionIDRef)
	}
	if !completionState.Exists {
		if err := createOnlyVerifiedEvidenceRef(store, completionIDRef, commit); err != nil {
			return fmt.Errorf("finalize recovery evidence completion_id ref: %w", err)
		}
	} else if !sameEvidenceBundleCommit(completionState.Commit, commit) {
		return fmt.Errorf("completion_id ref %s already exists with different content: %w", completionIDRef, ErrEvidenceRefConflict)
	}
	if versionState.Exists {
		if !sameEvidenceBundleCommit(versionState.Commit, commit) {
			return fmt.Errorf("version authority ref %s already exists with different content: %w", versionAuthorityRef, ErrEvidenceRefConflict)
		}
		return nil
	}
	if err := createOnlyVerifiedEvidenceRef(store, versionAuthorityRef, commit); err != nil {
		return fmt.Errorf("finalize recovery evidence version authority ref: %w", err)
	}
	return nil
}
