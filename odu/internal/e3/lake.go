// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e3

import (
	"fmt"
	"sync"
	"time"
)

// Lake is the O-DU's in-memory data lake: the DU-local capture of the
// FAPI boundary that dApp telemetry is served from (the CPU analogue
// of Aerial's in-memory Data Lake DB). cmd/odu records into it from
// the bridge event drain; the E3 agent's service models snapshot it
// per subscription tick. All methods are safe for concurrent use and
// O(1) on the hot path.
type Lake struct {
	mu sync.Mutex

	sfn, slot uint16 // newest FAPI (sfn, slot) folded in
	ulTBs     uint64 // cumulative nFAPI UL transport blocks
	ulTBBytes uint64

	ues     map[uint32]*ueRec
	rnti2ue map[uint16]uint32

	// Recent UL TB payload ring, the pseudo-I/Q source for the CPU
	// acceleration provider. Bounded; newest bytes win.
	tbRing  []byte
	tbStart int
	tbLen   int
}

type ueRec struct {
	crnti        uint16
	ulBytes      uint64
	ulSdus       uint64
	dlBytes      uint64
	dlSdus       uint64
	bsrBytes     uint64
	ulGrantBytes uint64
}

// UETelemetry is one UE's row in a Lake snapshot.
type UETelemetry struct {
	UEID         uint32
	CRNTI        uint16
	ULBytes      uint64
	ULSdus       uint64
	DLBytes      uint64
	DLSdus       uint64
	BSRBytes     uint64
	ULGrantBytes uint64
}

// Snapshot is the point-in-time view a telemetry indication is built
// from.
type Snapshot struct {
	TimestampNs int64
	SFN, Slot   uint16
	ULTBs       uint64
	ULTBBytes   uint64
	UEs         []UETelemetry
}

// NewLake constructs an empty data lake with the deployment-owned UL-TB
// retention capacity. It does not infer a reference-host memory policy.
func NewLake(tbRingBytes int) (*Lake, error) {
	if tbRingBytes <= 0 {
		return nil, fmt.Errorf("e3: UL-TB ring bytes must be greater than zero")
	}
	return &Lake{
		ues:     make(map[uint32]*ueRec),
		rnti2ue: make(map[uint16]uint32),
		tbRing:  make([]byte, tbRingBytes),
	}, nil
}

// RecordULTB folds one nFAPI RX_Data.indication PDU: slot stamp,
// TB counters, and the payload bytes into the pseudo-I/Q ring.
func (l *Lake) RecordULTB(sfn, slot, rnti uint16, tb []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sfn, l.slot = sfn, slot
	l.ulTBs++
	l.ulTBBytes += uint64(len(tb))
	if ue, ok := l.rnti2ue[rnti]; ok {
		_ = ue // per-UE UL DRB accounting happens on RecordULSDU (post-RLC)
	}
	for _, b := range tb {
		l.tbRing[(l.tbStart+l.tbLen)%len(l.tbRing)] = b
		if l.tbLen < len(l.tbRing) {
			l.tbLen++
		} else {
			l.tbStart = (l.tbStart + 1) % len(l.tbRing)
		}
	}
}

// RecordULGrant folds a BSR-driven UL grant (EV_UL_GRANT).
func (l *Lake) RecordULGrant(ueID uint32, grantBytes uint32) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ue(ueID).ulGrantBytes = uint64(grantBytes)
}

// RecordBSR folds a Buffer Status Report backlog estimate.
func (l *Lake) RecordBSR(ueID uint32, bsrBytes uint32) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ue(ueID).bsrBytes = uint64(bsrBytes)
}

// RecordULSDU folds one reassembled UL DRB SDU (EV_UL_SDU).
func (l *Lake) RecordULSDU(ueID uint32, drbID uint8, n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.ue(ueID)
	r.ulBytes += uint64(n)
	r.ulSdus++
}

// RecordDLSDU folds one DL DRB SDU handed to the data path.
func (l *Lake) RecordDLSDU(ueID uint32, drbID uint8, n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.ue(ueID)
	r.dlBytes += uint64(n)
	r.dlSdus++
}

// MapUE binds a DU UE id to its radio C-RNTI (from the F1/MAC
// establish path) so telemetry rows carry both identities.
func (l *Lake) MapUE(ueID uint32, crnti uint16) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ue(ueID).crnti = crnti
	l.rnti2ue[crnti] = ueID
}

// RemoveUE drops a released UE from the lake.
func (l *Lake) RemoveUE(ueID uint32) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if r, ok := l.ues[ueID]; ok {
		delete(l.rnti2ue, r.crnti)
		delete(l.ues, ueID)
	}
}

func (l *Lake) ue(id uint32) *ueRec {
	r, ok := l.ues[id]
	if !ok {
		r = &ueRec{}
		l.ues[id] = r
	}
	return r
}

// TakeSnapshot copies the current lake state, capped at maxUEs rows.
func (l *Lake) TakeSnapshot(maxUEs int) Snapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := Snapshot{
		TimestampNs: time.Now().UnixNano(),
		SFN:         l.sfn,
		Slot:        l.slot,
		ULTBs:       l.ulTBs,
		ULTBBytes:   l.ulTBBytes,
	}
	for id, r := range l.ues {
		if len(s.UEs) >= maxUEs {
			break
		}
		s.UEs = append(s.UEs, UETelemetry{
			UEID:         id,
			CRNTI:        r.crnti,
			ULBytes:      r.ulBytes,
			ULSdus:       r.ulSdus,
			DLBytes:      r.dlBytes,
			DLSdus:       r.dlSdus,
			BSRBytes:     r.bsrBytes,
			ULGrantBytes: r.ulGrantBytes,
		})
	}
	return s
}

// RecentULTB copies the newest captured UL TB bytes into dst and
// returns the count copied plus the (sfn, slot) stamp — the sample
// source contract of the CPU acceleration provider.
func (l *Lake) RecentULTB(dst []byte) (n int, sfn, slot uint16) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n = l.tbLen
	if n > len(dst) {
		n = len(dst)
	}
	// Copy the newest n bytes (end of the logical ring).
	start := (l.tbStart + l.tbLen - n) % len(l.tbRing)
	for i := 0; i < n; i++ {
		dst[i] = l.tbRing[(start+i)%len(l.tbRing)]
	}
	return n, l.sfn, l.slot
}
