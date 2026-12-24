package cache

import (
	"sync"
	"time"
)

// indexKey identifies one variant object. Base and variant hashes already carry
// their own version spaces; the index never compares raw URLs or headers.
type indexKey struct {
	BaseKeyHash string
	VariantHash string
}

func indexKeyFor(id objectIdentity) indexKey {
	return indexKey{BaseKeyHash: id.BaseKeyHash, VariantHash: id.VariantHash}
}

// indexEntry is the in-memory view of one durable object. The index is not an
// authoritative data source: it is rebuilt from disk by recovery.
type indexEntry struct {
	Identity       objectIdentity
	Generation     uint64
	Revision       uint64
	Status         int
	BodyLength     int64
	MetadataLength int64
	Freshness      storedFreshness
	LastAccess     time.Time
}

// serviceable mirrors storedMetadata.serviceable. A zero deadline is never
// serviceable, so an incomplete snapshot cannot be treated as fresh.
func (e indexEntry) serviceable(now time.Time) bool {
	return !e.Freshness.Revalidate &&
		!e.Freshness.FreshUntil.IsZero() &&
		now.Before(e.Freshness.FreshUntil)
}

// storeIndex is a single map guarded by a read/write mutex. Sharding is an
// implementation detail and is intentionally not part of the T4 contract.
type storeIndex struct {
	mu      sync.RWMutex
	entries map[indexKey]indexEntry
}

func newStoreIndex() *storeIndex {
	return &storeIndex{entries: make(map[indexKey]indexEntry)}
}

func (i *storeIndex) upsert(entry indexEntry) {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.entries == nil {
		i.entries = make(map[indexKey]indexEntry)
	}
	i.entries[indexKeyFor(entry.Identity)] = entry
}

func (i *storeIndex) lookup(id objectIdentity) (indexEntry, bool) {
	if i == nil {
		return indexEntry{}, false
	}
	i.mu.RLock()
	defer i.mu.RUnlock()
	entry, ok := i.entries[indexKeyFor(id)]
	return entry, ok
}

func (i *storeIndex) hasKey(key indexKey) bool {
	if i == nil {
		return false
	}
	i.mu.RLock()
	defer i.mu.RUnlock()
	_, ok := i.entries[key]
	return ok
}

func (i *storeIndex) len() int {
	if i == nil {
		return 0
	}
	i.mu.RLock()
	defer i.mu.RUnlock()
	return len(i.entries)
}

// remove deletes one variant and returns the entry that was present.
func (i *storeIndex) remove(id objectIdentity) (indexEntry, bool) {
	if i == nil {
		return indexEntry{}, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	key := indexKeyFor(id)
	entry, ok := i.entries[key]
	if ok {
		delete(i.entries, key)
	}
	return entry, ok
}

// snapshot returns a stable copy of the current entries for rebuilding
// per-key generation fences after recovery.
func (i *storeIndex) snapshot() []indexEntry {
	if i == nil {
		return nil
	}
	i.mu.RLock()
	defer i.mu.RUnlock()
	entries := make([]indexEntry, 0, len(i.entries))
	for _, entry := range i.entries {
		entries = append(entries, entry)
	}
	return entries
}
