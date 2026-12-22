package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

func newLocalTestRegistry(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(registry.New(registry.Logger(log.New(io.Discard, "", 0))))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func pushTestImage(t *testing.T, reference string) string {
	t.Helper()
	img, err := random.Image(256, 2)
	if err != nil {
		t.Fatalf("random image: %v", err)
	}
	ref, err := name.ParseReference(reference)
	if err != nil {
		t.Fatalf("parse image reference %s: %v", reference, err)
	}
	if err := remote.Write(ref, img); err != nil {
		t.Fatalf("push test image %s: %v", reference, err)
	}
	digest, err := img.Digest()
	if err != nil {
		t.Fatalf("image digest: %v", err)
	}
	return digest.String()
}

func pushTestIndex(t *testing.T, reference string) (string, []string) {
	t.Helper()
	index, err := random.Index(256, 1, 2)
	if err != nil {
		t.Fatalf("random index: %v", err)
	}
	ref, err := name.ParseReference(reference)
	if err != nil {
		t.Fatalf("parse index reference %s: %v", reference, err)
	}
	if err := remote.WriteIndex(ref, index); err != nil {
		t.Fatalf("push test index %s: %v", reference, err)
	}
	digest, err := index.Digest()
	if err != nil {
		t.Fatalf("index digest: %v", err)
	}
	manifest, err := index.IndexManifest()
	if err != nil {
		t.Fatalf("index manifest: %v", err)
	}
	children := make([]string, 0, len(manifest.Manifests))
	for _, child := range manifest.Manifests {
		children = append(children, child.Digest.String())
	}
	return digest.String(), children
}

func TestRemoteRegistryExactDigestRetagAgainstFakeRegistry(t *testing.T) {
	host := newLocalTestRegistry(t)
	client := newRemoteRegistry()
	repo := host + "/ns/repo"

	sourceDigest := pushTestImage(t, repo+":src")
	sourceRef := repo + "@" + sourceDigest
	formalRef := repo + ":v0.1.0"

	result, err := RetagFormalImageTag(client, sourceRef, formalRef, sourceDigest)
	if err != nil {
		t.Fatalf("formal retag against fake registry failed: %v", err)
	}
	if !result.TargetTagWritten || result.AlreadyPointed || result.TargetDigestAfter != sourceDigest {
		t.Fatalf("unexpected formal retag result: %+v", result)
	}
	resolved, err := client.ResolveDigest(formalRef)
	if err != nil || resolved != sourceDigest {
		t.Fatalf("resolved formal digest=%q err=%v want %q", resolved, err, sourceDigest)
	}

	repeat, err := RetagFormalImageTag(client, sourceRef, formalRef, sourceDigest)
	if err != nil {
		t.Fatalf("idempotent formal retag failed: %v", err)
	}
	if repeat.TargetTagWritten || !repeat.AlreadyPointed || repeat.TargetDigestAfter != sourceDigest {
		t.Fatalf("repeat formal retag was not idempotent: %+v", repeat)
	}

	conflictDigest := pushTestImage(t, repo+":src-other")
	conflictRef := repo + ":v0.2.0"
	if err := client.TagExactDigest(conflictRef, conflictDigest); err != nil {
		t.Fatalf("prepare conflict target tag: %v", err)
	}
	if _, err := RetagFormalImageTag(client, sourceRef, conflictRef, sourceDigest); !errors.Is(err, ErrRetagTargetConflict) {
		t.Fatalf("conflict error=%v want ErrRetagTargetConflict", err)
	}
	resolved, err = client.ResolveDigest(conflictRef)
	if err != nil || resolved != conflictDigest {
		t.Fatalf("conflict target moved: digest=%q err=%v want %q", resolved, err, conflictDigest)
	}

	indexDigest, children := pushTestIndex(t, repo+":index-src")
	indexSourceRef := repo + "@" + indexDigest
	indexTargetRef := repo + ":v0.3.0"
	indexResult, err := RetagFormalImageTag(client, indexSourceRef, indexTargetRef, indexDigest)
	if err != nil {
		t.Fatalf("index retag against fake registry failed: %v", err)
	}
	if indexResult.TargetDigestAfter != indexDigest {
		t.Fatalf("index target digest=%q want top-level index digest %q", indexResult.TargetDigestAfter, indexDigest)
	}
	for _, child := range children {
		if child == indexResult.TargetDigestAfter {
			t.Fatalf("index retag collapsed to child manifest digest %q", child)
		}
	}

	if _, err := client.ResolveDigest(repo + ":missing"); !errors.Is(err, ErrRegistryReferenceNotFound) {
		t.Fatalf("missing reference error=%v want ErrRegistryReferenceNotFound", err)
	}
	if err := client.TagExactDigest(formalRef, "sha256:"+strings.Repeat("1", 64)); !errors.Is(err, ErrRegistryReferenceNotFound) {
		t.Fatalf("missing digest tag error=%v want ErrRegistryReferenceNotFound", err)
	}
}

type faultTransport struct {
	mode string
}

type timeoutNetError struct{}

func (timeoutNetError) Error() string   { return "injected network timeout" }
func (timeoutNetError) Timeout() bool   { return true }
func (timeoutNetError) Temporary() bool { return true }

func (t faultTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	switch t.mode {
	case "timeout-context":
		return nil, context.DeadlineExceeded
	case "timeout-net":
		return nil, timeoutNetError{}
	}
	code := 0
	switch t.mode {
	case "401":
		code = http.StatusUnauthorized
	case "403":
		code = http.StatusForbidden
	case "404":
		code = http.StatusNotFound
	case "500":
		code = http.StatusInternalServerError
	case "503":
		code = http.StatusServiceUnavailable
	default:
		return nil, fmt.Errorf("unknown fault mode %q", t.mode)
	}
	return &http.Response{
		StatusCode: code,
		Status:     fmt.Sprintf("%d %s", code, http.StatusText(code)),
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("injected fault")),
		Request:    req,
		ProtoMajor: 1,
		ProtoMinor: 1,
	}, nil
}

func TestRemoteRegistryClassifiesFaults(t *testing.T) {
	cases := []struct {
		mode     string
		want     string
		notFound bool
	}{
		{"timeout-context", "registry timeout", false},
		{"timeout-net", "registry timeout", false},
		{"401", "registry auth error (HTTP 401)", false},
		{"403", "registry auth error (HTTP 403)", false},
		{"404", ErrRegistryReferenceNotFound.Error(), true},
		{"500", "registry server error (HTTP 500)", false},
		{"503", "registry server error (HTTP 503)", false},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			client := newRemoteRegistryWithOptions(remote.WithTransport(faultTransport{mode: tc.mode}))
			_, err := client.ResolveDigest("example.invalid/ns/repo:tag")
			if err == nil {
				t.Fatalf("fault mode %s returned no error", tc.mode)
			}
			if tc.notFound {
				if !errors.Is(err, ErrRegistryReferenceNotFound) {
					t.Fatalf("fault mode %s error=%v want ErrRegistryReferenceNotFound", tc.mode, err)
				}
				return
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("fault mode %s error=%q want substring %q", tc.mode, err.Error(), tc.want)
			}
		})
	}
}
