// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// RRC connection suspension to RRC_INACTIVE (TS 38.331 §5.3.8.3):
// the CU releases the connection with a suspendConfig carrying the
// I-RNTI pair the UE presents in a later RRCResumeRequest, and the
// RAN paging cycle it monitors while INACTIVE (§7.1 UE variables).
package rrc

import (
	runtime "github.com/makemytechnology/asn1go/pkg/runtime"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// BuildSuspendConfig assembles the suspendConfig IE of RRCRelease
// (TS 38.331 §6.2.2, SuspendConfig). fullIRNTI is the 40-bit I-RNTI
// (§6.3.2 I-RNTI-Value) the UE carries in RRCResumeRequest1;
// shortIRNTI is the 24-bit variant for RRCResumeRequest (§6.3.2
// ShortI-RNTI-Value). The caller supplies the operator-selected RAN paging
// cycle and the current AS-security nextHopChainingCount.
func BuildSuspendConfig(fullIRNTI uint64, shortIRNTI uint32, pagingCycle rrcgen.PagingCycle, ncc int64) *rrcgen.SuspendConfig {
	full := make([]byte, 5) // 40 bits, MSB-first (§6.3.2 I-RNTI-Value)
	for i := 0; i < 5; i++ {
		full[i] = byte(fullIRNTI >> uint(32-8*i))
	}
	short := make([]byte, 3) // 24 bits (§6.3.2 ShortI-RNTI-Value)
	for i := 0; i < 3; i++ {
		short[i] = byte(shortIRNTI >> uint(16-8*i))
	}
	return &rrcgen.SuspendConfig{
		FullIRNTI:            rrcgen.IRNTIValue(runtime.BitString{Bytes: full, BitLength: 40}),
		ShortIRNTI:           rrcgen.ShortIRNTIValue(runtime.BitString{Bytes: short, BitLength: 24}),
		RanPagingCycle:       pagingCycle,
		NextHopChainingCount: rrcgen.NextHopChainingCount(ncc),
	}
}

// SetSuspendConfig stages a suspend configuration for the UE; the
// next RRCRelease carries it and clears the pending slot (TS 38.331
// §5.3.8.3 — the UE then enters RRC_INACTIVE instead of RRC_IDLE).
// A nil pointer is ignored.
func (l *StandardLayer) SetSuspendConfig(ueID uint32, sc *rrcgen.SuspendConfig) {
	if sc == nil {
		return
	}
	l.mu.Lock()
	if b, ok := l.bk[ueID]; ok {
		b.suspendCfg = sc
	}
	l.mu.Unlock()
}

// PostF1Released posts EvF1UEContextReleased to the UE's FSM once
// the F1AP UE Context Release completes (TS 38.473 §8.3.3). With
// suspended=true the FSM parks in RRC_INACTIVE (TS 38.331 §5.3.8.3
// — RRCRelease carried suspendConfig); otherwise it settles in
// RRC_IDLE. The per-UE context is kept either way so a later
// RRCResumeRequest can find it.
func (l *StandardLayer) PostF1Released(ueID uint32, suspended bool) {
	m := l.lookupFSM(ueID)
	if m == nil {
		return
	}
	m.Send(fsm.Event{
		Type: EvF1UEContextReleased,
		Data: map[string]any{"suspended": suspended},
	})
}

// OnResumed registers the upper-layer callback fired when a UE
// completes RRC connection resume (TS 38.331 §5.3.13.4). Safe to
// call at any time; the last registration wins.
func (l *StandardLayer) OnResumed(fn func(ueID uint32)) {
	l.resumeMu.Lock()
	l.onResumed = fn
	l.resumeMu.Unlock()
}
