// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"sync"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// E2NodeState tracks one accepted E2 Node association from the RIC's
// view. Keyed by sctp.AssocID; the optional GlobalE2NodeID surfaces
// once we've decoded an E2 Setup Request and can identify the peer.
type E2NodeState struct {
	Assoc        sctp.AssocID
	GlobalNodeID string  // human label (eg "00101/12345/7") when known
	RANFunctions []uint16 // accepted RANFunctionIDs after Setup
	Connected    bool    // E2 Setup Response sent
}

// NodeTable holds connected E2 Nodes. Routes inbound PDUs by AssocID
// and lets the RIC iterate live nodes for cross-cutting actions
// (broadcast a subscription, fan out a control request).
type NodeTable struct {
	mu     sync.RWMutex
	byID   map[sctp.AssocID]*E2NodeState
	byName map[string]*E2NodeState
}

func NewNodeTable() *NodeTable {
	return &NodeTable{
		byID:   make(map[sctp.AssocID]*E2NodeState),
		byName: make(map[string]*E2NodeState),
	}
}

// Track registers a freshly-accepted SCTP association — pre-Setup.
func (t *NodeTable) Track(id sctp.AssocID) *E2NodeState {
	t.mu.Lock()
	defer t.mu.Unlock()
	n, ok := t.byID[id]
	if !ok {
		n = &E2NodeState{Assoc: id}
		t.byID[id] = n
	}
	return n
}

// Bind associates a GlobalE2NodeID + accepted-function list with an
// association after E2 Setup Response has been sent.
func (t *NodeTable) Bind(id sctp.AssocID, globalID string, fns []uint16) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n, ok := t.byID[id]
	if !ok {
		n = &E2NodeState{Assoc: id}
		t.byID[id] = n
	}
	n.GlobalNodeID = globalID
	n.RANFunctions = fns
	n.Connected = true
	if globalID != "" {
		t.byName[globalID] = n
	}
}

// UpdateFunctions adds/removes RANFunctionIDs on an existing entry.
// Called from RICServiceUpdate handling.
func (t *NodeTable) UpdateFunctions(id sctp.AssocID, added, removed []uint16) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n, ok := t.byID[id]
	if !ok {
		return
	}
	rem := make(map[uint16]bool, len(removed))
	for _, r := range removed {
		rem[r] = true
	}
	out := n.RANFunctions[:0]
	for _, fn := range n.RANFunctions {
		if !rem[fn] {
			out = append(out, fn)
		}
	}
	for _, fn := range added {
		dup := false
		for _, e := range out {
			if e == fn {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, fn)
		}
	}
	n.RANFunctions = out
}

// Drop removes an association (peer went away).
func (t *NodeTable) Drop(id sctp.AssocID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n, ok := t.byID[id]; ok {
		delete(t.byName, n.GlobalNodeID)
		delete(t.byID, id)
	}
}

// Get returns the entry for an association ID, or nil.
func (t *NodeTable) Get(id sctp.AssocID) *E2NodeState {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if n, ok := t.byID[id]; ok {
		cp := *n
		cp.RANFunctions = append([]uint16(nil), n.RANFunctions...)
		return &cp
	}
	return nil
}

// ByName returns the entry by GlobalE2NodeID, or nil.
func (t *NodeTable) ByName(globalID string) *E2NodeState {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if n, ok := t.byName[globalID]; ok {
		cp := *n
		cp.RANFunctions = append([]uint16(nil), n.RANFunctions...)
		return &cp
	}
	return nil
}

// Snapshot returns a copy of all connected nodes for observability.
func (t *NodeTable) Snapshot() []E2NodeState {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]E2NodeState, 0, len(t.byID))
	for _, n := range t.byID {
		cp := *n
		cp.RANFunctions = append([]uint16(nil), n.RANFunctions...)
		out = append(out, cp)
	}
	return out
}

// Count returns how many nodes are currently tracked.
func (t *NodeTable) Count() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.byID)
}
