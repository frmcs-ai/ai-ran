// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	"sync"
)

// DCContext is one dual-connectivity UE the SN holds for an MN.
// TS 38.423 §9.2.3.16/§9.2.3.17: the MN and SN each allocate an
// NG-RAN-node UE XnAP ID; the pair correlates every subsequent DC
// procedure (modification, release) for that UE across Xn.
type DCContext struct {
	MNUEID uint32 // MN-allocated NG-RAN node UE XnAP ID
	SNUEID uint32 // SN-allocated NG-RAN node UE XnAP ID

	// AdmittedSessions are the PDU session IDs the SN admitted at
	// addition (§8.3.1); later modification/release procedures name
	// these to add or drop sessions on this DC leg.
	AdmittedSessions []uint8
}

// dcTable tracks DC UE contexts on the SN side, keyed by the
// SN-allocated UE XnAP ID (what inbound modification/release name)
// with a reverse index by MN UE XnAP ID.
type dcTable struct {
	mu     sync.Mutex
	bySN   map[uint32]*DCContext
	byMN   map[uint32]*DCContext
}

func newDCTable() *dcTable {
	return &dcTable{
		bySN: make(map[uint32]*DCContext),
		byMN: make(map[uint32]*DCContext),
	}
}

func (t *dcTable) add(c *DCContext) {
	t.mu.Lock()
	t.bySN[c.SNUEID] = c
	t.byMN[c.MNUEID] = c
	t.mu.Unlock()
}

// getBySN returns the context for an SN UE XnAP ID, or nil.
func (t *dcTable) getBySN(sn uint32) *DCContext {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.bySN[sn]
}

// dropBySN removes and returns the context for an SN UE XnAP ID.
func (t *dcTable) dropBySN(sn uint32) *DCContext {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.bySN[sn]
	if c != nil {
		delete(t.bySN, c.SNUEID)
		delete(t.byMN, c.MNUEID)
	}
	return c
}

func (t *dcTable) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.bySN)
}
