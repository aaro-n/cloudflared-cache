package cache

import "context"

// baseInvalidationLimit bounds the per-base-key PD-06A token map. Once the
// limit is reached the store falls back to the global sequence, which is
// conservative (rejects unrelated in-flight fills) but still fail-closed.
const baseInvalidationLimit = 1024

type invalidationSnapshot struct {
	baseToken uint64
	globalSeq uint64
}

func (s *store) invalidationSnapshotFor(baseHash string) invalidationSnapshot {
	if s == nil {
		return invalidationSnapshot{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.baseInvalidationOverflow {
		return invalidationSnapshot{globalSeq: s.invalidationSeq}
	}
	return invalidationSnapshot{baseToken: s.baseInvalidation[baseHash], globalSeq: s.invalidationSeq}
}

// invalidationStillCurrentLocked reports whether an in-flight MISS may still
// commit. Callers hold s.mu.
func (s *store) invalidationStillCurrentLocked(baseHash string, snap invalidationSnapshot) bool {
	if s.baseInvalidationOverflow {
		return s.invalidationSeq == snap.globalSeq
	}
	return s.baseInvalidation[baseHash] == snap.baseToken
}

// invalidateBaseKey removes every stored variant of one base key (target URI)
// and advances the per-variant generation fence for every known variant,
// including in-flight writers that have not published yet. A stale writer's
// commit then fails with errGenerationStale instead of resurrecting an
// invalidated response.
func (s *store) invalidateBaseKey(ctx context.Context, baseHash string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validHashHex(baseHash) {
		return errMetadataInvalid
	}

	type indexedVariant struct {
		id         objectIdentity
		generation uint64
	}
	var indexed []indexedVariant

	s.mu.Lock()
	if s.closedLocked() {
		s.mu.Unlock()
		return errStoreClosed
	}
	if !s.readyState {
		s.mu.Unlock()
		return errStoreNotReady
	}
	// A retirement already removed its index entry and owns the generations
	// fence transition; bumping the fence here would corrupt the retirement
	// ledger. Mark the record so a failed metadata delete cannot roll back and
	// resurrect an invalidated object.
	retiringKeys := make(map[indexKey]struct{})
	for id, rec := range s.retiredLedger {
		if id.key.BaseKeyHash == baseHash && rec.Phase == ledgerPhaseRetiring {
			retiringKeys[id.key] = struct{}{}
			rec.Invalidated = true
		}
	}
	s.invalidationSeq++
	if !s.baseInvalidationOverflow {
		if s.baseInvalidation == nil {
			s.baseInvalidation = make(map[string]uint64)
		}
		if _, tracked := s.baseInvalidation[baseHash]; !tracked && len(s.baseInvalidation) >= baseInvalidationLimit {
			s.baseInvalidationOverflow = true
			s.baseInvalidation = nil
		} else {
			s.baseInvalidation[baseHash] = s.invalidationSeq
		}
	}
	keys := make(map[indexKey]struct{})
	for _, entry := range s.index.snapshot() {
		if entry.Identity.BaseKeyHash != baseHash {
			continue
		}
		k := indexKeyFor(entry.Identity)
		if _, retiring := retiringKeys[k]; retiring {
			continue
		}
		keys[k] = struct{}{}
		indexed = append(indexed, indexedVariant{id: entry.Identity, generation: entry.Generation})
	}
	addKey := func(k indexKey) {
		if k.BaseKeyHash != baseHash {
			return
		}
		if _, retiring := retiringKeys[k]; retiring {
			return
		}
		keys[k] = struct{}{}
	}
	for k := range s.generations {
		addKey(k)
	}
	for k := range s.writers {
		addKey(k)
	}
	for k := range s.readRefs {
		addKey(k)
	}
	for k := range s.pendingBodies {
		addKey(k)
	}
	for k := range s.activeKeyRemovals {
		addKey(k)
	}
	for k := range s.metadataRemovals {
		addKey(k)
	}
	for id := range s.retiredLedger {
		addKey(id.key)
	}
	// Advance every known variant fence in one critical section. Any writer
	// that acquired a lease before this point holds the old fence and will be
	// rejected by commitStream/commitObject.
	for k := range keys {
		s.generations[k]++
		s.markGenerationReclaimableLocked(k)
	}
	s.mu.Unlock()

	var firstErr error
	for _, v := range indexed {
		if err := ctx.Err(); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			break
		}
		// Remove only the generation observed before the fence bump. A writer
		// that started after the invalidation may publish a newer generation;
		// this pass must not delete that newer result.
		if err := s.removeObjectGeneration(ctx, v.id, v.generation, false); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
