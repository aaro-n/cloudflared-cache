package cache

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

// The invalidation journal is the PD-06A persisted invalidation intent
// (RFC 9111 section 4.4). One durable record per base key is written BEFORE
// the per-variant invalidation work starts, and removed only after every
// variant of that base reached a restart-safe state (deleted, durably
// marked must-revalidate, or body-salvaged). A crash between intent and
// completion leaves the record on disk; recovery then forces matching
// entries to revalidate before reuse, persists those marks, and prunes
// satisfiable records — so an invalidated object can never resurface as an
// ordinary fresh HIT after a restart, including the case where neither the
// metadata mark, nor the metadata delete, nor the body salvage could be
// established before the process died.
//
// The journal is a single JSON file swapped atomically (temp + fsync +
// rename + dir sync), so it is always either the old or the new state,
// never torn. Duplicate records collapse into the map (one revalidation per
// base, regardless of count). A journal that cannot be written degrades the
// whole store (Cache Best-Effort: cache ops fail closed to passthrough, the
// tunnel keeps running); a journal that cannot be parsed fails recovery
// closed rather than ignoring possibly unfinished invalidations.

const (
	invalidationJournalVersion = 1
	// maxInvalidationJournalBytes bounds the journal. Records are pruned
	// once their base reached a restart-safe state, so a healthy journal is
	// empty or tiny; anything larger is treated as corrupt.
	maxInvalidationJournalBytes = 1 << 20
)

var (
	errJournalCorrupt  = errors.New("cache invalidation journal corrupt")
	errJournalTooLarge = errors.New("cache invalidation journal too large")
)

// invalidationJournal is the in-memory mirror of the durable intent file
// plus per-process pass bookkeeping. records is the durable set; inflight
// counts concurrent invalidateBaseKey passes per base so one pass cannot
// clear another pass's record; unsafe remembers that some pass for the base
// ended without restart-safe variants, in which case the record must stay
// until recovery durably marks the leftovers.
type invalidationJournal struct {
	mu       sync.Mutex
	records  map[string]uint64
	inflight map[string]int
	unsafe   map[string]bool
}

// invalidationJournalFile is the on-disk representation. Only whole-file
// atomic rewrites; the version pins the format.
type invalidationJournalFile struct {
	Version      int               `json:"version"`
	Invalidation map[string]uint64 `json:"invalidations"`
}

func newInvalidationJournal() *invalidationJournal {
	return &invalidationJournal{
		records:  make(map[string]uint64),
		inflight: make(map[string]int),
		unsafe:   make(map[string]bool),
	}
}

// loadInvalidationJournal strictly validates the durable intent file. A
// missing file is an empty journal; anything unreadable, oversized,
// malformed, unknown-version or carrying an invalid record fails closed.
func loadInvalidationJournal(fs storeFS, layout objectLayout) (map[string]uint64, error) {
	path, err := layout.invalidationsPath()
	if err != nil {
		return nil, err
	}
	file, err := fs.open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]uint64{}, nil
		}
		return nil, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxInvalidationJournalBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxInvalidationJournalBytes {
		return nil, errJournalTooLarge
	}
	var parsed invalidationJournalFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("%w: %v", errJournalCorrupt, err)
	}
	if parsed.Version != invalidationJournalVersion {
		return nil, fmt.Errorf("%w: unsupported version %d", errJournalCorrupt, parsed.Version)
	}
	for base, seq := range parsed.Invalidation {
		if !validHashHex(base) || seq == 0 {
			return nil, fmt.Errorf("%w: invalid record", errJournalCorrupt)
		}
	}
	return parsed.Invalidation, nil
}

// writeInvalidationJournal atomically swaps the durable records: temp file,
// fsync, rename, parent dir sync. The caller serializes access (journal.mu).
func writeInvalidationJournal(fs storeFS, layout objectLayout, records map[string]uint64) error {
	if err := ensurePlainDirectory(fs, layout.tmpDir()); err != nil {
		return err
	}
	payload := invalidationJournalFile{Version: invalidationJournalVersion, Invalidation: records}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	file, err := fs.createTemp(layout.tmpDir(), "inv-*.json")
	if err != nil {
		return err
	}
	temp := file.Name()
	published := false
	defer func() {
		_ = file.Close()
		if !published {
			_ = fs.remove(temp)
		}
	}()
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	path, err := layout.invalidationsPath()
	if err != nil {
		return err
	}
	if err := fs.rename(temp, path); err != nil {
		return err
	}
	published = true
	return fs.syncDir(layout.baseDir())
}

