// Command imageidentity binds build-input-manifest-v2 to the published OCI image identity.
// Stdlib-only; run via: go run ./scripts/imageidentity/main.go <command> [flags]
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	manifestVersion         = "build-input-manifest-v2"
	legacyManifestVersionV1 = "build-input-manifest-v1"
	manifestFile            = "build-manifest.json"
	recordVersion           = "image-identity-record-v2"
	legacyRecordVersionV1   = "image-identity-record-v1"
	recordFile              = "image-identity.json"
	sumsFile                = "SHA256SUMS"
	topSource               = "https://github.com/cloudflare/cloudflared"
	imageTitle              = "cloudflared-cache"
)

var fixedExclusions = []string{".git", "dist"}
var projectVersionRe = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
var imageRepoPartRe = regexp.MustCompile(`^[a-z0-9]+(?:(?:__|[._]|-+)[a-z0-9]+)*$`)
var repoRe = regexp.MustCompile(`^[A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)*$`)
var dockerTagRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
var allowedMediaTypes = map[string]bool{
	"application/vnd.oci.image.manifest.v1+json":           true,
	"application/vnd.docker.distribution.manifest.v2+json": true,
}

// Manifest mirrors build-input-manifest-v2 exactly. Field names and JSON tags
// must stay aligned with scripts/buildmanifest/main.go.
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

var manifestJSONKeys = collectJSONKeys(Manifest{})
var recordJSONKeys = collectJSONKeys(ImageIdentityRecord{})

type cliError struct{ err error }

