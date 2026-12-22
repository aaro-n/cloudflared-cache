package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

const (
	manifestVersion         = "build-input-manifest-v2"
	legacyManifestVersionV1 = "build-input-manifest-v1"
	stateFinal              = "final"
	manifestFile            = "build-manifest.json"
	targetPackage           = "./cmd/cloudflared"
)

var fixedExclusions = []string{".git", "dist"}

type Manifest struct {
	ManifestVersion string        `json:"manifest_version"`
	ManifestState   string        `json:"manifest_state"`
	GeneratedAt     string        `json:"generated_at"`
	RunID           string        `json:"run_id"`
	BuildID         string        `json:"build_id"`
	Project         ProjectInfo   `json:"project"`
	Upstream        UpstreamInfo  `json:"upstream"`
	Patches         PatchesInfo   `json:"patches"`
	Inputs          InputsInfo    `json:"inputs"`
	Toolchain       ToolchainInfo `json:"toolchain"`
	Build           BuildInfo     `json:"build"`
	BaseImage       BaseImageInfo `json:"base_image"`
	Output          *OutputInfo   `json:"output,omitempty"`
}

type ProjectInfo struct {
	Version              string `json:"version"`
	Repository           string `json:"repository"`
	Commit               string `json:"commit"`
	WorktreeClean        bool   `json:"worktree_clean"`
	WorktreeStatusSHA256 string `json:"worktree_status_sha256"`
}

type UpstreamInfo struct {
	Tag           string `json:"tag"`
	Commit        string `json:"commit"`
	LockSHA256    string `json:"lock_sha256"`
	AssembledHead string `json:"assembled_head"`
}

type PatchFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type PatchesInfo struct {
	Files            []PatchFile `json:"files"`
	SeriesSHA256     string      `json:"series_sha256"`
	SeriesFileSHA256 string      `json:"series_file_sha256"`
}

type InputsInfo struct {
	BuildDir            string   `json:"build_dir"`
	AssembledDiffSHA256 string   `json:"assembled_diff_sha256"`
	CacheTreeSHA256     string   `json:"cache_tree_sha256"`
	CacheFileCount      int      `json:"cache_file_count"`
	BuildTreeSHA256     string   `json:"build_tree_sha256"`
	BuildTreeExclusions []string `json:"build_tree_exclusions"`
}

type ToolchainInfo struct {
	GoVersionOutput string `json:"go_version_output"`
	GOVERSION       string `json:"goversion"`
	GOOS            string `json:"goos"`
	GOARCH          string `json:"goarch"`
	CGOEnabled      string `json:"cgo_enabled"`
	GOTOOLCHAIN     string `json:"gotoolchain"`
}

type BuildInfo struct {
	Target     string   `json:"target"`
	GOOS       string   `json:"goos"`
	GOARCH     string   `json:"goarch"`
	CGOEnabled string   `json:"cgo_enabled"`
	GOAMD64    string   `json:"goamd64,omitempty"`
	GoVersion  string   `json:"go_version"`
	GOFLAGS    string   `json:"goflags"`
	GOWORK     string   `json:"gowork"`
	Trimpath   bool     `json:"trimpath"`
	Buildvcs   bool     `json:"buildvcs"`
	LDFlags    []string `json:"ldflags"`
}

type BaseImageInfo struct {
	Reference string `json:"reference"`
	Digest    string `json:"digest"`
	Platform  string `json:"platform"`
}

