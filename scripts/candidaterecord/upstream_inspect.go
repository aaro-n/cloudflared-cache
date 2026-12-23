package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

const (
	upstreamTagLabel      = "io.cloudflared-cache.upstream.tag"
	upstreamRevisionLabel = "io.cloudflared-cache.upstream.revision"
	ociPlatformLinuxAMD64 = "linux/amd64"

	ociManifestMediaType    = "application/vnd.oci.image.manifest.v1+json"
	dockerManifestMediaType = "application/vnd.docker.distribution.manifest.v2+json"
	ociIndexMediaType       = "application/vnd.oci.image.index.v1+json"
	dockerManifestListType  = "application/vnd.docker.distribution.manifest.list.v2+json"
)

// UpstreamImageMetadata is the read-only identity extracted from the formal
// latest image manifest/index and config blob. No layer blobs are read.
type UpstreamImageMetadata struct {
	Reference        string `json:"reference"`
	ManifestDigest   string `json:"manifest_digest"`
	Platform         string `json:"platform"`
	ConfigDigest     string `json:"config_digest"`
	UpstreamTag      string `json:"upstream_tag"`
	UpstreamRevision string `json:"upstream_revision"`
}

type ociDescriptor struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
	Platform  *struct {
		OS           string `json:"os"`
		Architecture string `json:"architecture"`
		Variant      string `json:"variant"`
	} `json:"platform"`
}

type ociIndexManifest struct {
	Manifests []ociDescriptor `json:"manifests"`
}

type ociImageManifest struct {
	Config ociDescriptor `json:"config"`
}

type ociImageConfig struct {
	Config *struct {
		Labels map[string]string `json:"Labels"`
	} `json:"config"`
}

func isImageManifestMediaType(mediaType string) bool {
	return mediaType == ociManifestMediaType || mediaType == dockerManifestMediaType
}

func isIndexMediaType(mediaType string) bool {
	return mediaType == ociIndexMediaType || mediaType == dockerManifestListType
}

func selectLinuxAMD64Manifest(manifests []ociDescriptor) (ociDescriptor, error) {
	var matches []ociDescriptor
	for _, desc := range manifests {
		if desc.Platform == nil {
			continue
		}
		if desc.Platform.OS == "linux" && desc.Platform.Architecture == "amd64" && desc.Platform.Variant == "" {
			matches = append(matches, desc)
		}
	}
	if len(matches) != 1 {
		return ociDescriptor{}, fmt.Errorf("expected exactly one linux/amd64 manifest in index, got %d", len(matches))
	}
	selected := matches[0]
	if !isDigest(selected.Digest) {
		return ociDescriptor{}, errors.New("selected index manifest digest is invalid")
	}
	if selected.MediaType != "" && !isImageManifestMediaType(selected.MediaType) {
		return ociDescriptor{}, fmt.Errorf("selected index manifest media type is unsupported: %s", selected.MediaType)
	}
	return selected, nil
}

func parseImageManifest(raw []byte) (ociImageManifest, error) {
	var manifest ociImageManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return ociImageManifest{}, fmt.Errorf("parse image manifest: %w", err)
	}
	if !isDigest(manifest.Config.Digest) {
		return ociImageManifest{}, errors.New("image manifest config descriptor is missing or invalid")
	}
	return manifest, nil
}

func extractUpstreamLabels(configRaw []byte) (string, string, error) {
	var cfg ociImageConfig
	if err := json.Unmarshal(configRaw, &cfg); err != nil {
		return "", "", fmt.Errorf("parse image config JSON: %w", err)
	}
	if cfg.Config == nil || cfg.Config.Labels == nil {
		return "", "", errors.New("image config labels are missing")
	}
	tag, ok := cfg.Config.Labels[upstreamTagLabel]
	if !ok || !validStableTag(tag) {
		return "", "", errors.New("image config upstream tag label is missing or invalid")
	}
	revision, ok := cfg.Config.Labels[upstreamRevisionLabel]
	if !ok || !isCommit(revision) {
		return "", "", errors.New("image config upstream revision label is missing or invalid")
	}
	return tag, revision, nil
}

