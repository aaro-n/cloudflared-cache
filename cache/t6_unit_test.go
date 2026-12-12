package cache

import "testing"

func TestT6FlightGroupRolesAndWake(t *testing.T) {
	g := &flightGroup{flights: make(map[objectIdentity]*flight), limit: 2}
	id := newObjectIdentity([32]byte{0x01}, [32]byte{0x02})

	kind, fl := g.enter(id)
	if kind != flightLeader || fl == nil {
		t.Fatalf("first enter = (%v, %v), want leader", kind, fl)
	}
	k1, f1 := g.enter(id)
	if k1 != flightFollower || f1 == nil {
		t.Fatalf("second enter = (%v, %v), want follower", k1, f1)
	}
	k2, f2 := g.enter(id)
	if k2 != flightFollower || f2 == nil {
		t.Fatalf("third enter = (%v, %v), want follower", k2, f2)
	}
	// limit is 2: the third caller exceeds it and bypasses.
	if k3, f3 := g.enter(id); k3 != flightBypass || f3 != nil {
		t.Fatalf("over-limit enter = (%v, %v), want bypass", k3, f3)
	}

	select {
	case <-f1.done:
		t.Fatal("follower woken before leaderDone")
	default:
	}

	g.leaderDone(id)
	for i, f := range []*flight{f1, f2} {
		select {
		case <-f.done:
		default:
			t.Fatalf("follower %d not woken after leaderDone", i)
		}
	}

	// After completion the slot is free and a new request becomes leader.
	if kind, _ := g.enter(id); kind != flightLeader {
		t.Fatalf("enter after done = %v, want leader", kind)
	}
}

func TestT6FlightGroupWaiterDoneIsInstanceScoped(t *testing.T) {
	g := &flightGroup{flights: make(map[objectIdentity]*flight), limit: 2}
	id := newObjectIdentity([32]byte{0x03}, [32]byte{0x04})
	if kind, _ := g.enter(id); kind != flightLeader {
		t.Fatal("want leader")
	}
	if kind, f := g.enter(id); kind != flightFollower {
		t.Fatal("want follower")
	} else {
		// A stale follower finishing after a replacement flight exists must not
		// decrement the new flight's waiter count.
		g.leaderDone(id)
		if kind, _ := g.enter(id); kind != flightLeader {
			t.Fatal("want new leader")
		}
		if kind, _ := g.enter(id); kind != flightFollower {
			t.Fatal("want follower slot on new flight")
		}
		g.waiterDone(id, f)
		g.mu.Lock()
		waiters := g.flights[id].waiters
		g.mu.Unlock()
		if waiters != 1 {
			t.Fatalf("stale waiterDone changed new flight waiters to %d, want 1", waiters)
		}
	}
}

func TestT6FlightGroupNilIsBypass(t *testing.T) {
	var g *flightGroup
	if kind, f := g.enter(newObjectIdentity([32]byte{1}, [32]byte{2})); kind != flightBypass || f != nil {
		t.Fatalf("nil group enter = (%v, %v), want bypass", kind, f)
	}
	g.leaderDone(objectIdentity{})
	g.waiterDone(objectIdentity{}, nil)
}

func TestT6CeAcceptable(t *testing.T) {
	parse := func(t *testing.T, value string) acceptEncoding {
		t.Helper()
		ae, err := parseAcceptEncoding([]string{value})
		if err != nil {
			t.Fatalf("parse %q: %v", value, err)
		}
		return ae
	}

	tests := []struct {
		name string
		ce   string
		ae   string
		want bool
	}{
		{"identity stored", "", "gzip", true},
		{"explicit identity", "identity", "gzip", true},
		{"matching coding", "gzip", "gzip", true},
		{"subset coding", "br", "gzip, br", true},
		{"missing coding", "br", "gzip", false},
		{"q zero", "gzip", "gzip;q=0", false},
		{"wildcard", "br", "*", true},
		{"wildcard zero", "br", "gzip, *;q=0", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ceAcceptable(tc.ce, parse(t, tc.ae)); got != tc.want {
				t.Fatalf("ceAcceptable(%q, %q) = %v, want %v", tc.ce, tc.ae, got, tc.want)
			}
		})
	}
}
