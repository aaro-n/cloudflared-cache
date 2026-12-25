package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-containerregistry/pkg/v1/remote"
)

type fakeOCIManifest struct {
	mediaType string
	body      []byte
}

type fakeOCIServer struct {
	t         *testing.T
	server    *httptest.Server
	host      string
	mu        sync.Mutex
	requests  []string
	manifests map[string]fakeOCIManifest
	blobs     map[string][]byte
	failCode  int
}

func newFakeOCIServer(t *testing.T) *fakeOCIServer {
	t.Helper()
	f := &fakeOCIServer{
		t:         t,
		manifests: map[string]fakeOCIManifest{},
		blobs:     map[string][]byte{},
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	f.host = strings.TrimPrefix(f.server.URL, "http://")
	return f
}

func (f *fakeOCIServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.URL.Path)
	failCode := f.failCode
	f.mu.Unlock()
	if r.URL.Path == "/v2/" {
		w.WriteHeader(http.StatusOK)
		return
	}
	if failCode != 0 {
		w.WriteHeader(failCode)
		_, _ = w.Write([]byte(http.StatusText(failCode)))
		return
	}
	const prefix = "/v2/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.NotFound(w, r)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	if idx := strings.Index(rest, "/manifests/"); idx >= 0 {
		ref := rest[idx+len("/manifests/"):]
		repo := rest[:idx]
		key := repo + ":" + ref
		f.mu.Lock()
		manifest, ok := f.manifests[key]
		if !ok {
			manifest, ok = f.manifests[ref]
		}
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", manifest.mediaType)
		w.Header().Set("Docker-Content-Digest", "sha256:"+sha256Hex(manifest.body))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(manifest.body)
		return
	}
	if idx := strings.Index(rest, "/blobs/"); idx >= 0 {
		digest := rest[idx+len("/blobs/"):]
		f.mu.Lock()
		data, ok := f.blobs[digest]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}
	http.NotFound(w, r)
}

func (f *fakeOCIServer) putManifest(key, mediaType string, body []byte) string {
	key = strings.TrimPrefix(key, f.host+"/")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.manifests[key] = fakeOCIManifest{mediaType: mediaType, body: body}
	return "sha256:" + sha256Hex(body)
}

func (f *fakeOCIServer) putBlob(data []byte) string {
	digest := "sha256:" + sha256Hex(data)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blobs[digest] = data
	return digest
}

func (f *fakeOCIServer) snapshotRequests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

func (f *fakeOCIServer) setFailCode(code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failCode = code
}

func testLabels(tag, revision string, omitTag, omitRevision bool) map[string]string {
	labels := map[string]string{}
	if !omitTag {
		labels[upstreamTagLabel] = tag
	}
	if !omitRevision {
		labels[upstreamRevisionLabel] = revision
	}
	return labels
}

func testImageConfig(labels map[string]string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"architecture": "amd64",
		"os":           "linux",
		"config":       map[string]any{"Labels": labels},
	})
	return raw
}

type testImageFixture struct {
	manifest       []byte
	manifestType   string
	configDigest   string
	layerDigest    string
	configRaw      []byte
	manifestDigest string
}

func buildTestImageManifest(mediaType, configMediaType string, configRaw, layerData []byte) testImageFixture {
	configDigest := "sha256:" + sha256Hex(configRaw)
	layerDigest := "sha256:" + sha256Hex(layerData)
	manifest, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     mediaType,
		"config": map[string]any{
			"mediaType": configMediaType,
			"size":      len(configRaw),
			"digest":    configDigest,
		},
		"layers": []any{map[string]any{
			"mediaType": "application/vnd.oci.image.layer.v1.tar+gzip",
			"size":      len(layerData),
			"digest":    layerDigest,
		}},
	})
	return testImageFixture{
		manifest:       manifest,
		manifestType:   mediaType,
		configDigest:   configDigest,
		layerDigest:    layerDigest,
		configRaw:      configRaw,
		manifestDigest: "sha256:" + sha256Hex(manifest),
	}
}

func publishTestImage(t *testing.T, f *fakeOCIServer, repo, tag string, fixture testImageFixture) string {
	t.Helper()
	f.putManifest(repo+":"+tag, fixture.manifestType, fixture.manifest)
	f.putBlob(fixture.configRaw)
	return fixture.manifestDigest
}

