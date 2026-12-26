package cache

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// objectLayout is the D52 on-disk layout:
//
//	<root>/v1/meta/<k0:2>/<k2:4>/<baseHash>/<variantHash>.json
//	<root>/v1/bodies/<k0:2>/<k2:4>/<baseHash>/<variantHash>/<generation>.body
//	<root>/v1/tmp/<name>.body
//	<root>/v1/tmp/<name>.meta
//	<root>/v1/trash/<name>
type objectLayout struct {
	root string
}

type objectPaths struct {
	Metadata string
	Body     string
}

func newObjectLayout(root string) objectLayout {
	return objectLayout{root: root}
}

func (l objectLayout) baseDir() string {
	return filepath.Join(l.root, diskSchemaVersion)
}

func (l objectLayout) tmpDir() string {
	return filepath.Join(l.baseDir(), "tmp")
}

// invalidationsPath is the PD-06A persisted invalidation intent file. It
// lives beside meta/bodies so an invalidation is durable even when a
// variant's own metadata and body files refuse writes.
func (l objectLayout) invalidationsPath() (string, error) {
	if err := l.validate(); err != nil {
		return "", err
	}
	return filepath.Join(l.baseDir(), "invalidations.json"), nil
}

func (l objectLayout) trashDir() string {
	return filepath.Join(l.baseDir(), "trash")
}

func (l objectLayout) metadataDir(id objectIdentity) (string, error) {
	if err := l.validate(); err != nil {
		return "", err
	}
	if err := id.validate(); err != nil {
		return "", err
	}
	return filepath.Join(l.baseDir(), "meta", id.BaseKeyHash[0:2], id.BaseKeyHash[2:4], id.BaseKeyHash), nil
}

func (l objectLayout) bodyDir(id objectIdentity) (string, error) {
	if err := l.validate(); err != nil {
		return "", err
	}
	if err := id.validate(); err != nil {
		return "", err
	}
	return filepath.Join(l.baseDir(), "bodies", id.BaseKeyHash[0:2], id.BaseKeyHash[2:4], id.BaseKeyHash, id.VariantHash), nil
}

// metadataRoot and bodyRoot are the two scan roots used by startup recovery.
func (l objectLayout) metadataRoot() string {
	return filepath.Join(l.baseDir(), "meta")
}

func (l objectLayout) bodyRoot() string {
	return filepath.Join(l.baseDir(), "bodies")
}

func (l objectLayout) validate() error {
	if l.root == "" {
		return fmt.Errorf("cache root is empty")
	}
	return nil
}

func (l objectLayout) metadataPath(id objectIdentity) (string, error) {
	if err := l.validate(); err != nil {
		return "", err
	}
	if err := id.validate(); err != nil {
		return "", err
	}
	shard0 := id.BaseKeyHash[0:2]
	shard1 := id.BaseKeyHash[2:4]
	return filepath.Join(l.baseDir(), "meta", shard0, shard1, id.BaseKeyHash, id.VariantHash+".json"), nil
}

// paths returns the metadata and body paths for one variant generation. It
// rejects unsupported identities and unsafe path components.
func (l objectLayout) paths(id objectIdentity, generation uint64) (objectPaths, error) {
	meta, err := l.metadataPath(id)
	if err != nil {
		return objectPaths{}, err
	}
	if generation == 0 {
		return objectPaths{}, fmt.Errorf("generation is zero")
	}
	shard0 := id.BaseKeyHash[0:2]
	shard1 := id.BaseKeyHash[2:4]
	return objectPaths{
		Metadata: meta,
		Body: filepath.Join(
			l.baseDir(), "bodies", shard0, shard1, id.BaseKeyHash, id.VariantHash,
			strconv.FormatUint(generation, 10)+".body",
		),
	}, nil
}

func (l objectLayout) bodyPath(id objectIdentity, generation uint64) (string, error) {
	paths, err := l.paths(id, generation)
	if err != nil {
		return "", err
	}
	return paths.Body, nil
}

func (l objectLayout) tempBodyPath(name string) (string, error) {
	if err := l.validate(); err != nil {
		return "", err
	}
	if !safePathComponent(name) {
		return "", fmt.Errorf("unsafe temp name")
	}
	return filepath.Join(l.baseDir(), "tmp", name+".body"), nil
}

func (l objectLayout) tempMetadataPath(name string) (string, error) {
	if err := l.validate(); err != nil {
		return "", err
	}
	if !safePathComponent(name) {
		return "", fmt.Errorf("unsafe temp name")
	}
	return filepath.Join(l.baseDir(), "tmp", name+".meta"), nil
}

func (l objectLayout) trashPath(name string) (string, error) {
	if err := l.validate(); err != nil {
		return "", err
	}
	if !safePathComponent(name) {
		return "", fmt.Errorf("unsafe trash name")
	}
	return filepath.Join(l.baseDir(), "trash", name), nil
}

// trashBodyPath returns a stable trash name for one evicted generation. It uses
// only validated hashes and the generation, never a raw URL or header.
func (l objectLayout) trashBodyPath(id objectIdentity, generation uint64) (string, error) {
	if err := id.validate(); err != nil {
		return "", err
	}
	if generation == 0 {
		return "", fmt.Errorf("generation is zero")
	}
	name := id.BaseKeyHash + "-" + id.VariantHash + "-" + strconv.FormatUint(generation, 10) + ".trash"
	return l.trashPath(name)
}

func safePathComponent(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, `/\`)
}
