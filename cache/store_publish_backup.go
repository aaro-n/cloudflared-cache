package cache

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// errMetadataBackupTooLarge fails closed before overwriting metadata when the
// previous file exceeds the recovery metadata bound.
var errMetadataBackupTooLarge = errors.New("cache metadata backup too large")

// metadataBackupPath copies an existing metadata file into tmp so a failed
// publish can restore the previous snapshot after the canonical metadata path
// was replaced. It returns an empty path when no previous metadata exists.
func metadataBackupPath(fs storeFS, layout objectLayout, metaPath string) (string, error) {
	file, err := fs.open(metaPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	info, statErr := file.Stat()
	if statErr != nil {
		_ = file.Close()
		return "", statErr
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return "", fmt.Errorf("%w: metadata is not a regular file", errStoreFSInvalid)
	}
	data, readErr := io.ReadAll(io.LimitReader(file, maxRecoveryMetadataBytes+1))
	closeErr := file.Close()
	if readErr != nil {
		return "", readErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if len(data) > maxRecoveryMetadataBytes {
		return "", errMetadataBackupTooLarge
	}
	backup, err := fs.createTemp(layout.tmpDir(), "backup-*.meta")
	if err != nil {
		return "", err
	}
	backupPath := backup.Name()
	if _, err := backup.Write(data); err != nil {
		_ = backup.Close()
		_ = fs.remove(backupPath)
		return "", err
	}
	if err := backup.Close(); err != nil {
		_ = fs.remove(backupPath)
		return "", err
	}
	return backupPath, nil
}

// rollbackPublishedFiles removes the new body and either restores the previous
// metadata snapshot or removes the new metadata. When a restore rename fails
// the new body is kept so the canonical metadata and body stay paired instead
// of leaving metadata that points at a missing body.
func rollbackPublishedFiles(fs storeFS, published publishedObject, restoreOld bool) error {
	if restoreOld && published.MetadataBackupPath != "" {
		if err := fs.rename(published.MetadataBackupPath, published.MetadataPath); err != nil {
			return fmt.Errorf("restore metadata: %w", err)
		}
	} else {
		if published.MetadataBackupPath != "" {
			_ = fs.remove(published.MetadataBackupPath)
		}
		if err := fs.remove(published.MetadataPath); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := fs.remove(published.BodyPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// dropPublishedBackup removes the temporary old-metadata snapshot after the
// index no longer references the previous generation.
func dropPublishedBackup(fs storeFS, published publishedObject) {
	if published.MetadataBackupPath != "" {
		_ = fs.remove(published.MetadataBackupPath)
	}
}

// rollbackPublishedAtFence restores the previous metadata snapshot only when
// the generation fence still matches and no metadata removal or shutdown owns
// the key. The decision and file operations are serialized under store.mu so an
// invalidation cannot be overwritten by a late restore.
func (s *store) rollbackPublishedAtFence(published publishedObject, fence uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := indexKeyFor(published.Identity)
	stale := s.generations[key] != fence || s.metadataRemovals[key] > 0
	restore := !stale && !s.closedLocked()
	return rollbackPublishedFiles(s.fs, published, restore)
}

// rollbackPublished drops a stale publish without restoring old metadata; the
// fence change proves an invalidation or retirement already owns removal.
func (s *store) rollbackPublished(published publishedObject, fence uint64, stale bool) error {
	if stale {
		return rollbackPublishedFiles(s.fs, published, false)
	}
	return s.rollbackPublishedAtFence(published, fence)
}