type OutputInfo struct {
	Binary  string `json:"binary"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	BuiltAt string `json:"built_at"`
}

type verifiedAssets struct {
	manifest      Manifest
	manifestSHA   string
	binarySHA     string
	binarySize    int64
	imageIdentity ImageIdentityRecord
}

var manifestJSONKeys = collectJSONKeys(Manifest{})

func readAssetManifest(path, expectedSHA string) (Manifest, string, error) {
	if !isSHA(expectedSHA) {
		return Manifest{}, "", errors.New("-manifest-sha256 must be 64 lowercase hex")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, "", fmt.Errorf("read manifest %s: %w", path, err)
	}
	var m Manifest
	if err := decodeStrict(data, manifestJSONKeys, &m); err != nil {
		return Manifest{}, "", fmt.Errorf("manifest %s: %w", path, err)
	}
	if err := validateManifest(m); err != nil {
		return Manifest{}, "", fmt.Errorf("manifest %s: %w", path, err)
	}
	sum := sha256Hex(data)
	if sum != expectedSHA {
		return Manifest{}, "", fmt.Errorf("manifest SHA-256 mismatch: got %s want %s", sum, expectedSHA)
	}
	return m, sum, nil
}

func validateManifest(m Manifest) error {
	if m.ManifestVersion == legacyManifestVersionV1 {
		return fmt.Errorf("legacy %s is not accepted for new builds", legacyManifestVersionV1)
	}
	if m.ManifestVersion != manifestVersion || m.ManifestState != stateFinal {
		return errors.New("manifest version or state mismatch")
	}
	if _, err := time.Parse(time.RFC3339, m.GeneratedAt); err != nil {
		return errors.New("generated_at is not RFC3339")
	}
	if m.RunID == "" || m.BuildID == "" || !printable(m.RunID) || !printable(m.BuildID) {
		return errors.New("manifest run identity is invalid")
	}
	if !validProjectVersion(m.Project.Version) || m.Project.Repository == "" || !validRepo(m.Project.Repository) ||
		!isCommit(m.Project.Commit) || !m.Project.WorktreeClean || !isSHA(m.Project.WorktreeStatusSHA256) {
		return errors.New("manifest project identity is invalid")
	}
	if !validStableTag(m.Upstream.Tag) || !isCommit(m.Upstream.Commit) || m.Upstream.AssembledHead != m.Upstream.Commit ||
		!isSHA(m.Upstream.LockSHA256) {
		return errors.New("manifest upstream identity is invalid")
	}
	if len(m.Patches.Files) == 0 || !isSHA(m.Patches.SeriesSHA256) || !isSHA(m.Patches.SeriesFileSHA256) {
		return errors.New("manifest patches are incomplete")
	}
	seen := map[string]bool{}
	for _, pf := range m.Patches.Files {
		if !isValidSeriesName(pf.Name) || !isSHA(pf.SHA256) || pf.Size <= 0 || seen[pf.Name] {
			return fmt.Errorf("invalid patch entry %q", pf.Name)
		}
		seen[pf.Name] = true
	}
	in := m.Inputs
	if !isCleanRel(in.BuildDir) || !isSHA(in.AssembledDiffSHA256) || !isSHA(in.CacheTreeSHA256) ||
		in.CacheFileCount <= 0 || !isSHA(in.BuildTreeSHA256) || !reflect.DeepEqual(in.BuildTreeExclusions, fixedExclusions) {
		return errors.New("manifest inputs are invalid")
	}
	tc, bd := m.Toolchain, m.Build
	if tc.GoVersionOutput == "" || tc.GOVERSION == "" || tc.GOOS == "" || tc.GOARCH == "" ||
		tc.CGOEnabled == "" || tc.GOTOOLCHAIN != "local" {
		return errors.New("manifest toolchain is invalid")
	}
	if !validGoVersion(tc.GOVERSION) {
		return errors.New("manifest toolchain goversion is not goMAJOR.MINOR.PATCH")
	}
	if bd.GoVersion != tc.GOVERSION {
		return errors.New("manifest build go_version must equal toolchain goversion")
	}
	if bd.Target != targetPackage || bd.GOOS != "linux" || bd.GOARCH != "amd64" ||
		bd.CGOEnabled != "0" || bd.GOAMD64 == "" || bd.GoVersion == "" || bd.GOFLAGS != "" || bd.GOWORK != "off" ||
		!bd.Trimpath || bd.Buildvcs || len(bd.LDFlags) == 0 {
		return errors.New("manifest build settings violate frozen rules")
	}
	for _, lf := range bd.LDFlags {
		if lf == "" {
			return errors.New("manifest ldflags contains an empty entry")
		}
	}
	base, err := parseBaseImage(m.BaseImage.Reference, m.BaseImage.Platform)
	if err != nil || base != m.BaseImage || m.BaseImage.Platform != "linux/amd64" {
		return errors.New("manifest base_image is invalid")
	}
	if m.Output == nil {
		return errors.New("final manifest must contain output")
	}
	out := m.Output
	if out.Binary == "" || strings.ContainsAny(out.Binary, "/\\") || !printable(out.Binary) ||
		!isSHA(out.SHA256) || out.Size <= 0 {
		return errors.New("final manifest output is incomplete")
	}
	if !validBinaryFile(out.Binary) {
		return errors.New("final manifest output binary name is invalid")
	}
	if _, err := time.Parse(time.RFC3339, out.BuiltAt); err != nil {
		return errors.New("final manifest built_at is not RFC3339")
	}
	return nil
}

func parseBaseImage(ref, platform string) (BaseImageInfo, error) {
	if ref == "" || !printable(ref) || strings.ContainsAny(ref, " \t") || strings.Count(ref, "@") != 1 {
		return BaseImageInfo{}, errors.New("base image reference must be <name>@sha256:<digest>")
	}
	name, digest, _ := strings.Cut(ref, "@")
	if !validImageRepository(name) || !isDigest(digest) {
		return BaseImageInfo{}, errors.New("base image reference must be <name>@sha256:<64 lowercase hex>")
	}
	if platform == "" || !printable(platform) || strings.Count(platform, "/") != 1 {
		return BaseImageInfo{}, fmt.Errorf("invalid base image platform %q", platform)
	}
	parts := strings.SplitN(platform, "/", 2)
	if parts[0] == "" || parts[1] == "" {
		return BaseImageInfo{}, fmt.Errorf("invalid base image platform %q", platform)
	}
	return BaseImageInfo{Reference: ref, Digest: digest, Platform: platform}, nil
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func verifyAssets(manifestPath, manifestSHAArg, binaryPath, imageIdentityPath string) (verifiedAssets, error) {
	if manifestPath == "" {
		return verifiedAssets{}, errors.New("-manifest is required")
	}
	if binaryPath == "" {
		return verifiedAssets{}, errors.New("-binary is required")
	}
	if imageIdentityPath == "" {
		return verifiedAssets{}, errors.New("-image-identity is required")
	}
	m, sum, err := readAssetManifest(manifestPath, manifestSHAArg)
	if err != nil {
		return verifiedAssets{}, err
	}
	binSum, binSize, err := hashFile(binaryPath)
	if err != nil {
		return verifiedAssets{}, fmt.Errorf("read binary %s: %w", binaryPath, err)
	}
	if binSum != m.Output.SHA256 || binSize != m.Output.Size {
		return verifiedAssets{}, errors.New("binary does not match manifest output")
	}
	if filepath.Base(binaryPath) != m.Output.Binary {
		return verifiedAssets{}, errors.New("binary name does not match manifest output")
	}
	rec, err := readImageIdentity(imageIdentityPath)
	if err != nil {
		return verifiedAssets{}, err
	}
	if err := validateImageRecord(rec, m, sum); err != nil {
		return verifiedAssets{}, fmt.Errorf("image identity: %w", err)
	}
	return verifiedAssets{
		manifest:      m,
		manifestSHA:   sum,
		binarySHA:     binSum,
		binarySize:    binSize,
		imageIdentity: rec,
	}, nil
}
