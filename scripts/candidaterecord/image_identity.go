package main

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"
)

const (
	recordVersion         = "image-identity-record-v2"
	legacyRecordVersionV1 = "image-identity-record-v1"
	imageTitle            = "cloudflared-cache"
	topSource             = "https://github.com/cloudflare/cloudflared"
)

var allowedMediaTypes = map[string]bool{
	"application/vnd.oci.image.manifest.v1+json":           true,
	"application/vnd.docker.distribution.manifest.v2+json": true,
}

type ImageIdentityRecord struct {
	RecordVersion string         `json:"record_version"`
	GeneratedAt   string         `json:"generated_at"`
	RunID         string         `json:"run_id"`
	BuildID       string         `json:"build_id"`
	Manifest      RecordManifest `json:"manifest"`
	Project       RecordProject  `json:"project"`
	Upstream      RecordUpstream `json:"upstream"`
	BaseImage     RecordBase     `json:"base_image"`
	Binary        RecordBinary   `json:"binary"`
	Image         RecordImage    `json:"image"`
}

type RecordManifest struct {
	File    string `json:"file"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

type RecordProject struct {
	Version    string `json:"version"`
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
	Source     string `json:"source"`
}

type RecordUpstream struct {
	Tag    string `json:"tag"`
	Commit string `json:"commit"`
}

type RecordBase struct {
	Reference string `json:"reference"`
	Digest    string `json:"digest"`
	Platform  string `json:"platform"`
}

type RecordBinary struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type RecordImage struct {
	Platform     string            `json:"platform"`
	Tags         []string          `json:"tags"`
	Digest       string            `json:"digest"`
	Reference    string            `json:"reference"`
	ConfigDigest string            `json:"config_digest"`
	MediaType    string            `json:"media_type"`
	Labels       map[string]string `json:"labels"`
}

var imageRecordJSONKeys = collectJSONKeys(ImageIdentityRecord{})

func readImageIdentity(path string) (ImageIdentityRecord, error) {
	var rec ImageIdentityRecord
	if _, err := readStrictFile(path, imageRecordJSONKeys, &rec); err != nil {
		return ImageIdentityRecord{}, err
	}
	return rec, nil
}

func validateImageRecord(rec ImageIdentityRecord, m Manifest, manifestSHA string) error {
	if rec.RecordVersion == legacyRecordVersionV1 {
		return fmt.Errorf("legacy %s is not accepted for new builds", legacyRecordVersionV1)
	}
	if rec.RecordVersion != recordVersion {
		return errors.New("record version mismatch")
	}
	if _, err := time.Parse(time.RFC3339, rec.GeneratedAt); err != nil {
		return errors.New("record generated_at is not RFC3339")
	}
	if rec.RunID != m.RunID || rec.BuildID != m.BuildID {
		return errors.New("record run/build identity mismatch")
	}
	if rec.Manifest.File != manifestFile || rec.Manifest.Version != manifestVersion ||
		!isSHA(rec.Manifest.SHA256) || rec.Manifest.SHA256 != manifestSHA {
		return errors.New("record manifest binding mismatch")
	}
	if !validProjectVersion(rec.Project.Version) || rec.Project.Version != m.Project.Version ||
		!validSource(rec.Project.Source) || rec.Project.Repository != m.Project.Repository ||
		rec.Project.Commit != m.Project.Commit {
		return errors.New("record project mismatch")
	}
	if rec.Upstream.Tag != m.Upstream.Tag || rec.Upstream.Commit != m.Upstream.Commit {
		return errors.New("record upstream mismatch")
	}
	if rec.BaseImage != (RecordBase{Reference: m.BaseImage.Reference, Digest: m.BaseImage.Digest, Platform: m.BaseImage.Platform}) {
		return errors.New("record base_image mismatch")
	}
	if rec.Binary.File != m.Output.Binary || rec.Binary.SHA256 != m.Output.SHA256 || rec.Binary.Size != m.Output.Size {
		return errors.New("record binary mismatch")
	}
	img := rec.Image
	if img.Platform != "linux/amd64" || !isDigest(img.Digest) || !isDigest(img.ConfigDigest) {
		return errors.New("record image digest/platform invalid")
	}
	if !allowedMediaTypes[img.MediaType] {
		return errors.New("record image media_type invalid")
	}
	if !validImageReference(img.Reference) {
		return errors.New("record image reference invalid")
	}
	repo, refDigest, _ := strings.Cut(img.Reference, "@")
	if refDigest != img.Digest {
		return errors.New("record image reference digest mismatch")
	}
	expectedRepo, ok := expectedProjectImageRepository(m.Project.Repository)
	if !ok || repo != expectedRepo {
		return errors.New("record image repository does not match project repository")
	}
	if len(img.Tags) == 0 {
		return errors.New("record image tags missing")
	}
	if !sort.StringsAreSorted(img.Tags) {
		return errors.New("record image tags must be sorted")
	}
	seen := map[string]bool{}
	for _, tag := range img.Tags {
		if !validTagRef(tag) || seen[tag] {
			return fmt.Errorf("record image tag invalid or duplicate %q", tag)
		}
		seen[tag] = true
		tRepo, _, _ := strings.Cut(tag, ":")
		if tRepo != repo {
			return fmt.Errorf("record image tag repo mismatch: %q", tag)
		}
	}
	if !reflect.DeepEqual(img.Labels, expectedLabels(m, rec.Project.Source, manifestSHA)) {
		return errors.New("record image labels mismatch")
	}
	return nil
}

func expectedLabels(m Manifest, source, manifestSHA string) map[string]string {
	if !validSource(source) || !isSHA(manifestSHA) || m.Output == nil {
		return nil
	}
	return map[string]string{
		"org.opencontainers.image.title":             imageTitle,
		"org.opencontainers.image.version":           m.Project.Version,
		"org.opencontainers.image.revision":          m.Project.Commit,
		"org.opencontainers.image.source":            source,
		"io.cloudflared-cache.project.version":       m.Project.Version,
		"io.cloudflared-cache.upstream.image":        m.BaseImage.Reference,
		"io.cloudflared-cache.upstream.source":       topSource,
		"io.cloudflared-cache.upstream.tag":          m.Upstream.Tag,
		"io.cloudflared-cache.upstream.revision":     m.Upstream.Commit,
		"io.cloudflared-cache.project.revision":      m.Project.Commit,
		"io.cloudflared-cache.binary.sha256":         m.Output.SHA256,
		"io.cloudflared-cache.build.manifest.sha256": manifestSHA,
	}
}
