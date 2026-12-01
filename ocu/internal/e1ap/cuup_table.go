// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"sync"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// CUUP is one connected gNB-CU-UP peer as seen by the CU-CP E1
// server. TS 37.483 §9.2.1.4 makes gNB-CU-UP ID mandatory and Name
// optional in the Setup Request; §9.3.1.15 says the ID uniquely
// identifies the gNB-CU-UP at least within a gNB-CU-CP. The SCTP
// association is how we reach it, so the Manager keys records by
// association rather than collapsing to a single peer.
type CUUP struct {
	Assoc sctp.AssocID
	ID    uint64 // gNB-CU-UP ID (TS 37.483 §9.3.1.15)
	Name  string // gNB-CU-UP Name (optional)
}

// CUUPTable tracks the CU-UPs whose E1 associations are up. RWMutex-
// guarded like the other E1 tables.
type CUUPTable struct {
	mu      sync.RWMutex
	byAssoc map[sctp.AssocID]*CUUP
}

func newCUUPTable() *CUUPTable {
	return &CUUPTable{byAssoc: make(map[sctp.AssocID]*CUUP)}
}

// Register records (or refreshes) a CU-UP against its association —
// called when its GNBCUUPE1SetupRequest completes.
func (t *CUUPTable) Register(c *CUUP) {
	t.mu.Lock()
	t.byAssoc[c.Assoc] = c
	t.mu.Unlock()
}

// Drop removes the CU-UP for assoc and returns it (nil if absent).
func (t *CUUPTable) Drop(assoc sctp.AssocID) *CUUP {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.byAssoc[assoc]
	delete(t.byAssoc, assoc)
	return c
}

// Get returns the CU-UP for assoc, or nil.
func (t *CUUPTable) Get(assoc sctp.AssocID) *CUUP {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.byAssoc[assoc]
}

// FindByID returns the CU-UP with the given gNB-CU-UP ID, or nil.
func (t *CUUPTable) FindByID(id uint64) *CUUP {
	t.mu.RLock()
	defer t.mu.RUnlock()
	for _, c := range t.byAssoc {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// Sole returns the single connected CU-UP when exactly one is up, so
// the common single-CU-UP deployment needs no explicit routing.
// Returns (nil,false) when zero or more than one are connected.
func (t *CUUPTable) Sole() (*CUUP, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if len(t.byAssoc) != 1 {
		return nil, false
	}
	for _, c := range t.byAssoc {
		return c, true
	}
	return nil, false
}

// Count reports the number of connected CU-UPs.
func (t *CUUPTable) Count() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.byAssoc)
}

// Snapshot returns a copy of the connected CU-UPs for observability.
func (t *CUUPTable) Snapshot() []CUUP {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]CUUP, 0, len(t.byAssoc))
	for _, c := range t.byAssoc {
		out = append(out, *c)
	}
	return out
}