func assertNoLayerRequests(t *testing.T, f *fakeOCIServer, layerDigests ...string) {
	t.Helper()
	for _, request := range f.snapshotRequests() {
		for _, layerDigest := range layerDigests {
			if strings.Contains(request, "/blobs/"+layerDigest) {
				t.Fatalf("unexpected layer blob request: %s", request)
			}
		}
	}
}

func TestUpstreamOCIMetadataImageManifests(t *testing.T) {
	const revision = "0123456789abcdef0123456789abcdef01234567"
	cases := []struct {
		name       string
		mediaType  string
		configType string
	}{
		{"oci-manifest", ociManifestMediaType, "application/vnd.oci.image.config.v1+json"},
		{"docker-v2-manifest", dockerManifestMediaType, "application/vnd.docker.container.image.v1+json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeOCIServer(t)
			repo := f.host + "/ns/repo"
			configRaw := testImageConfig(testLabels("2026.12.2", revision, false, false))
			fixture := buildTestImageManifest(tc.mediaType, tc.configType, configRaw, []byte("layer-only-content"))
			wantDigest := publishTestImage(t, f, repo, "latest", fixture)
			client := newRemoteRegistryWithOptions(remote.WithUserAgent("test"))
			got, err := client.InspectUpstream(repo+":latest", ociPlatformLinuxAMD64)
			if err != nil {
				t.Fatalf("inspect failed: %v", err)
			}
			if got.Reference != repo+":latest" || got.ManifestDigest != wantDigest ||
				got.Platform != ociPlatformLinuxAMD64 || got.ConfigDigest != fixture.configDigest ||
				got.UpstreamTag != "2026.12.2" || got.UpstreamRevision != revision {
				t.Fatalf("metadata=%+v want digest=%s config=%s", got, wantDigest, fixture.configDigest)
			}
			requests := strings.Join(f.snapshotRequests(), "\n")
			if !strings.Contains(requests, "/manifests/latest") || !strings.Contains(requests, "/blobs/"+fixture.configDigest) {
				t.Fatalf("expected manifest+config requests, got:\n%s", requests)
			}
			assertNoLayerRequests(t, f, fixture.layerDigest)
			if strings.Count(requests, "/manifests/latest") != 1 {
				t.Fatalf("expected one latest manifest request:\n%s", requests)
			}
		})
	}
}

func TestUpstreamOCIMetadataIndexSelection(t *testing.T) {
	const revision = "0123456789abcdef0123456789abcdef01234567"
	cases := []struct {
		name       string
		indexType  string
		childType  string
		configType string
	}{
		{"oci-index", ociIndexMediaType, ociManifestMediaType, "application/vnd.oci.image.config.v1+json"},
		{"docker-manifest-list", dockerManifestListType, dockerManifestMediaType, "application/vnd.docker.container.image.v1+json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeOCIServer(t)
			repo := f.host + "/ns/repo"
			configRaw := testImageConfig(testLabels("2026.12.2", revision, false, false))
			amd64 := buildTestImageManifest(tc.childType, tc.configType, configRaw, []byte("amd64-layer"))
			armConfig := testImageConfig(testLabels("2026.12.2", strings.Repeat("e", 40), false, false))
			arm64 := buildTestImageManifest(tc.childType, tc.configType, armConfig, []byte("arm64-layer"))
			f.putManifest(repo+":"+amd64.manifestDigest, tc.childType, amd64.manifest)
			f.putManifest(repo+":"+arm64.manifestDigest, tc.childType, arm64.manifest)
			f.putBlob(amd64.configRaw)
			f.putBlob(arm64.configRaw)
			index, _ := json.Marshal(map[string]any{
				"schemaVersion": 2,
				"mediaType":     tc.indexType,
				"manifests": []any{
					map[string]any{
						"mediaType": tc.childType, "digest": amd64.manifestDigest, "size": len(amd64.manifest),
						"platform": map[string]string{"os": "linux", "architecture": "amd64"},
					},
					map[string]any{
						"mediaType": tc.childType, "digest": arm64.manifestDigest, "size": len(arm64.manifest),
						"platform": map[string]string{"os": "linux", "architecture": "arm64"},
					},
				},
			})
			indexDigest := f.putManifest(repo+":latest", tc.indexType, index)
			client := newRemoteRegistryWithOptions(remote.WithUserAgent("test"))
			got, err := client.InspectUpstream(repo+":latest", ociPlatformLinuxAMD64)
			if err != nil {
				t.Fatalf("inspect index failed: %v", err)
			}
			if got.ManifestDigest != indexDigest || got.ConfigDigest != amd64.configDigest ||
				got.UpstreamTag != "2026.12.2" || got.UpstreamRevision != revision {
				t.Fatalf("metadata=%+v want index=%s config=%s", got, indexDigest, amd64.configDigest)
			}
			requests := strings.Join(f.snapshotRequests(), "\n")
			if !strings.Contains(requests, "/manifests/latest") ||
				!strings.Contains(requests, "/manifests/"+amd64.manifestDigest) ||
				!strings.Contains(requests, "/blobs/"+amd64.configDigest) {
				t.Fatalf("expected index+selected manifest+config requests, got:\n%s", requests)
			}
			if strings.Contains(requests, "/manifests/"+arm64.manifestDigest) ||
				strings.Contains(requests, "/blobs/"+arm64.configDigest) {
				t.Fatalf("unexpected non-amd64 requests:\n%s", requests)
			}
			assertNoLayerRequests(t, f, amd64.layerDigest, arm64.layerDigest)
		})
	}
}

