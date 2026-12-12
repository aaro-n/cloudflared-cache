package cache

import (
	"testing"
	"time"
)

func TestT4CIndexUpsertLookup(t *testing.T) {
	index := newStoreIndex()
	if got := index.len(); got != 0 {
		t.Fatalf("empty index len = %d", got)
	}

	id := t4cIdentityN(1)
	entry := indexEntry{
		Identity:   id,
		Generation: 1,
		BodyLength: 5,
		LastAccess: t4cNow,
		Freshness:  storedFreshness{FreshUntil: t4cNow.Add(time.Minute)},
	}
	index.upsert(entry)

	got, ok := index.lookup(id)
	if !ok {
		t.Fatal("entry not found after upsert")
	}
	if got.Generation != 1 || got.BodyLength != 5 {
		t.Fatalf("entry = %+v", got)
	}
	if _, ok := index.lookup(t4cIdentityN(2)); ok {
		t.Fatal("unexpected entry for a different identity")
	}

	entry.Generation = 2
	entry.BodyLength = 7
	index.upsert(entry)

	got, ok = index.lookup(id)
	if !ok || got.Generation != 2 || got.BodyLength != 7 {
		t.Fatalf("replaced entry = %+v ok=%v", got, ok)
	}
	if got := index.len(); got != 1 {
		t.Fatalf("index len after replace = %d", got)
	}
}

func TestT4CIndexEntryServiceable(t *testing.T) {
	stale := indexEntry{Freshness: storedFreshness{FreshUntil: t4cNow.Add(-time.Minute)}}
	if stale.serviceable(t4cNow) {
		t.Fatal("expired entry must not be serviceable")
	}
	fresh := indexEntry{Freshness: storedFreshness{FreshUntil: t4cNow.Add(time.Minute)}}
	if !fresh.serviceable(t4cNow) {
		t.Fatal("future FreshUntil must be serviceable")
	}
	noDeadline := indexEntry{}
	if noDeadline.serviceable(t4cNow) {
		t.Fatal("zero FreshUntil must not be serviceable")
	}
	revalidate := indexEntry{
		Freshness: storedFreshness{
			FreshUntil: t4cNow.Add(time.Minute),
			Revalidate: true,
		},
	}
	if revalidate.serviceable(t4cNow) {
		t.Fatal("revalidate entry must not be serviceable without validation")
	}
}

func TestT4CIndexNilSafe(t *testing.T) {
	var index *storeIndex
	if got := index.len(); got != 0 {
		t.Fatalf("nil index len = %d", got)
	}
	if _, ok := index.lookup(t4cIdentityN(1)); ok {
		t.Fatal("nil index returned an entry")
	}
	index.upsert(indexEntry{Identity: t4cIdentityN(1), Generation: 1})
}
