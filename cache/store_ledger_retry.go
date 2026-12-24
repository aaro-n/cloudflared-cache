package cache

import (
	"context"
	"os"
	"path/filepath"
)

// inspectMetadataForRetirement re-proves ownership of the metadata file. Only
// metadata that is readable and matches the ledger identity/generation may be
// deleted; every other state is a distinct fault.
func (s *store) inspectMetadataForRetirement(id ledgerID, identity objectIdentity) (metadataDeleteState, ledgerFault) {
	path, err := s.layout.metadataPath(identity)
	if err != nil {
		return metadataStateUnknown, ledgerFaultMetadataUnknown
	}
	meta, err := readStoredMetadata(s.fs, path)
	if err != nil {
		if os.IsNotExist(err) {
			return metadataStateNotExist, ledgerFaultNone
		}
		if isInvalidStoredMetadata(err) {
			return metadataStateInvalid, ledgerFaultMetadataInvalid
		}
		if _, statErr := s.fs.lstat(path); statErr != nil {
			if os.IsNotExist(statErr) {
				return metadataStateNotExist, ledgerFaultNone
			}
			return metadataStateUnknown, ledgerFaultMetadataUnknown
		}
		return metadataStateUnreadable, ledgerFaultMetadataUnreadable
	}
	expectedPath, pathErr := s.layout.metadataPath(meta.Identity)
	if pathErr != nil || filepath.Clean(expectedPath) != filepath.Clean(path) ||
		meta.Identity != identity || meta.Generation != id.generation {
		return metadataStateMismatch, ledgerFaultMetadataMismatch
	}
	return metadataStateExistsMatching, ledgerFaultNone
}

// retryLedgerMetadata gives maintenance a chance to resolve retiring records
// whose metadata delete state became uncertain. It always re-proves ownership
// before any delete and never deletes unreadable, invalid or mismatched files.
func (s *store) retryLedgerMetadata(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.RLock()
	ids := make([]ledgerID, 0)
	for id, rec := range s.retiredLedger {
		if rec.Phase == ledgerPhaseRetiring && rec.MetaStateUncertain && rec.ClaimKind == claimNone {
			ids = append(ids, id)
		}
	}
	s.mu.RUnlock()
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.maintenanceStopping() {
			return errStoreClosed
		}
		s.retryOneLedgerMetadata(ctx, id)
	}
	return nil
}

func (s *store) retryOneLedgerMetadata(ctx context.Context, id ledgerID) {
	s.mu.Lock()
	if s.closedLocked() || !s.readyState {
		s.mu.Unlock()
		return
	}
	claim, err := s.claimLedgerLocked(id, claimMetadataRetry)
	if err != nil {
		s.mu.Unlock()
		return
	}
	rec := s.retiredLedger[id]
	identity := rec.Identity
	s.activeRemovals++
	active := true
	s.mu.Unlock()
	defer func() {
		if active {
			s.mu.Lock()
			s.activeRemovals--
			s.mu.Unlock()
		}
	}()

	finishComplete := func() {
		s.mu.Lock()
		if !s.closed && s.readyState {
			s.completeMetadataRetryClaimLocked(claim)
		}
		s.activeRemovals--
		active = false
		s.mu.Unlock()
	}
	finishFault := func(fault ledgerFault) {
		s.mu.Lock()
		if !s.closed && s.readyState {
			s.failMetadataRetryClaimLocked(claim, fault)
		}
		s.activeRemovals--
		active = false
		s.mu.Unlock()
	}

	state, fault := s.inspectMetadataForRetirement(id, identity)
	switch state {
	case metadataStateNotExist:
		finishComplete()
		return
	case metadataStateExistsMatching:
		metaPath, err := s.layout.metadataPath(identity)
		if err != nil {
			finishFault(ledgerFaultMetadataUnknown)
			return
		}
		removeErr := s.fs.remove(metaPath)
		if removeErr == nil || os.IsNotExist(removeErr) {
			finishComplete()
			return
		}
		state, fault = s.inspectMetadataForRetirement(id, identity)
		if state == metadataStateNotExist {
			finishComplete()
			return
		}
		if state == metadataStateExistsMatching {
			fault = ledgerFaultMetadataUnknown
		}
		finishFault(fault)
		return
	default:
		finishFault(fault)
		return
	}
}