func TestUpstreamOCIMetadataRejectsAmbiguousOrMissingPlatform(t *testing.T) {
	f := newFakeOCIServer(t)
	repo := f.host + "/ns/repo"
	configRaw := testImageConfig(testLabels("2026.12.2", strings.Repeat("a", 40), false, false))
	child := buildTestImageManifest(ociManifestMediaType, "application/vnd.oci.image.config.v1+json", configRaw, []byte("layer"))
	childDesc := map[string]any{
		"mediaType": ociManifestMediaType, "digest": child.manifestDigest, "size": len(child.manifest),
		"platform": map[string]string{"os": "linux", "architecture": "arm64"},
	}
	index, _ := json.Marshal(map[string]any{
		"schemaVersion": 2, "mediaType": ociIndexMediaType,
		"manifests": []any{childDesc},
	})
	f.putManifest(repo+":latest", ociIndexMediaType, index)
	client := newRemoteRegistryWithOptions(remote.WithUserAgent("test"))
	if _, err := client.InspectUpstream(repo+":latest", ociPlatformLinuxAMD64); err == nil {
		t.Fatal("index without linux/amd64 accepted")
	}
	dupIndex, _ := json.Marshal(map[string]any{
		"schemaVersion": 2, "mediaType": ociIndexMediaType,
		"manifests": []any{
			map[string]any{
				"mediaType": ociManifestMediaType, "digest": child.manifestDigest, "size": len(child.manifest),
				"platform": map[string]string{"os": "linux", "architecture": "amd64"},
			},
			map[string]any{
				"mediaType": ociManifestMediaType, "digest": "sha256:" + strings.Repeat("b", 64), "size": len(child.manifest),
				"platform": map[string]string{"os": "linux", "architecture": "amd64"},
			},
		},
	})
	f2 := newFakeOCIServer(t)
	repo2 := f2.host + "/ns/repo"
	f2.putManifest(repo2+":latest", ociIndexMediaType, dupIndex)
	client2 := newRemoteRegistryWithOptions(remote.WithUserAgent("test"))
	if _, err := client2.InspectUpstream(repo2+":latest", ociPlatformLinuxAMD64); err == nil {
		t.Fatal("index with duplicate linux/amd64 accepted")
	}
}

