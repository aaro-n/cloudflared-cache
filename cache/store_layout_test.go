package cache

import (
	"path/filepath"
	"strings"
	"testing"
)

func t4aLayout(t *testing.T) (objectLayout, objectIdentity) {
	t.Helper()
	return newObjectLayout("/cache-root"), t4aIdentity()
}

func TestT4ALayoutVariantIndependent(t *testing.T) {
	layout, id := t4aLayout(t)
	paths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if !strings.Contains(paths.Metadata, id.BaseKeyHash) || !strings.Contains(paths.Metadata, id.VariantHash) {
		t.Fatalf("metadata path lacks identity hashes: %s", paths.Metadata)
	}
	if !strings.Contains(paths.Body, id.BaseKeyHash) || !strings.Contains(paths.Body, id.VariantHash) {
		t.Fatalf("body path lacks identity hashes: %s", paths.Body)
	}
	if !strings.HasSuffix(paths.Metadata, "/"+id.VariantHash+".json") {
		t.Fatalf("metadata path = %s", paths.Metadata)
	}
	if !strings.HasSuffix(paths.Body, "/"+id.VariantHash+"/1.body") {
		t.Fatalf("body path = %s", paths.Body)
	}

	other := id
	other.VariantHash = strings.Repeat("f", 64)
	otherPaths, err := layout.paths(other, 1)
	if err != nil {
		t.Fatalf("other paths: %v", err)
	}
	if paths.Metadata == otherPaths.Metadata || paths.Body == otherPaths.Body {
		t.Fatal("different variants must have different metadata and body paths")
	}

	generation2, err := layout.paths(id, 2)
	if err != nil {
		t.Fatalf("generation 2 paths: %v", err)
	}
	if paths.Body == generation2.Body {
		t.Fatal("different generations must have different body paths")
	}
	if paths.Metadata != generation2.Metadata {
		t.Fatal("metadata path must not include generation")
	}
}

func TestT4ALayoutHashOnly(t *testing.T) {
	layout, id := t4aLayout(t)
	paths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	for _, forbidden := range []string{"http://", "https://", "example.com", "/private", "?token="} {
		if strings.Contains(paths.Metadata, forbidden) || strings.Contains(paths.Body, forbidden) {
			t.Fatalf("layout leaked %q: %s / %s", forbidden, paths.Metadata, paths.Body)
		}
	}

	raw := id
	raw.BaseKeyHash = "https://example.com/private?token=secret"
	if _, err := layout.paths(raw, 1); err == nil {
		t.Fatal("raw URL must not be accepted as a base key hash")
	}
}

func TestT4ALayoutSharding(t *testing.T) {
	layout, id := t4aLayout(t)
	paths, err := layout.paths(id, 1)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	wantMetaPrefix := filepath.Join("/cache-root", diskSchemaVersion, "meta", id.BaseKeyHash[0:2], id.BaseKeyHash[2:4])
	if !strings.HasPrefix(paths.Metadata, wantMetaPrefix+string(filepath.Separator)) {
		t.Fatalf("metadata path %s does not start with %s", paths.Metadata, wantMetaPrefix)
	}
	wantBodyPrefix := filepath.Join("/cache-root", diskSchemaVersion, "bodies", id.BaseKeyHash[0:2], id.BaseKeyHash[2:4])
	if !strings.HasPrefix(paths.Body, wantBodyPrefix+string(filepath.Separator)) {
		t.Fatalf("body path %s does not start with %s", paths.Body, wantBodyPrefix)
	}
}

func TestT4ALayoutTempSameRoot(t *testing.T) {
	layout, _ := t4aLayout(t)
	body, err := layout.tempBodyPath("tmp-1")
	if err != nil {
		t.Fatalf("temp body: %v", err)
	}
	meta, err := layout.tempMetadataPath("tmp-1")
	if err != nil {
		t.Fatalf("temp metadata: %v", err)
	}
	trash, err := layout.trashPath("trash-1")
	if err != nil {
		t.Fatalf("trash: %v", err)
	}

	base := filepath.Join("/cache-root", diskSchemaVersion)
	for name, path := range map[string]string{"tmp body": body, "tmp meta": meta, "trash": trash} {
		rel, err := filepath.Rel(base, path)
		if err != nil {
			t.Fatalf("%s: rel: %v", name, err)
		}
		if strings.HasPrefix(rel, "..") {
			t.Fatalf("%s escaped the cache root: %s", name, path)
		}
	}

	for _, unsafe := range []string{"", ".", "..", "../x", `a\b`, "a/b"} {
		if _, err := layout.tempBodyPath(unsafe); err == nil {
			t.Fatalf("unsafe temp name %q accepted", unsafe)
		}
	}
}

func TestT4ALayoutGenerationZeroRejected(t *testing.T) {
	layout, id := t4aLayout(t)
	if _, err := layout.paths(id, 0); err == nil {
		t.Fatal("generation zero must be rejected")
	}
}

func TestT4ALayoutEmptyRootRejected(t *testing.T) {
	layout := newObjectLayout("")
	if _, err := layout.paths(t4aIdentity(), 1); err == nil {
		t.Fatal("empty cache root must be rejected")
	}
}
