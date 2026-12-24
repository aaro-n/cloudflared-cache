package cache

import (
	"context"
	"encoding/json"
	"path/filepath"
)

// publishStagedBody renames an already-written temp body into the final
// generation path and publishes metadata with the D52 ordering. It mirrors
// publishObject but never reads the body again.
func publishStagedBody(
	ctx context.Context,
	fs storeFS,
	layout objectLayout,
	meta storedMetadata,
	bodyTemp string,
	durability durabilityMode,
) (publishedObject, error) {
	return publishStagedBodyGuarded(ctx, fs, layout, meta, bodyTemp, durability, nil)
}

func publishStagedBodyGuarded(
	ctx context.Context,
	fs storeFS,
	layout objectLayout,
	meta storedMetadata,
	bodyTemp string,
	durability durabilityMode,
	onFailure func(publishedObject) error,
) (publishedObject, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !fs.valid() {
		_ = fs.remove(bodyTemp)
		return publishedObject{}, errStoreFSInvalid
	}
	if !durability.valid() {
		_ = fs.remove(bodyTemp)
		return publishedObject{}, errPublishInvalid
	}
	if err := ctx.Err(); err != nil {
		_ = fs.remove(bodyTemp)
		return publishedObject{}, err
	}
	paths, err := layout.paths(meta.Identity, meta.Generation)
	if err != nil {
		_ = fs.remove(bodyTemp)
		return publishedObject{}, err
	}
	metaDir, err := layout.metadataDir(meta.Identity)
	if err != nil {
		_ = fs.remove(bodyTemp)
		return publishedObject{}, err
	}
	bodyDir, err := layout.bodyDir(meta.Identity)
	if err != nil {
		_ = fs.remove(bodyTemp)
		return publishedObject{}, err
	}
	for _, dir := range []string{metaDir, bodyDir} {
		if err := fs.mkdirAll(dir, 0o700); err != nil {
			_ = fs.remove(bodyTemp)
			return publishedObject{}, err
		}
		info, err := fs.lstat(dir)
		if err != nil {
			_ = fs.remove(bodyTemp)
			return publishedObject{}, err
		}
		if !info.IsDir() {
			_ = fs.remove(bodyTemp)
			return publishedObject{}, errStoreFSInvalid
		}
	}

	if err := fs.rename(bodyTemp, paths.Body); err != nil {
		_ = fs.remove(bodyTemp)
		return publishedObject{}, err
	}
	if durability == durabilitySync {
		if err := fs.syncDir(filepath.Dir(paths.Body)); err != nil {
			_ = fs.remove(paths.Body)
			return publishedObject{}, err
		}
	}

	metaBytes, err := json.Marshal(meta)
	if err != nil {
		_ = fs.remove(paths.Body)
		return publishedObject{}, err
	}
	metaFile, err := fs.createTemp(layout.tmpDir(), "meta-*.meta")
	if err != nil {
		_ = fs.remove(paths.Body)
		return publishedObject{}, err
	}
	metaTemp := metaFile.Name()
	metaPublished := false
	defer func() {
		_ = metaFile.Close()
		if !metaPublished {
			_ = fs.remove(metaTemp)
		}
	}()

	if _, err := metaFile.Write(metaBytes); err != nil {
		_ = fs.remove(paths.Body)
		return publishedObject{}, err
	}
	if durability == durabilitySync {
		if err := metaFile.Sync(); err != nil {
			_ = fs.remove(paths.Body)
			return publishedObject{}, err
		}
	}
	if err := metaFile.Close(); err != nil {
		_ = fs.remove(paths.Body)
		return publishedObject{}, err
	}
	if err := ctx.Err(); err != nil {
		_ = fs.remove(paths.Body)
		return publishedObject{}, err
	}
	backupPath, err := metadataBackupPath(fs, layout, paths.Metadata)
	if err != nil {
		_ = fs.remove(paths.Body)
		return publishedObject{}, err
	}
	published := publishedObject{
		Identity:           meta.Identity,
		Generation:         meta.Generation,
		MetadataPath:       paths.Metadata,
		BodyPath:           paths.Body,
		BodyLength:         meta.BodyLength,
		BodySHA256:         meta.BodySHA256,
		MetadataLength:     int64(len(metaBytes)),
		MetadataBackupPath: backupPath,
	}
	if err := fs.rename(metaTemp, paths.Metadata); err != nil {
		if backupPath != "" {
			_ = fs.remove(backupPath)
		}
		_ = fs.remove(paths.Body)
		return publishedObject{}, err
	}
	metaPublished = true
	if durability == durabilitySync {
		if err := fs.syncDir(filepath.Dir(paths.Metadata)); err != nil {
			if onFailure != nil {
				_ = onFailure(published)
			} else {
				_ = rollbackPublishedFiles(fs, published, true)
			}
			metaPublished = false
			return publishedObject{}, err
		}
	}

	return published, nil
}
