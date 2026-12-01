// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import (
	"sync"
	"time"
)

// Local TS 38.472 v19.0.0 clause 7 requires support for a multi-homed
// remote SCTP endpoint and permits transport-network redundancy through SCTP
// multi-homing. It does not define an application retry order or failure
// threshold. Those deployment choices are supplied as the ordered
// Config.Remote list and reconnect policy; this table only reports which
// configured candidate the supervisor is using.

// PathState is local observability state, not a 3GPP SCTP state machine: a
// configured candidate is idle, active, or failed on its most recent
// supervisor attempt. Kernel SCTP path state remains kernel-owned.
type PathState uint8

const (
	PathCandidate PathState = iota // idle alternate, not yet tried or reset
	PathActive                     // association currently runs via this path
	PathFailed                     // most recent attempt through this path failed
)

// String makes PathState log/dashboard friendly.
func (s PathState) String() string {
	switch s {
	case PathCandidate:
		return "CANDIDATE"
	case PathActive:
		return "ACTIVE"
	case PathFailed:
		return "FAILED"
	}
	return "?"
}

// PathInfo is the caller-visible snapshot of one configured peer path.
type PathInfo struct {
	Spec       string    // the "ip[,ip...]:port" remote spec
	State      PathState
	Failures   uint64    // cumulative failures through this path
	LastChange time.Time // when State last changed
}

// pathSet is the ordered peer-path table the Client supervisor walks.
// RWMutex-guarded: the supervisor mutates, callers snapshot.
type pathSet struct {
	mu    sync.RWMutex
	specs []string
	state []PathState
	fails []uint64
	stamp []time.Time
	idx   int // index of the path the next dial will use
}

func newPathSet(specs []string) *pathSet {
	p := &pathSet{
		specs: append([]string(nil), specs...),
		state: make([]PathState, len(specs)),
		fails: make([]uint64, len(specs)),
		stamp: make([]time.Time, len(specs)),
	}
	now := time.Now()
	for i := range p.stamp {
		p.stamp[i] = now
	}
	return p
}

func (p *pathSet) size() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.specs)
}

// current returns the index + spec of the path the next dial uses.
func (p *pathSet) current() (int, string) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.specs) == 0 {
		return 0, ""
	}
	return p.idx, p.specs[p.idx]
}

// advance rotates to the next candidate path in configured order. Returns
// true when the rotation
// wrapped back to the first path — i.e. every configured path has
// been tried once in this cycle — which is the supervisor's cue to
// apply reconnect backoff instead of hot-looping.
func (p *pathSet) advance() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.specs) == 0 {
		return true
	}
	p.idx = (p.idx + 1) % len(p.specs)
	return p.idx == 0
}

// markActive flags path i as carrying the association and demotes any
// previously active path to candidate (there is exactly one active
// path per association).
func (p *pathSet) markActive(i int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for j := range p.state {
		if p.state[j] == PathActive {
			p.state[j] = PathCandidate
			p.stamp[j] = now
		}
	}
	if i >= 0 && i < len(p.state) {
		p.state[i] = PathActive
		p.stamp[i] = now
	}
}

// markFailed records a failure on path i (dial error or association
// loss detected by the read/heartbeat machinery).
func (p *pathSet) markFailed(i int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i < 0 || i >= len(p.state) {
		return
	}
	p.state[i] = PathFailed
	p.fails[i]++
	p.stamp[i] = time.Now()
}

// snapshot returns the caller-visible copy of the path table.
func (p *pathSet) snapshot() []PathInfo {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]PathInfo, len(p.specs))
	for i := range p.specs {
		out[i] = PathInfo{
			Spec:       p.specs[i],
			State:      p.state[i],
			Failures:   p.fails[i],
			LastChange: p.stamp[i],
		}
	}
	return out
}
