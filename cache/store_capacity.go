package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

var (
	errCapacityExceeded   = errors.New("cache capacity exceeded")
	errFreeSpaceLow       = errors.New("cache free space below minimum")
	errDiskCheckFailed    = errors.New("cache disk space check failed")
	errStorageUnavailable = errors.New("cache storage unavailable")
)

func (s *store) resetCapacityLocked() {
	s.usage = 0
	s.reserved = 0
	s.writable = true
	s.quotaBlocked = false
	s.trashRetry = make(map[string]int64)
	s.bodyRetry = make(map[string]bodyDeletion)
}

func (s *store) writableState() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.writable
}

func (s *store) usageState() (usage, reserved int64) {
	if s == nil {
		return 0, 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.usage, s.reserved
}

// computeStoreUsage rebuilds the byte ledger from the recovered index and the
// trash directory. Temporary files are removed by recovery and are not counted.
func computeStoreUsage(index *storeIndex, fs storeFS, layout objectLayout) (int64, map[string]int64, error) {
	total := int64(0)
	for _, entry := range index.snapshot() {
		total += entry.BodyLength + entry.MetadataLength
	}
	trash := make(map[string]int64)
	err := walkStore(fs, layout.trashDir(), func(path string, entry os.DirEntry) error {
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := fs.stat(path)
		if err != nil {
			return err
		}
		trash[path] = info.Size()
		total += info.Size()
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return total, trash, nil
}

func effectiveMaxObjectSize(request, limit int64) int64 {
	switch {
	case request > 0 && limit > 0:
		if request < limit {
			return request
		}
		return limit
	case request > 0:
		return request
	default:
		return limit
	}
}

// estimateMetadataLength returns an upper bound for the serialized metadata
// envelope. The body length uses the reservation limit, whose decimal digits
// are at least as long as the actual length's, so the estimate covers any body
// up to bodyLimit.
func estimateMetadataLength(meta storedMetadata, bodyLimit int64) int64 {
	if bodyLimit > 0 {
		meta.BodyLength = bodyLimit
	}
	meta.BodySHA256 = strings.Repeat("0", 64)
	raw, err := json.Marshal(meta)
	if err != nil {
		return maxRecoveryMetadataBytes
	}
	return int64(len(raw))
}

func sumExceeds(usage, reserved, needed, limit int64) bool {
	if limit <= 0 {
		return false
	}
	if usage >= limit {
		return true
	}
	remaining := limit - usage
	if reserved >= remaining {
		return true
	}
	return needed > remaining-reserved
}

// reserveCommitCapacity checks max_size and MinFreeBytes, runs one eviction
// pass if needed, then reserves space for an in-flight commit. A rejection
// never writes files.
func (s *store) reserveCommitCapacity(ctx context.Context, needed int64) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if needed < 0 {
		needed = 0
	}
	enforceTried := false
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		s.mu.Lock()
		if !s.readyState {
			s.mu.Unlock()
			return 0, errStoreNotReady
		}
		if !s.writable {
			s.mu.Unlock()
			return 0, errStorageUnavailable
		}
		if s.limits.MaxSize > 0 && !enforceTried && sumExceeds(s.usage, s.reserved, needed, s.limits.MaxSize) {
			s.mu.Unlock()
			enforceTried = true
			if err := s.enforceCapacity(ctx); err != nil {
				return 0, err
			}
			continue
		}
		if s.limits.MaxSize > 0 && sumExceeds(s.usage, s.reserved, needed, s.limits.MaxSize) {
			s.mu.Unlock()
			return 0, errCapacityExceeded
		}
		if s.limits.MinFreeBytes > 0 {
			free, err := s.fs.freeBytes(s.layout.root)
			if err != nil {
				s.mu.Unlock()
				return 0, fmt.Errorf("%w: %v", errDiskCheckFailed, err)
			}
			required := uint64(s.limits.MinFreeBytes) + uint64(s.reserved) + uint64(needed)
			if free < required {
				s.mu.Unlock()
				return 0, errFreeSpaceLow
			}
		}
		s.reserved += needed
		s.mu.Unlock()
		return needed, nil
	}
}

func (s *store) settleReservationLocked(reserved int64) {
	s.reserved -= reserved
	if s.reserved < 0 {
		s.reserved = 0
	}
}

func (s *store) settleReservation(reserved int64) {
	s.mu.Lock()
	s.settleReservationLocked(reserved)
	s.mu.Unlock()
}

func (s *store) addUsageLocked(bytes int64) {
	if bytes > 0 {
		s.usage += bytes
	}
}

func (s *store) subUsageLocked(bytes int64) {
	if bytes <= 0 {
		return
	}
	s.usage -= bytes
	if s.usage < 0 {
		s.usage = 0
	}
}

// recordPublishErrorLocked distinguishes quota/space exhaustion from transient
// file-descriptor exhaustion. Only the former disables new writes.
func (s *store) recordPublishErrorLocked(err error) {
	switch {
	case isQuotaError(err):
		s.writable = false
		s.quotaBlocked = true
	case isNoSpaceError(err):
		s.writable = false
		s.quotaBlocked = false
	}
}

// maintain retries pending deletions and attempts to re-enable writes after an
// ENOSPC (statfs) or EDQUOT (controlled write probe) stop. The probe runs
// outside store.mu so a hung filesystem does not stall cache reads.
func (s *store) maintain(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.maintainMu.Lock()
	defer s.maintainMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.RLock()
	bodies := make([]bodyDeletion, 0, len(s.bodyRetry))
	for _, deletion := range s.bodyRetry {
		bodies = append(bodies, deletion)
	}
	trash := make(map[string]int64, len(s.trashRetry))
	for path, bytes := range s.trashRetry {
		trash[path] = bytes
	}
	s.mu.RUnlock()

	for _, deletion := range bodies {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.retryBodyDeletion(deletion)
	}
	for path := range trash {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := s.fs.remove(path)
		if err != nil && !os.IsNotExist(err) {
			continue
		}
		s.mu.Lock()
		if bytes, ok := s.trashRetry[path]; ok {
			delete(s.trashRetry, path)
			s.subUsageLocked(bytes)
		}
		s.mu.Unlock()
	}

	enforceErr := s.enforceCapacity(ctx)

	s.mu.RLock()
	needProbe := !s.writable && s.quotaBlocked
	needStatfs := !s.writable && !s.quotaBlocked
	s.mu.RUnlock()
	if needProbe && s.probeWritable() {
		s.mu.Lock()
		if !s.writable && s.quotaBlocked {
			s.writable = true
			s.quotaBlocked = false
		}
		s.mu.Unlock()
	}
	if needStatfs {
		s.mu.Lock()
		if !s.writable && !s.quotaBlocked && s.freeSpaceRecoveredLocked() {
			s.writable = true
		}
		s.mu.Unlock()
	}
	return enforceErr
}

func (s *store) freeSpaceRecoveredLocked() bool {
	free, err := s.fs.freeBytes(s.layout.root)
	if err != nil {
		return false
	}
	if s.limits.MinFreeBytes <= 0 {
		return free > 0
	}
	required := uint64(s.limits.MinFreeBytes) + uint64(s.reserved)
	return free >= required
}

// probeWritable verifies that a small write is allowed. A probe whose cleanup
// fails is not counted as success.
func (s *store) probeWritable() bool {
	file, err := s.fs.createTemp(s.layout.tmpDir(), "probe-*.tmp")
	if err != nil {
		return false
	}
	name := file.Name()
	_, writeErr := file.Write([]byte{'x'})
	closeErr := file.Close()
	removeErr := s.fs.remove(name)
	return writeErr == nil && closeErr == nil && removeErr == nil
}