func TestUpstreamOCIMetadataFailClosed(t *testing.T) {
	const revision = "0123456789abcdef0123456789abcdef01234567"
	repoFor := func(f *fakeOCIServer) string { return f.host + "/ns/repo" }
	client := newRemoteRegistryWithOptions(remote.WithUserAgent("test"))

	t.Run("missing-latest", func(t *testing.T) {
		f := newFakeOCIServer(t)
		if _, err := client.InspectUpstream(repoFor(f)+":latest", ociPlatformLinuxAMD64); err == nil {
			t.Fatal("missing latest manifest accepted")
		}
	})
	t.Run("missing-config-blob", func(t *testing.T) {
		f := newFakeOCIServer(t)
		repo := repoFor(f)
		configRaw := testImageConfig(testLabels("2026.12.2", revision, false, false))
		fixture := buildTestImageManifest(ociManifestMediaType, "application/vnd.oci.image.config.v1+json", configRaw, []byte("layer"))
		f.putManifest(repo+":latest", fixture.manifestType, fixture.manifest)
		if _, err := client.InspectUpstream(repo+":latest", ociPlatformLinuxAMD64); err == nil {
			t.Fatal("missing config blob accepted")
		}
	})
	t.Run("config-digest-mismatch", func(t *testing.T) {
		f := newFakeOCIServer(t)
		repo := repoFor(f)
		configRaw := testImageConfig(testLabels("2026.12.2", revision, false, false))
		fixture := buildTestImageManifest(ociManifestMediaType, "application/vnd.oci.image.config.v1+json", configRaw, []byte("layer"))
		f.putManifest(repo+":latest", fixture.manifestType, fixture.manifest)
		f.mu.Lock()
		f.blobs[fixture.configDigest] = []byte("different config bytes")
		f.mu.Unlock()
		if _, err := client.InspectUpstream(repo+":latest", ociPlatformLinuxAMD64); err == nil {
			t.Fatal("config digest mismatch accepted")
		}
	})
	t.Run("config-missing-descriptor", func(t *testing.T) {
		f := newFakeOCIServer(t)
		repo := repoFor(f)
		manifest, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": ociManifestMediaType, "layers": []any{}})
		f.putManifest(repo+":latest", ociManifestMediaType, manifest)
		if _, err := client.InspectUpstream(repo+":latest", ociPlatformLinuxAMD64); err == nil {
			t.Fatal("missing config descriptor accepted")
		}
	})
	t.Run("malformed-config-json", func(t *testing.T) {
		f := newFakeOCIServer(t)
		repo := repoFor(f)
		configRaw := []byte("{not-json")
		fixture := buildTestImageManifest(ociManifestMediaType, "application/vnd.oci.image.config.v1+json", configRaw, []byte("layer"))
		publishTestImage(t, f, repo, "latest", fixture)
		if _, err := client.InspectUpstream(repo+":latest", ociPlatformLinuxAMD64); err == nil {
			t.Fatal("malformed config JSON accepted")
		}
	})
	t.Run("unsupported-media-type", func(t *testing.T) {
		f := newFakeOCIServer(t)
		repo := repoFor(f)
		f.putManifest(repo+":latest", "application/vnd.example.unsupported+json", []byte(`{"schemaVersion":2}`))
		if _, err := client.InspectUpstream(repo+":latest", ociPlatformLinuxAMD64); err == nil {
			t.Fatal("unsupported manifest media type accepted")
		}
	})
	t.Run("label-errors", func(t *testing.T) {
		cases := []struct {
			name     string
			labels   map[string]string
			wantFail bool
		}{
			{"missing-tag", testLabels("", revision, true, false), true},
			{"missing-revision", testLabels("2026.12.2", "", false, true), true},
			{"tag-prerelease", testLabels("2026.12.2-rc1", revision, false, false), true},
			{"tag-whitespace", testLabels(" 2026.12.2", revision, false, false), true},
			{"tag-newline", testLabels("2026.12.2\n", revision, false, false), true},
			{"revision-uppercase", testLabels("2026.12.2", strings.ToUpper(revision), false, false), true},
			{"revision-short", testLabels("2026.12.2", strings.Repeat("a", 39), false, false), true},
			{"revision-empty", testLabels("2026.12.2", "", false, false), true},
			{"revision-64-hex", testLabels("2026.12.2", strings.Repeat("a", 64), false, false), false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				f := newFakeOCIServer(t)
				repo := repoFor(f)
				configRaw := testImageConfig(tc.labels)
				fixture := buildTestImageManifest(ociManifestMediaType, "application/vnd.oci.image.config.v1+json", configRaw, []byte("layer"))
				publishTestImage(t, f, repo, "latest", fixture)
				_, err := client.InspectUpstream(repo+":latest", ociPlatformLinuxAMD64)
				if tc.wantFail && err == nil {
					t.Fatalf("invalid labels accepted: %+v", tc.labels)
				}
				if !tc.wantFail && err != nil {
					t.Fatalf("valid labels rejected: %v", err)
				}
			})
		}
	})
}