func require(cond bool, format string, args ...any) {
	if !cond {
		panic(cliError{fmt.Errorf(format, args...)})
	}
}
func must(err error) {
	if err != nil {
		panic(cliError{err})
	}
}
func guard(fn func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(cliError); ok {
				err = e.err
				return
			}
			panic(r)
		}
	}()
	fn()
	return nil
}
func val[T any](v T, err error) T { must(err); return v }
func main() {
	if err := runCLI(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "imageidentity:", err)
		os.Exit(1)
	}
}
func runCLI(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: imageidentity <build-env|expected-labels|verify-image|verify-binary|verify-raw-manifest|record|verify-record|verify-bundle> [flags]")
		return errors.New("missing command")
	}
	switch args[0] {
	case "build-env":
		return guard(func() { cmdBuildEnv(args[1:], stdout, stderr) })
	case "expected-labels":
		return guard(func() { cmdExpectedLabels(args[1:], stdout, stderr) })
	case "verify-image":
		return guard(func() { cmdVerifyImage(args[1:], stderr) })
	case "verify-binary":
		return guard(func() { cmdVerifyBinary(args[1:], stderr) })
	case "verify-descriptor":
		return fmt.Errorf("verify-descriptor was replaced by verify-raw-manifest")
	case "verify-raw-manifest":
		return guard(func() { cmdVerifyRawManifest(args[1:], stdout, stderr) })
	case "record":
		return guard(func() { cmdRecord(args[1:], stderr) })
	case "verify-record":
		return guard(func() { cmdVerifyRecord(args[1:], stderr) })
	case "verify-bundle":
		return guard(func() { cmdVerifyBundle(args[1:], stderr) })
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

type common struct{ manifest, manifestSHA, source string }

func addCommon(fs *flag.FlagSet, c *common) {
	fs.StringVar(&c.manifest, "manifest", "", "final build-manifest.json path")
	fs.StringVar(&c.manifestSHA, "manifest-sha256", "", "SHA-256 of final build-manifest.json bytes")
	fs.StringVar(&c.source, "source", "", "project source URL")
}
func addManifest(fs *flag.FlagSet, c *common) {
	fs.StringVar(&c.manifest, "manifest", "", "final build-manifest.json path")
	fs.StringVar(&c.manifestSHA, "manifest-sha256", "", "SHA-256 of final build-manifest.json bytes")
}
func parse(fs *flag.FlagSet, args []string, stderr io.Writer) {
	fs.SetOutput(stderr)
	must(fs.Parse(args))
	require(fs.NArg() == 0, "unexpected arguments: %v", fs.Args())
}
func loadManifest(c common) (Manifest, string) {
	require(c.manifest != "", "-manifest is required")
	m, sum := readManifest(c.manifest)
	require(isSHA(c.manifestSHA), "-manifest-sha256 must be 64 lowercase hex")
	require(sum == c.manifestSHA, "manifest SHA-256 mismatch: got %s want %s", sum, c.manifestSHA)
	return m, sum
}
func readManifest(path string) (Manifest, string) {
	data := val(os.ReadFile(path))
	checkNoDuplicateJSONKeys(data)
	checkJSONKeysData(data, manifestJSONKeys)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var m Manifest
	must(dec.Decode(&m))
	require(dec.Decode(&struct{}{}) == io.EOF, "manifest has trailing data")
	validateManifest(m)
	sum := sha256.Sum256(data)
	return m, hex.EncodeToString(sum[:])
}
func validateManifest(m Manifest) {
	require(m.ManifestVersion != legacyManifestVersionV1 && m.ManifestVersion == manifestVersion && m.ManifestState == "final", "manifest version or state mismatch")
	_, err := time.Parse(time.RFC3339, m.GeneratedAt)
	require(err == nil, "generated_at is not RFC3339")
	require(m.RunID != "" && m.BuildID != "" && printable(m.RunID) && printable(m.BuildID), "manifest run identity is invalid")
	require(validProjectVersion(m.Project.Version) && m.Project.Repository != "" && validRepo(m.Project.Repository) && isCommit(m.Project.Commit) && m.Project.WorktreeClean && isSHA(m.Project.WorktreeStatusSHA256), "manifest project identity is invalid")
	require(validateTag(m.Upstream.Tag) && isCommit(m.Upstream.Commit) && m.Upstream.AssembledHead == m.Upstream.Commit && isSHA(m.Upstream.LockSHA256), "manifest upstream identity is invalid")
	require(len(m.Patches.Files) > 0 && isSHA(m.Patches.SeriesSHA256) && isSHA(m.Patches.SeriesFileSHA256), "manifest patches are incomplete")
	seen := map[string]bool{}
	for _, pf := range m.Patches.Files {
		require(isValidSeriesName(pf.Name) && isSHA(pf.SHA256) && pf.Size > 0 && !seen[pf.Name], "invalid patch entry %q", pf.Name)
		seen[pf.Name] = true
	}
	in := m.Inputs
	require(isCleanRel(in.BuildDir) && isSHA(in.AssembledDiffSHA256) && isSHA(in.CacheTreeSHA256) &&
		in.CacheFileCount > 0 && isSHA(in.BuildTreeSHA256) && reflect.DeepEqual(in.BuildTreeExclusions, fixedExclusions),
		"manifest inputs are invalid")
	tc, bd := m.Toolchain, m.Build
	require(tc.GoVersionOutput != "" && tc.GOVERSION != "" && tc.GOOS != "" && tc.GOARCH != "" &&
		tc.CGOEnabled != "" && tc.GOTOOLCHAIN == "local", "manifest toolchain is invalid")
	require(bd.Target == "./cmd/cloudflared" && bd.GOOS == "linux" && bd.GOARCH == "amd64" &&
		bd.CGOEnabled == "0" && bd.GOAMD64 != "" && bd.GoVersion != "" && bd.GOFLAGS == "" && bd.GOWORK == "off" &&
		bd.Trimpath && !bd.Buildvcs && len(bd.LDFlags) > 0, "manifest build settings violate frozen rules")
	for _, lf := range bd.LDFlags {
		require(lf != "", "manifest ldflags contains an empty entry")
	}
	base := parseBaseImage(m.BaseImage.Reference, m.BaseImage.Platform)
	require(base == m.BaseImage && m.BaseImage.Platform == "linux/amd64", "manifest base_image is invalid")
	require(m.Output != nil, "final manifest must contain output")
	out := m.Output
	require(out != nil && out.Binary != "" && !strings.ContainsAny(out.Binary, "/\\") && printable(out.Binary) &&
		isSHA(out.SHA256) && out.Size > 0, "final manifest output is incomplete")
	_, err = time.Parse(time.RFC3339, out.BuiltAt)
	require(err == nil, "final manifest built_at is not RFC3339")
}
func parseBaseImage(ref, platform string) BaseImageInfo {
	require(ref != "" && printable(ref) && !strings.ContainsAny(ref, " \t") && strings.Count(ref, "@") == 1, "base image reference must be <name>@sha256:<digest>")
	name, digest, _ := strings.Cut(ref, "@")
	require(validRepo(name) && isDigest(digest), "base image reference must be <name>@sha256:<64 hex>")
	require(platform != "" && printable(platform) && strings.Count(platform, "/") == 1, "invalid base image platform %q", platform)
	parts := strings.SplitN(platform, "/", 2)
	require(parts[0] != "" && parts[1] != "", "invalid base image platform %q", platform)
	return BaseImageInfo{Reference: ref, Digest: digest, Platform: platform}
}
func expectedLabels(m Manifest, source, manifestSHA string) map[string]string {
	require(validSource(source), "invalid source URL %q", source)
	require(isSHA(manifestSHA), "manifest sha256 must be 64 lowercase hex")
	out := m.Output
	require(out != nil, "manifest output is required before deriving labels")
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
		"io.cloudflared-cache.binary.sha256":         out.SHA256,
		"io.cloudflared-cache.build.manifest.sha256": manifestSHA,
	}
}
func cmdBuildEnv(args []string, stdout, stderr io.Writer) {
	var c common
	fs := flag.NewFlagSet("build-env", flag.ContinueOnError)
	addCommon(fs, &c)
	parse(fs, args, stderr)
	m, sum := loadManifest(c)
	require(validSource(c.source), "invalid -source URL")
	lines := [][2]string{
		{"CLOUDFLARED_IMAGE", m.BaseImage.Reference},
		{"UPSTREAM_TAG", m.Upstream.Tag},
		{"UPSTREAM_SHA", m.Upstream.Commit},
		{"PROJECT_SHA", m.Project.Commit},
		{"PROJECT_VERSION", m.Project.Version},
		{"PROJECT_SOURCE", c.source},
		{"VERSION", m.Upstream.Tag},
		{"BINARY_NAME", m.Output.Binary},
		{"BUILD_MANIFEST_SHA256", sum},
		{"BINARY_SHA256", m.Output.SHA256},
	}
	for _, kv := range lines {
		require(validEnvValue(kv[1]), "unsafe build-env value for %s", kv[0])
		fmt.Fprintf(stdout, "%s=%s\n", kv[0], kv[1])
	}
}
func cmdExpectedLabels(args []string, stdout, stderr io.Writer) {
	var c common
	fs := flag.NewFlagSet("expected-labels", flag.ContinueOnError)
	addCommon(fs, &c)
	parse(fs, args, stderr)
	m, sum := loadManifest(c)
	require(validSource(c.source), "invalid -source URL")
	data := val(json.MarshalIndent(expectedLabels(m, c.source, sum), "", "  "))
	fmt.Fprintf(stdout, "%s\n", data)
}
func cmdVerifyImage(args []string, stderr io.Writer) {
	var c common
	var labelsPath, configDigest, imageReference string
	fs := flag.NewFlagSet("verify-image", flag.ContinueOnError)
	addCommon(fs, &c)
	fs.StringVar(&labelsPath, "labels", "", "actual image labels JSON file")
	fs.StringVar(&configDigest, "config-digest", "", "OCI image config digest (sha256:<64 hex>)")
	fs.StringVar(&imageReference, "image-reference", "", "actual image reference to bind to project repository")
	parse(fs, args, stderr)
	m, sum := loadManifest(c)
	require(validSource(c.source), "invalid -source URL")
	require(labelsPath != "", "-labels is required")
	require(isDigest(configDigest), "invalid -config-digest %q", configDigest)
	repo, refOK := imageReferenceRepository(imageReference)
	require(refOK, "invalid -image-reference %q", imageReference)
	expected, expectedOK := expectedProjectImageRepository(m.Project.Repository)
	require(expectedOK && repo == expected, "image reference repository does not match project repository")
	verifyLabels(readLabels(labelsPath), expectedLabels(m, c.source, sum))
}
func imageReferenceRepository(ref string) (string, bool) {
	if strings.Count(ref, "@") == 1 {
		repo, dig, _ := strings.Cut(ref, "@")
		return repo, validRepo(repo) && isDigest(dig)
	}
	if strings.Contains(ref, "@") || !validTagRef(ref) {
		return "", false
	}
	return ref[:strings.LastIndex(ref, ":")], true
}
func readLabels(path string) map[string]string {
	data := val(os.ReadFile(path))
	checkNoDuplicateJSONKeys(data)
	dec := json.NewDecoder(bytes.NewReader(data))
	var labels map[string]string
	must(dec.Decode(&labels))
	require(dec.Decode(&struct{}{}) == io.EOF, "labels JSON has trailing data")
	require(labels != nil, "labels JSON is null or empty")
	return labels
}
func verifyLabels(actual, expected map[string]string) {
	keys := make([]string, 0, len(expected))
	for k := range expected {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v, ok := actual[k]
		require(ok, "required label missing: %s", k)
		require(v != "" && v != "unknown" && v == expected[k], "label %s mismatch: got %q want %q", k, v, expected[k])
	}
}
func cmdVerifyBinary(args []string, stderr io.Writer) {
	var c common
	var binary, expectedName string
	fs := flag.NewFlagSet("verify-binary", flag.ContinueOnError)
	addManifest(fs, &c)
	fs.StringVar(&binary, "binary", "", "binary file to verify")
	fs.StringVar(&expectedName, "expected-name", "", "optional expected basename")
	parse(fs, args, stderr)
	m, _ := loadManifest(c)
	require(binary != "", "-binary is required")
	verifyBinary(m, binary, expectedName)
}
func verifyBinary(m Manifest, path, expectedName string) {
	out := m.Output
	require(out != nil, "manifest output is missing")
	sum, size := hashFile(path)
	require(size == out.Size && sum == out.SHA256, "binary does not match manifest output")
	if expectedName != "" {
		require(expectedName == out.Binary && filepath.Base(path) == expectedName, "binary name does not match manifest output")
	}
}
func cmdVerifyRawManifest(args []string, stdout, stderr io.Writer) {
	var rawPath, tag, expectedDigest string
	var expectedSize int64
	fs := flag.NewFlagSet("verify-raw-manifest", flag.ContinueOnError)
	fs.StringVar(&rawPath, "raw-manifest", "", "raw registry manifest file")
	fs.StringVar(&tag, "tag", "", "registry tag reference")
	fs.StringVar(&expectedDigest, "expected-digest", "", "expected registry manifest digest")
	fs.Int64Var(&expectedSize, "expected-size", 0, "expected registry manifest size in bytes")
	parse(fs, args, stderr)
	require(rawPath != "" && tag != "" && isDigest(expectedDigest) && expectedSize > 0, "raw-manifest, tag, expected-digest and expected-size are required")
	require(validTagRef(tag), "invalid tag reference %q", tag)
	data := val(os.ReadFile(rawPath))
	checkNoDuplicateJSONKeys(data)
	var top map[string]json.RawMessage
	must(json.Unmarshal(data, &top))
	for k := range top {
		require(!(strings.EqualFold(k, "mediaType") && k != "mediaType"), "non-canonical JSON field %q", k)
	}
	rawMT, ok := top["mediaType"]
	require(ok, "raw manifest missing mediaType")
	var mt string
	must(json.Unmarshal(rawMT, &mt))
	require(allowedMediaTypes[mt], "unsupported OCI media type %q", mt)
	sum := sha256.Sum256(data)
	gotDigest := "sha256:" + hex.EncodeToString(sum[:])
	require(gotDigest == expectedDigest, "raw manifest digest mismatch: got %s want %s", gotDigest, expectedDigest)
	require(int64(len(data)) == expectedSize, "raw manifest size mismatch: got %d want %d", len(data), expectedSize)
	fmt.Fprintln(stdout, mt)
}

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }
func cmdRecord(args []string, stderr io.Writer) {
	var c common
	var cfgDigest, imgDigest, imgRef, mediaType, out string
	var tags stringList
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	addCommon(fs, &c)
	fs.StringVar(&cfgDigest, "config-digest", "", "OCI image config digest")
	fs.StringVar(&imgDigest, "image-digest", "", "registry image manifest/index digest")
	fs.StringVar(&imgRef, "image-reference", "", "immutable repo@sha256:<digest> reference")
	fs.Var(&tags, "tag", "registry tag pushed to this digest (repeatable)")
	fs.StringVar(&mediaType, "media-type", "", "registry media type")
	fs.StringVar(&out, "out", "", "output image-identity.json path")
	parse(fs, args, stderr)
	m, sum := loadManifest(c)
	require(validSource(c.source), "invalid -source URL")
	require(out != "", "-out is required")
	require(len(tags) > 0, "at least one -tag is required")
	orderedTags := append([]string(nil), tags...)
	sort.Strings(orderedTags)
	rec := ImageIdentityRecord{
		RecordVersion: recordVersion,
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		RunID:         m.RunID,
		BuildID:       m.BuildID,
		Manifest:      RecordManifest{File: manifestFile, Version: m.ManifestVersion, SHA256: sum},
		Project:       RecordProject{Version: m.Project.Version, Repository: m.Project.Repository, Commit: m.Project.Commit, Source: c.source},
		Upstream:      RecordUpstream{Tag: m.Upstream.Tag, Commit: m.Upstream.Commit},
		BaseImage:     RecordBase{Reference: m.BaseImage.Reference, Digest: m.BaseImage.Digest, Platform: m.BaseImage.Platform},
		Binary:        RecordBinary{File: m.Output.Binary, SHA256: m.Output.SHA256, Size: m.Output.Size},
		Image: RecordImage{Platform: m.BaseImage.Platform, Tags: orderedTags, Digest: imgDigest,
			Reference: imgRef, ConfigDigest: cfgDigest, MediaType: mediaType,
			Labels: expectedLabels(m, c.source, sum)},
	}
	validateRecord(rec, m, sum)
	writeJSONAtomic(out, rec)
}
func loadRecord(path string) ImageIdentityRecord {
	require(path != "", "-record is required")
	data := val(os.ReadFile(path))
	checkNoDuplicateJSONKeys(data)
	checkJSONKeysData(data, recordJSONKeys)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var rec ImageIdentityRecord
	must(dec.Decode(&rec))
	require(dec.Decode(&struct{}{}) == io.EOF, "record has trailing data")
	return rec
}
func validateRecord(rec ImageIdentityRecord, m Manifest, manifestSHA string) {
	require(rec.RecordVersion != legacyRecordVersionV1, "legacy %s is not accepted for new builds", legacyRecordVersionV1)
	require(rec.RecordVersion == recordVersion, "record version mismatch")
	_, err := time.Parse(time.RFC3339, rec.GeneratedAt)
	require(err == nil, "record generated_at is not RFC3339")
	require(rec.RunID == m.RunID && rec.BuildID == m.BuildID, "record run/build identity mismatch")
	require(rec.Manifest.File == manifestFile && rec.Manifest.Version == manifestVersion && isSHA(rec.Manifest.SHA256) &&
		rec.Manifest.SHA256 == manifestSHA, "record manifest binding mismatch")
	require(validProjectVersion(rec.Project.Version) && rec.Project.Version == m.Project.Version && validSource(rec.Project.Source) &&
		rec.Project.Repository == m.Project.Repository && rec.Project.Commit == m.Project.Commit, "record project mismatch")
	require(rec.Upstream.Tag == m.Upstream.Tag && rec.Upstream.Commit == m.Upstream.Commit, "record upstream mismatch")
	require(rec.BaseImage == (RecordBase{Reference: m.BaseImage.Reference, Digest: m.BaseImage.Digest, Platform: m.BaseImage.Platform}),
		"record base_image mismatch")
	require(rec.Binary.File == m.Output.Binary && rec.Binary.SHA256 == m.Output.SHA256 && rec.Binary.Size == m.Output.Size,
		"record binary mismatch")
	img := rec.Image
	require(img.Platform == "linux/amd64" && isDigest(img.Digest) && isDigest(img.ConfigDigest), "record image digest/platform invalid")
	require(allowedMediaTypes[img.MediaType], "record image media_type invalid")
	require(validImageReference(img.Reference), "record image reference invalid")
	repo, refDigest, _ := strings.Cut(img.Reference, "@")
	require(refDigest == img.Digest, "record image reference digest mismatch")
	expectedRepo, expectedOK := expectedProjectImageRepository(m.Project.Repository)
	require(expectedOK && repo == expectedRepo, "record image repository does not match project repository")
	require(len(img.Tags) > 0, "record image tags missing")
	require(sort.StringsAreSorted(img.Tags), "record image tags must be sorted")
	seen := map[string]bool{}
	for _, tag := range img.Tags {
		require(validTagRef(tag) && !seen[tag], "record image tag invalid or duplicate %q", tag)
		seen[tag] = true
		tRepo, _, _ := strings.Cut(tag, ":")
		require(tRepo == repo, "record image tag repo mismatch: %q", tag)
	}
	expected := expectedLabels(m, rec.Project.Source, manifestSHA)
	require(reflect.DeepEqual(img.Labels, expected), "record image labels mismatch")
}
func cmdVerifyRecord(args []string, stderr io.Writer) {
	var c common
	var recordPath, binary string
	fs := flag.NewFlagSet("verify-record", flag.ContinueOnError)
	addManifest(fs, &c)
	fs.StringVar(&recordPath, "record", "", "image-identity.json path")
	fs.StringVar(&binary, "binary", "", "collected binary path")
	parse(fs, args, stderr)
	m, sum := loadManifest(c)
	require(binary != "", "-binary is required")
	rec := loadRecord(recordPath)
	validateRecord(rec, m, sum)
	verifyBinary(m, binary, m.Output.Binary)
}
func cmdVerifyBundle(args []string, stderr io.Writer) {
	var c common
	var recordPath, binary, sums string
	fs := flag.NewFlagSet("verify-bundle", flag.ContinueOnError)
	addManifest(fs, &c)
	fs.StringVar(&recordPath, "record", "", "image-identity.json path")
	fs.StringVar(&binary, "binary", "", "binary path")
	fs.StringVar(&sums, "sums", "", "SHA256SUMS path")
	parse(fs, args, stderr)
	m, sum := loadManifest(c)
	require(recordPath != "" && binary != "" && sums != "", "-record, -binary and -sums are required")
	require(filepath.Base(c.manifest) == manifestFile && filepath.Base(recordPath) == recordFile &&
		filepath.Base(sums) == sumsFile && filepath.Base(binary) == m.Output.Binary, "bundle file names do not match contract")
	rec := loadRecord(recordPath)
	validateRecord(rec, m, sum)
	verifyBinary(m, binary, m.Output.Binary)
	verifySums(sums, map[string]string{manifestFile: c.manifest, recordFile: recordPath, m.Output.Binary: binary})
}
func verifySums(path string, files map[string]string) {
	data := val(os.ReadFile(path))
	text := strings.TrimSuffix(string(data), "\n")
	require(text != "" && !strings.Contains(text, "\r"), "SHA256SUMS is empty or has CR")
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		require(len(line) > 66 && isSHA(line[:64]), "invalid SHA256SUMS line: %q", line)
		sep := line[64:66]
		require(sep == "  " || sep == " *", "invalid SHA256SUMS separator: %q", line)
		name := line[66:]
		want, ok := files[name]
		require(ok && !seen[name], "unexpected or duplicate SHA256SUMS entry: %q", name)
		seen[name] = true
		h, _ := hashFile(want)
		require(line[:64] == h, "SHA256SUMS mismatch for %s", name)
	}
	require(len(seen) == len(files), "SHA256SUMS is missing required entries")
}
func checkNoDuplicateJSONKeys(data []byte) {
	dec := json.NewDecoder(bytes.NewReader(data))
	scanJSONValue(dec)
	_, err := dec.Token()
	require(err == io.EOF, "JSON has trailing data")
}
func scanJSONValue(dec *json.Decoder) {
	tok, err := dec.Token()
	must(err)
	d, ok := tok.(json.Delim)
	if !ok {
		return
	}
	switch d {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			kt, err := dec.Token()
			must(err)
			k, ok := kt.(string)
			require(ok, "invalid JSON object key")
			require(!seen[k], "duplicate JSON key %q", k)
			seen[k] = true
			scanJSONValue(dec)
		}
		_, err := dec.Token()
		must(err)
	case '[':
		for dec.More() {
			scanJSONValue(dec)
		}
		_, err := dec.Token()
		must(err)
	default:
		require(false, "unexpected JSON delimiter %q", d)
	}
}
func checkJSONKeysData(data []byte, allowed map[string]bool) {
	var v any
	must(json.Unmarshal(data, &v))
	checkJSONKeys(v, allowed)
}
func checkJSONKeys(v any, allowed map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			require(allowed[k], "non-canonical or unknown JSON field %q", k)
			if k == "labels" && allowed["labels"] {
				continue
			}
			checkJSONKeys(child, allowed)
		}
	case []any:
		for _, child := range x {
			checkJSONKeys(child, allowed)
		}
	}
}
func collectJSONKeys(v any) map[string]bool {
	set := map[string]bool{}
	var walk func(reflect.Type)
	walk = func(t reflect.Type) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if tag := strings.Split(f.Tag.Get("json"), ",")[0]; tag != "" && tag != "-" {
				set[tag] = true
				walk(f.Type)
			}
		}
	}
	walk(reflect.TypeOf(v))
	return set
}
func hashFile(path string) (string, int64) {
	f := val(os.Open(path))
	defer f.Close()
	h := sha256.New()
	n := val(io.Copy(h, f))
	return hex.EncodeToString(h.Sum(nil)), n
}
func writeJSONAtomic(path string, v any) {
	data := append(val(json.MarshalIndent(v, "", "  ")), '\n')
	dir := filepath.Dir(path)
	must(os.MkdirAll(dir, 0o755))
	f := val(os.CreateTemp(dir, ".imageidentity-*.tmp"))
	tmp := f.Name()
	defer os.Remove(tmp)
	_, err := f.Write(data)
	must(err)
	must(f.Sync())
	must(f.Close())
	must(os.Chmod(tmp, 0o644))
	must(os.Rename(tmp, path))
}
func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
func isSHA(s string) bool               { return len(s) == 64 && isLowerHex(s) }
func isCommit(s string) bool            { return (len(s) == 40 || len(s) == 64) && isLowerHex(s) }
func validProjectVersion(s string) bool { return len(s) <= 64 && projectVersionRe.MatchString(s) }
func isDigest(s string) bool {
	return strings.HasPrefix(s, "sha256:") && isSHA(strings.TrimPrefix(s, "sha256:"))
}
func printable(s string) bool {
	if s == "" || len(s) > 512 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}
