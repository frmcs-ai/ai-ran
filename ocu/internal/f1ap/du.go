// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"sync"
	"sync/atomic"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// DUState describes one DU connected via F1. Built up by F1 Setup
// and tracked for the lifetime of the SCTP association.
type DUState struct {
	Assoc       sctp.AssocID
	GNBDUID     uint64
	GNBDUName   string
	ServedCells int  // number of served-cell entries advertised
	Connected   bool // F1 Setup Response sent
}

// DUTable holds connected DUs keyed by SCTP association.
type DUTable struct {
	mu      sync.RWMutex
	byAssoc map[sctp.AssocID]*DUState
	byDUID  map[uint64]*DUState
}

func newDUTable() *DUTable {
	return &DUTable{
		byAssoc: make(map[sctp.AssocID]*DUState),
		byDUID:  make(map[uint64]*DUState),
	}
}

func (t *DUTable) Track(id sctp.AssocID) *DUState {
	t.mu.Lock()
	defer t.mu.Unlock()
	d, ok := t.byAssoc[id]
	if !ok {
		d = &DUState{Assoc: id}
		t.byAssoc[id] = d
	}
	return d
}

func (t *DUTable) Bind(id sctp.AssocID, duID uint64, name string, served int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	d, ok := t.byAssoc[id]
	if !ok {
		d = &DUState{Assoc: id}
		t.byAssoc[id] = d
	}
	d.GNBDUID = duID
	d.GNBDUName = name
	d.ServedCells = served
	d.Connected = true
	if duID != 0 {
		t.byDUID[duID] = d
	}
}

func (t *DUTable) Drop(id sctp.AssocID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if d, ok := t.byAssoc[id]; ok {
		delete(t.byDUID, d.GNBDUID)
		delete(t.byAssoc, id)
	}
}

func (t *DUTable) Get(id sctp.AssocID) *DUState {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if d, ok := t.byAssoc[id]; ok {
		cp := *d
		return &cp
	}
	return nil
}

func (t *DUTable) ByDUID(id uint64) *DUState {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if d, ok := t.byDUID[id]; ok {
		cp := *d
		return &cp
	}
	return nil
}

func (t *DUTable) Snapshot() []DUState {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]DUState, 0, len(t.byAssoc))
	for _, d := range t.byAssoc {
		out = append(out, *d)
	}
	return out
}

func (t *DUTable) Count() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.byAssoc)
}

// ───── UE catalogue (CU side) ─────────────────────────────────────

// UEID is one F1AP UE identity. The CU side allocates GNBCUUEF1APIDs;
// the DU's GNBDUUEF1APID arrives in inbound IEs and is stored as the
// peer-side identifier.
type UEID uint32

// UEContext is the per-UE state the CU side keeps about an F1
// connection.
type UEContext struct {
	logCRNTI *uint16      // observed Initial UL identity; diagnostic only, never inferred from an F1AP ID
	CUUE     UEID         // GNBCUUEF1APID assigned by us
	DUUE     UEID         // GNBDUUEF1APID assigned by the DU
	Assoc    sctp.AssocID // which DU this UE lives on
	StreamID uint16       // SCTP stream the DU bound for UE-associated traffic
	State    uint8

	// Category is observational metadata only. The current producer projects
	// the explicitly signalled standardized SST from local TS 23.501 v19.8.0
	// table 5.15.2.2-1; it is never used to select protocol behaviour.
	Category UECategory

	// DRXCycleMs is the explicitly supplied long DRX cycle for this UE
	// (TS 38.331 v19.3.0 clause 6.3.2 DRX-Config). The category does not
	// select a cycle; the value must originate in signalled or local policy.
	DRXCycleMs uint32
}

// UECategory is an observational projection of an explicitly signalled
// standardized S-NSSAI SST. Unknown is the zero value so an unpopulated record
// cannot silently become eMBB. RedCap is intentionally absent: local TS 38.331
// v19.3.0 defines it through decoded UE capability ASN.1 fields, which this
// table does not receive.
type UECategory uint8

const (
	UECategoryUnknown UECategory = iota
	UECategoryEMBB
	UECategoryURLLC
	UECategoryMIoT
)

// String implements fmt.Stringer.
func (c UECategory) String() string {
	switch c {
	case UECategoryUnknown:
		return "unknown"
	case UECategoryEMBB:
		return "eMBB"
	case UECategoryURLLC:
		return "URLLC"
	case UECategoryMIoT:
		return "MIoT"
	}
	return "?"
}

const (
	UECtxIdle uint8 = iota
	UECtxSetupSent
	UECtxConfigured
	UECtxModifying
	UECtxReleasing
)

// UETable is the per-Manager UE catalogue, indexed both by our own
// CU-side ID and by (assoc, DU-side ID) which is how inbound PDUs
// arrive.
type UETable struct {
	mu       sync.RWMutex
	byCU     map[UEID]*UEContext
	byDUKey  map[duKey]*UEContext
	nextCUID uint32
}

type duKey struct {
	Assoc sctp.AssocID
	DUUE  UEID
}

func newUETable() *UETable {
	return &UETable{
		byCU:    make(map[UEID]*UEContext),
		byDUKey: make(map[duKey]*UEContext),
	}
}

// AllocateCUUEID returns a fresh monotonic GNBCUUEF1APID. Not reused
// for the lifetime of the table.
func (t *UETable) AllocateCUUEID() UEID {
	return UEID(atomic.AddUint32(&t.nextCUID, 1))
}

func (t *UETable) Insert(c *UEContext) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.byCU[c.CUUE]; ok {
		return false
	}
	t.byCU[c.CUUE] = c
	if c.DUUE != 0 {
		t.byDUKey[duKey{c.Assoc, c.DUUE}] = c
	}
	return true
}

func (t *UETable) BindDUID(cuID UEID, duID UEID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	c, ok := t.byCU[cuID]
	if !ok {
		return false
	}
	c.DUUE = duID
	t.byDUKey[duKey{c.Assoc, duID}] = c
	return true
}

func (t *UETable) Get(cuID UEID) *UEContext {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.byCU[cuID]
}

func (t *UETable) ByDU(assoc sctp.AssocID, duID UEID) *UEContext {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.byDUKey[duKey{assoc, duID}]
}

func (t *UETable) Remove(cuID UEID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c, ok := t.byCU[cuID]; ok {
		delete(t.byDUKey, duKey{c.Assoc, c.DUUE})
		delete(t.byCU, cuID)
	}
}

func (t *UETable) Snapshot() []UEContext {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]UEContext, 0, len(t.byCU))
	for _, c := range t.byCU {
		out = append(out, *c)
	}
	return out
}

func (t *UETable) Count() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.byCU)
}