func TestUpstreamOCIMetadataRegistryFaults(t *testing.T) {
	for _, mode := range []string{"timeout-context", "timeout-net", "401", "403", "404", "500", "503"} {
		t.Run(mode, func(t *testing.T) {
			client := newRemoteRegistryWithOptions(remote.WithTransport(faultTransport{mode: mode}))
			_, err := client.InspectUpstream("example.invalid/ns/repo:latest", ociPlatformLinuxAMD64)
			if err == nil {
				t.Fatalf("fault mode %s accepted", mode)
			}
			if mode == "401" || mode == "403" {
				if !strings.Contains(err.Error(), "registry auth error") {
					t.Fatalf("fault mode %s error=%v", mode, err)
				}
			}
		})
	}
}

func TestUpstreamOCIMetadataCLIAndTokenRedaction(t *testing.T) {
	const revision = "0123456789abcdef0123456789abcdef01234567"
	f := newFakeOCIServer(t)
	repo := f.host + "/ns/repo"
	configRaw := testImageConfig(testLabels("2026.12.2", revision, false, false))
	fixture := buildTestImageManifest(ociManifestMediaType, "application/vnd.oci.image.config.v1+json", configRaw, []byte("layer"))
	publishTestImage(t, f, repo, "latest", fixture)
	secret := "super-secret-ghcr-token-value"
	t.Setenv("CFC_TEST_GHCR_TOKEN", secret)
	out, errOut, err := invoke(t, "inspect-upstream",
		"-reference", repo+":latest",
		"-platform", ociPlatformLinuxAMD64,
		"-username", "test-user",
		"-token-env", "CFC_TEST_GHCR_TOKEN",
	)
	if err != nil {
		t.Fatalf("inspect-upstream CLI failed: %v (%s)", err, errOut)
	}
	var meta UpstreamImageMetadata
	if err := json.Unmarshal([]byte(out), &meta); err != nil {
		t.Fatalf("parse CLI JSON %q: %v", out, err)
	}
	if meta.UpstreamTag != "2026.12.2" || meta.UpstreamRevision != revision || meta.ConfigDigest != fixture.configDigest {
		t.Fatalf("CLI metadata=%+v", meta)
	}
	if strings.Contains(out, secret) || strings.Contains(errOut, secret) {
		t.Fatalf("token leaked in CLI output")
	}
	f.setFailCode(http.StatusUnauthorized)
	_, errOut, err = invoke(t, "inspect-upstream",
		"-reference", repo+":latest",
		"-platform", ociPlatformLinuxAMD64,
		"-username", "test-user",
		"-token-env", "CFC_TEST_GHCR_TOKEN",
	)
	if err == nil {
		t.Fatal("401 CLI inspect unexpectedly succeeded")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(errOut, secret) {
		t.Fatalf("token leaked in CLI error: %v / %s", err, errOut)
	}
	if _, _, err := invoke(t, "inspect-upstream", "-reference", repo+":latest", "-username", "u", "-token-env", "CFC_MISSING_TOKEN"); err == nil {
		t.Fatal("missing token environment variable accepted")
	}
}

func TestUpstreamOCIMetadataNoLayerRequests(t *testing.T) {
	f := newFakeOCIServer(t)
	repo := f.host + "/ns/repo"
	configRaw := testImageConfig(testLabels("2026.12.2", strings.Repeat("d", 40), false, false))
	fixture := buildTestImageManifest(ociManifestMediaType, "application/vnd.oci.image.config.v1+json", configRaw, []byte("large-layer-content"))
	publishTestImage(t, f, repo, "latest", fixture)
	client := newRemoteRegistryWithOptions(remote.WithUserAgent("test"))
	if _, err := client.InspectUpstream(repo+":latest", ociPlatformLinuxAMD64); err != nil {
		t.Fatalf("inspect failed: %v", err)
	}
	requests := f.snapshotRequests()
	for _, req := range requests {
		if strings.Contains(req, "/blobs/"+fixture.layerDigest) {
			t.Fatalf("layer blob requested: %s", req)
		}
		if strings.Contains(req, "/blobs/") && !strings.Contains(req, "/blobs/"+fixture.configDigest) {
			t.Fatalf("unexpected blob requested: %s", req)
		}
	}
	if len(requests) < 2 {
		t.Fatalf("expected manifest and config requests, got %v", requests)
	}
}

func TestUpstreamOCIMetadataProjectLabelsAndLenientInspect(t *testing.T) {
	const upstreamRevision = "0123456789abcdef0123456789abcdef01234567"
	const projectRevision = "fedcba9876543210fedcba9876543210fedcba98"
	labelsWithProject := func(projectVersion string) map[string]string {
		labels := testLabels("2026.12.2", upstreamRevision, false, false)
		labels[projectVersionLabel] = projectVersion
		labels[projectRevisionLabel] = projectRevision
		return labels
	}
	inspect := func(t *testing.T, labels map[string]string, lenient bool) (UpstreamImageMetadata, error) {
		t.Helper()
		f := newFakeOCIServer(t)
		repo := f.host + "/ns/repo"
		fixture := buildTestImageManifest(ociManifestMediaType, "application/vnd.oci.image.config.v1+json", testImageConfig(labels), []byte("layer"))
		publishTestImage(t, f, repo, "latest", fixture)
		client := newRemoteRegistryWithOptions(remote.WithUserAgent("test"))
		if lenient {
			return client.InspectImageMetadata(repo+":latest", ociPlatformLinuxAMD64)
		}
		return client.InspectUpstream(repo+":latest", ociPlatformLinuxAMD64)
	}

	meta, err := inspect(t, labelsWithProject("0.1.0"), false)
	if err != nil {
		t.Fatalf("complete labels rejected: %v", err)
	}
	if !meta.Complete || meta.ProjectVersion != "0.1.0" || meta.ProjectRevision != projectRevision {
		t.Fatalf("project identity not extracted: %+v", meta)
	}

	meta, err = inspect(t, testLabels("2026.12.2", upstreamRevision, false, false), true)
	if err != nil {
		t.Fatalf("lenient inspect rejected missing project labels: %v", err)
	}
	if meta.Complete || meta.ProjectVersion != "" || meta.ProjectRevision != "" {
		t.Fatalf("missing project labels should be incomplete: %+v", meta)
	}

	meta, err = inspect(t, map[string]string{}, true)
	if err != nil {
		t.Fatalf("lenient inspect rejected missing labels: %v", err)
	}
	if meta.Complete || meta.UpstreamTag != "" || meta.ProjectRevision != "" {
		t.Fatalf("missing labels should be incomplete: %+v", meta)
	}

	if _, err := inspect(t, map[string]string{}, false); err == nil {
		t.Fatal("strict inspect accepted missing upstream labels")
	}

	malformed := testLabels("2026.12.2", upstreamRevision, false, false)
	malformed[projectVersionLabel] = "0.1.0-rc.1"
	if _, err := inspect(t, malformed, true); err == nil {
		t.Fatal("lenient inspect accepted malformed project version")
	}
	malformed = testLabels("2026.12.2", upstreamRevision, false, false)
	malformed[projectRevisionLabel] = "not-a-commit"
	if _, err := inspect(t, malformed, true); err == nil {
		t.Fatal("lenient inspect accepted malformed project revision")
	}

	f := newFakeOCIServer(t)
	repo := f.host + "/ns/repo"
	fixture := buildTestImageManifest(ociManifestMediaType, "application/vnd.oci.image.config.v1+json", testImageConfig(map[string]string{}), []byte("layer"))
	publishTestImage(t, f, repo, "latest", fixture)
	t.Setenv("CFC_TEST_GHCR_TOKEN", "test-token")
	out, errOut, err := invoke(t, "inspect-upstream",
		"-reference", repo+":latest",
		"-allow-incomplete",
		"-username", "test-user",
		"-token-env", "CFC_TEST_GHCR_TOKEN",
	)
	if err != nil {
		t.Fatalf("lenient CLI failed: %v (%s)", err, errOut)
	}
	var cliMeta UpstreamImageMetadata
	if err := json.Unmarshal([]byte(out), &cliMeta); err != nil {
		t.Fatalf("parse lenient CLI JSON: %v", err)
	}
	if cliMeta.Complete {
		t.Fatalf("lenient CLI reported complete for empty labels: %+v", cliMeta)
	}
}