// sameInvalidationRecords reports whether two durable record sets are
// equal, so recovery can skip rewriting a journal whose content did not
// change.
func sameInvalidationRecords(a, b map[string]uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for base, seq := range a {
		if other, ok := b[base]; !ok || other != seq {
			return false
		}
	}
	return true
}

// beginInvalidationIntent durably records the base's invalidation intent
// before any per-variant work. The seq must be the invalidation sequence
// captured in the same critical section as the fence/barrier advance. A
// write failure is returned to the caller, which degrades the store instead
// of silently reverting to non-durable invalidation.
func (s *store) beginInvalidationIntent(baseHash string, seq uint64) error {
	s.journal.mu.Lock()
	defer s.journal.mu.Unlock()
	s.journal.inflight[baseHash]++
	if cur := s.journal.records[baseHash]; seq > cur {
		s.journal.records[baseHash] = seq
	}
	return writeInvalidationJournal(s.fs, s.layout, s.journal.records)
}

// endInvalidationIntent completes one pass. allSafe means every indexed
// variant reached a restart-safe state (deleted, durably marked, or
// body-salvaged). The durable record is removed only when no other pass for
// the base is in flight and no pass reported an unsafe outcome; an unsafe
// record stays and is later satisfied by recovery's durable marks. A failed
// removal write leaves the record in place (over-protection, fail-closed).
func (s *store) endInvalidationIntent(baseHash string, allSafe bool) error {
	s.journal.mu.Lock()
	defer s.journal.mu.Unlock()
	if allSafe {
		delete(s.journal.unsafe, baseHash)
	} else {
		s.journal.unsafe[baseHash] = true
	}
	if n := s.journal.inflight[baseHash]; n > 1 {
		s.journal.inflight[baseHash] = n - 1
		return nil
	}
	delete(s.journal.inflight, baseHash)
	if s.journal.unsafe[baseHash] {
		return nil
	}
	delete(s.journal.records, baseHash)
	delete(s.journal.unsafe, baseHash)
	return writeInvalidationJournal(s.fs, s.layout, s.journal.records)
}

// degradeInvalidationJournal fails the store closed after the journal could
// not be written: cache ops return errStoreNotReady and the engine falls
// back to passthrough (D55), while the tunnel keeps running. The per-variant
// pass has already run with the in-memory barrier, so this process is still
// safe; the degradation covers the case where the disk cannot durably record
// any invalidation intent at all.
func (s *store) degradeInvalidationJournal(err error) {
	s.mu.Lock()
	if !s.closedLocked() && s.readyState {
		s.readyState = false
		s.lastErr = err
	}
	s.mu.Unlock()
}

// applyInvalidationJournalLocked enforces the durable invalidation intents on
// the freshly recovered index, before the store turns ready. Every matching
// registered entry is forced to must-revalidate, in memory and — when its
// metadata file is still unmarked — durably via the atomic metadata rewrite.
// It returns the records that must REMAIN on disk: only bases with at least
// one matching entry that could not be durably marked (absent entries and
// durably marked entries satisfy the intent). Entries published after the
// crashed invalidation captured its fence at most lose one conditional
// round-trip here, which is fail-closed, never wrong content.
//
// The caller holds s.mu and the recover gate; the store is not ready yet, so
// no store operation can interleave. The nested journal.mu acquisition is
// the only place s.mu is held while taking journal.mu.
func (s *store) applyInvalidationJournalLocked(records map[string]uint64) map[string]uint64 {
	if len(records) == 0 {
		return records
	}
	unsatisfied := make(map[string]bool)
	for _, entry := range s.index.snapshot() {
		base := entry.Identity.BaseKeyHash
		if _, ok := records[base]; !ok {
			continue
		}
		entry.Freshness.Revalidate = true
		s.index.upsert(entry)
		meta, err := s.readMetadata(entry.Identity)
		if err != nil {
			unsatisfied[base] = true
			continue
		}
		if meta.Identity == entry.Identity && meta.Generation == entry.Generation && !meta.Freshness.Revalidate {
			meta.Freshness.Revalidate = true
			if err := s.rewriteVariantMetadata(entry.Identity, meta); err != nil {
				unsatisfied[base] = true
			}
		}
	}
	remaining := make(map[string]uint64, len(records))
	for base, seq := range records {
		if unsatisfied[base] {
			remaining[base] = seq
		}
	}
	return remaining
}
