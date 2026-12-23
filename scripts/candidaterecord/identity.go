package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const platformLinuxAMD64 = "linux/amd64"

// Identity is the immutable core candidate identity. Field order is frozen: it
// defines the canonical JSON byte sequence used for identity_sha256.
type Identity struct {
	Project          ProjectIdentity  `json:"project"`
	CandidateVersion string           `json:"candidate_version"`
	Upstream         UpstreamIdentity `json:"upstream"`
	GoVersion        string           `json:"go_version"`
	Platform         string           `json:"platform"`
	Manifest         ManifestIdentity `json:"manifest"`
	Binary           BinaryIdentity   `json:"binary"`
	Image            ImageIdentity    `json:"image"`
}

type ProjectIdentity struct {
	Version    string `json:"version"`
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
}

type UpstreamIdentity struct {
	Tag    string `json:"tag"`
	Commit string `json:"commit"`
}

type ManifestIdentity struct {
	File    string `json:"file"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

type BinaryIdentity struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type ImageIdentity struct {
	Digest       string `json:"digest"`
	Reference    string `json:"reference"`
	ConfigDigest string `json:"config_digest"`
}

func validateIdentityShape(id Identity) error {
	p := id.Project
	if !validProjectVersion(p.Version) {
		return errors.New("identity project.version is invalid")
	}
	if !validRepo(p.Repository) {
		return errors.New("identity project.repository is invalid")
	}
	if !isCommit(p.Commit) {
		return errors.New("identity project.commit is invalid")
	}
	if !validCandidateVersion(p.Version, id.CandidateVersion) {
		return fmt.Errorf("identity candidate_version %q is not <project.version>-rc.<N>", id.CandidateVersion)
	}
	if !validStableTag(id.Upstream.Tag) {
		return errors.New("identity upstream.tag is not a stable x.y.z release")
	}
	if !isCommit(id.Upstream.Commit) {
		return errors.New("identity upstream.commit is invalid")
	}
	if !validGoVersion(id.GoVersion) {
		return errors.New("identity go_version is not goMAJOR.MINOR.PATCH")
	}
	if id.Platform != platformLinuxAMD64 {
		return errors.New("identity platform must be linux/amd64")
	}
	if id.Manifest.File != manifestFile {
		return errors.New("identity manifest.file must be build-manifest.json")
	}
	if id.Manifest.Version == legacyManifestVersionV1 {
		return fmt.Errorf("legacy %s is not accepted", legacyManifestVersionV1)
	}
	if id.Manifest.Version != manifestVersion {
		return errors.New("identity manifest.version must be build-input-manifest-v2")
	}
	if !isSHA(id.Manifest.SHA256) {
		return errors.New("identity manifest.sha256 is invalid")
	}
	if !validBinaryFile(id.Binary.File) {
		return errors.New("identity binary.file is invalid")
	}
	if !isSHA(id.Binary.SHA256) {
		return errors.New("identity binary.sha256 is invalid")
	}
	if id.Binary.Size <= 0 {
		return errors.New("identity binary.size must be positive")
	}
	if !isDigest(id.Image.Digest) {
		return errors.New("identity image.digest is invalid")
	}
	if !validImageReference(id.Image.Reference) {
		return errors.New("identity image.reference must be <repository>@sha256:<digest>")
	}
	imageRepo, refDigest, _ := strings.Cut(id.Image.Reference, "@")
	if refDigest != id.Image.Digest {
		return errors.New("identity image.reference digest does not match image.digest")
	}
	expectedRepo, ok := expectedProjectImageRepository(id.Project.Repository)
	if !ok || imageRepo != expectedRepo {
		return errors.New("identity image.reference repository does not match project.repository")
	}
	if !isDigest(id.Image.ConfigDigest) {
		return errors.New("identity image.config_digest is invalid")
	}
	return nil
}

func canonicalIdentityBytes(id Identity) []byte {
	b, err := json.Marshal(id)
	if err != nil {
		panic("candidaterecord: marshal canonical identity: " + err.Error())
	}
	return b
}

func identitySHA(id Identity) string {
	return sha256Hex(canonicalIdentityBytes(id))
}

func buildIdentity(assets verifiedAssets, candidateVersion string) (Identity, error) {
	m := assets.manifest
	if !validCandidateVersion(m.Project.Version, candidateVersion) {
		return Identity{}, fmt.Errorf("candidate version %q is not <project.version>-rc.<N>", candidateVersion)
	}
	id := Identity{
		Project: ProjectIdentity{
			Version:    m.Project.Version,
			Repository: m.Project.Repository,
			Commit:     m.Project.Commit,
		},
		CandidateVersion: candidateVersion,
		Upstream: UpstreamIdentity{
			Tag:    m.Upstream.Tag,
			Commit: m.Upstream.Commit,
		},
		GoVersion: m.Toolchain.GOVERSION,
		Platform:  platformLinuxAMD64,
		Manifest: ManifestIdentity{
			File:    manifestFile,
			Version: m.ManifestVersion,
			SHA256:  assets.manifestSHA,
		},
		Binary: BinaryIdentity{
			File:   m.Output.Binary,
			SHA256: assets.binarySHA,
			Size:   assets.binarySize,
		},
		Image: ImageIdentity{
			Digest:       assets.imageIdentity.Image.Digest,
			Reference:    assets.imageIdentity.Image.Reference,
			ConfigDigest: assets.imageIdentity.Image.ConfigDigest,
		},
	}
	if err := validateIdentityShape(id); err != nil {
		return Identity{}, err
	}
	return id, nil
}
