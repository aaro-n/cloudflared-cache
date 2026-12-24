package cache

import (
	"sync"
	"time"
)

// defaultMaxFlightWaiters bounds how many followers may queue behind one leader
// for the same object identity. Extra followers bypass the flight and fetch the
// origin directly; they are never answered with 503 (D54).
const defaultMaxFlightWaiters = 256

// flightWaitCap bounds how long a follower blocks on a leader. A leader that is
// not finished by then (for example a slow client still draining the body) must
// not stall its waiters forever; they fall through to their own origin fetch.
const flightWaitCap = 30 * time.Second

// flightWaitTimeout is the runtime wait bound. It equals flightWaitCap in
// production; tests may shorten it to exercise follower timeout deterministically.
var flightWaitTimeout = flightWaitCap

// flightKind is the caller's role for one object identity.
type flightKind int

const (
	flightLeader flightKind = iota
	flightFollower
	flightBypass
)

// flightGroup coalesces concurrent MISSes for the same object identity into a
// single leader. It never carries response data: a follower re-checks the store
// and either serves a HIT or fetches the origin itself (D54 boundary 3).
type flightGroup struct {
	mu      sync.Mutex
	flights map[objectIdentity]*flight
	limit   int
}

type flight struct {
	done    chan struct{}
	waiters int
}

func newFlightGroup() *flightGroup {
	return &flightGroup{flights: make(map[objectIdentity]*flight), limit: defaultMaxFlightWaiters}
}

func (g *flightGroup) waiterLimit() int {
	if g.limit <= 0 {
		return defaultMaxFlightWaiters
	}
	return g.limit
}

// enter returns the caller's role. A follower also receives the flight pointer so
// it releases the exact slot it took, even if the flight was already replaced.
func (g *flightGroup) enter(id objectIdentity) (flightKind, *flight) {
	if g == nil {
		return flightBypass, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.flights == nil {
		g.flights = make(map[objectIdentity]*flight)
	}
	if f := g.flights[id]; f != nil {
		if f.waiters >= g.waiterLimit() {
			return flightBypass, nil
		}
		f.waiters++
		return flightFollower, f
	}
	f := &flight{done: make(chan struct{})}
	g.flights[id] = f
	return flightLeader, f
}

// leaderDone removes the flight and wakes every waiter. It is safe to call if
// the flight has already ended.
func (g *flightGroup) leaderDone(id objectIdentity) {
	if g == nil {
		return
	}
	g.mu.Lock()
	f := g.flights[id]
	if f != nil {
		delete(g.flights, id)
	}
	g.mu.Unlock()
	if f != nil {
		close(f.done)
	}
}

// waiterDone releases one waiter slot on the exact flight the caller joined. It
// never decrements a replacement flight that now occupies the same identity.
func (g *flightGroup) waiterDone(id objectIdentity, f *flight) {
	if g == nil || f == nil {
		return
	}
	g.mu.Lock()
	if g.flights[id] == f && f.waiters > 0 {
		f.waiters--
	}
	g.mu.Unlock()
}