func validEnvValue(s string) bool {
	return s != "" && !strings.ContainsAny(s, "\r\n\x00") && printable(s)
}
func validateTag(s string) bool {
	if s == "" || len(s) > 64 || !isAlnum(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !isAlnum(c) && c != '.' && c != '_' && c != '+' && c != '-' {
			return false
		}
	}
	return true
}
func isAlnum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
func isValidSeriesName(s string) bool {
	return s != "" && len(s) <= 128 && strings.HasSuffix(s, ".patch") && !strings.HasPrefix(s, "-") &&
		!strings.Contains(s, "..") && !strings.ContainsAny(s, "/\\*?[]{}") && printable(s)
}
func isCleanRel(p string) bool {
	if p == "" || filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return false
	}
	clean := filepath.ToSlash(filepath.Clean(p))
	return clean == p && clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
}
func validSource(s string) bool {
	if len(s) > 512 || !printable(s) || strings.ContainsAny(s, " \t") {
		return false
	}
	if strings.HasPrefix(s, "https://") {
		return len(s) > len("https://")
	}
	if strings.HasPrefix(s, "http://") {
		return len(s) > len("http://")
	}
	return false
}
func validRepo(s string) bool {
	return len(s) <= 256 && !strings.Contains(s, "..") && repoRe.MatchString(s)
}
func expectedProjectImageRepository(projectRepo string) (string, bool) {
	parts := strings.Split(projectRepo, "/")
	return "ghcr.io/" + strings.ToLower(projectRepo), validRepo(projectRepo) && len(parts) == 2 && imageRepoPartRe.MatchString(strings.ToLower(parts[0])) && imageRepoPartRe.MatchString(strings.ToLower(parts[1]))
}
func validDockerTag(t string) bool { return dockerTagRe.MatchString(t) }
func validTagRef(tag string) bool {
	if len(tag) < 3 || len(tag) > 512 || !printable(tag) || strings.ContainsAny(tag, " \t@") {
		return false
	}
	idx := strings.LastIndex(tag, ":")
	if idx <= 0 || idx == len(tag)-1 {
		return false
	}
	return validRepo(tag[:idx]) && validDockerTag(tag[idx+1:])
}
func validImageReference(ref string) bool {
	if strings.Count(ref, "@") != 1 {
		return false
	}
	repo, dig, _ := strings.Cut(ref, "@")
	return validRepo(repo) && isDigest(dig)
}