// InspectUpstream reads only the top-level manifest/index, the selected child
// image manifest when the reference is an index, and the config blob. It never
// fetches layer blobs and never writes to the registry.
func (r *remoteRegistry) InspectUpstream(reference, platform string) (UpstreamImageMetadata, error) {
	if platform != ociPlatformLinuxAMD64 {
		return UpstreamImageMetadata{}, fmt.Errorf("unsupported platform %q (only %s is supported)", platform, ociPlatformLinuxAMD64)
	}
	if reference == "" || strings.ContainsAny(reference, " \t\r\n") {
		return UpstreamImageMetadata{}, errors.New("image reference is empty or invalid")
	}
	ref, err := name.ParseReference(reference)
	if err != nil {
		return UpstreamImageMetadata{}, fmt.Errorf("parse image reference: %w", err)
	}
	desc, err := remote.Get(ref, r.options...)
	if err != nil {
		return UpstreamImageMetadata{}, classifyRegistryError(err)
	}
	if !isDigest(desc.Digest.String()) {
		return UpstreamImageMetadata{}, errors.New("top-level manifest digest is invalid")
	}
	manifestDigest := desc.Digest.String()
	selected := desc
	mediaType := string(desc.MediaType)
	if isIndexMediaType(mediaType) {
		var index ociIndexManifest
		if err := json.Unmarshal(desc.Manifest, &index); err != nil {
			return UpstreamImageMetadata{}, fmt.Errorf("parse image index: %w", err)
		}
		child, err := selectLinuxAMD64Manifest(index.Manifests)
		if err != nil {
			return UpstreamImageMetadata{}, err
		}
		childRef, err := name.ParseReference(ref.Context().Name() + "@" + child.Digest)
		if err != nil {
			return UpstreamImageMetadata{}, fmt.Errorf("parse selected child manifest reference: %w", err)
		}
		childDesc, err := remote.Get(childRef, r.options...)
		if err != nil {
			return UpstreamImageMetadata{}, classifyRegistryError(err)
		}
		if childDesc.Digest.String() != child.Digest {
			return UpstreamImageMetadata{}, fmt.Errorf("selected child manifest digest mismatch: got %s want %s", childDesc.Digest.String(), child.Digest)
		}
		if !isImageManifestMediaType(string(childDesc.MediaType)) {
			return UpstreamImageMetadata{}, fmt.Errorf("selected child manifest media type is unsupported: %s", childDesc.MediaType)
		}
		selected = childDesc
	} else if !isImageManifestMediaType(mediaType) {
		return UpstreamImageMetadata{}, fmt.Errorf("unsupported manifest media type: %s", mediaType)
	}
	imageManifest, err := parseImageManifest(selected.Manifest)
	if err != nil {
		return UpstreamImageMetadata{}, err
	}
	img, err := selected.Image()
	if err != nil {
		return UpstreamImageMetadata{}, fmt.Errorf("resolve image manifest: %w", err)
	}
	configRaw, err := img.RawConfigFile()
	if err != nil {
		return UpstreamImageMetadata{}, classifyRegistryError(err)
	}
	if got := "sha256:" + sha256Hex(configRaw); got != imageManifest.Config.Digest {
		return UpstreamImageMetadata{}, fmt.Errorf("config blob digest mismatch: got %s want %s", got, imageManifest.Config.Digest)
	}
	tag, revision, err := extractUpstreamLabels(configRaw)
	if err != nil {
		return UpstreamImageMetadata{}, err
	}
	return UpstreamImageMetadata{
		Reference:        reference,
		ManifestDigest:   manifestDigest,
		Platform:         platform,
		ConfigDigest:     imageManifest.Config.Digest,
		UpstreamTag:      tag,
		UpstreamRevision: revision,
	}, nil
}

func redactedError(err error, secret string) error {
	if err == nil {
		return nil
	}
	message := err.Error()
	if secret != "" {
		message = strings.ReplaceAll(message, secret, "[REDACTED]")
	}
	return errors.New(message)
}

func cmdInspectUpstream(args []string, stdout, stderr io.Writer) error {
	var reference, platform, username, tokenEnv string
	fs := newFlagSet("inspect-upstream", stderr)
	fs.StringVar(&reference, "reference", "", "image reference to inspect (for example ghcr.io/owner/repo:latest)")
	fs.StringVar(&platform, "platform", ociPlatformLinuxAMD64, "required image platform (linux/amd64 only)")
	fs.StringVar(&username, "username", "", "registry username")
	fs.StringVar(&tokenEnv, "token-env", "", "name of the environment variable holding the registry token")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if reference == "" {
		return errors.New("-reference is required")
	}
	if username == "" {
		return errors.New("-username is required")
	}
	if tokenEnv == "" {
		return errors.New("-token-env is required")
	}
	token := os.Getenv(tokenEnv)
	if token == "" {
		return fmt.Errorf("registry token environment variable %s is empty", tokenEnv)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client := newRemoteRegistryWithOptions(
		remote.WithAuth(authn.FromConfig(authn.AuthConfig{Username: username, Password: token})),
		remote.WithUserAgent("cloudflared-cache-upstream-inspect/1.0"),
		remote.WithContext(ctx),
	)
	meta, err := client.InspectUpstream(reference, platform)
	if err != nil {
		return redactedError(err, token)
	}
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(meta); err != nil {
		return fmt.Errorf("encode inspect result: %w", err)
	}
	return nil
}

func init() {
	registerCLICommand("inspect-upstream", cmdInspectUpstream)
}
