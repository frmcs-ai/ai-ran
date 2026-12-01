// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// hoKey is the table key for the per-UE handover FSM. The pair
// (source XnAP UE ID, target XnAP UE ID) uniquely identifies one
// handover instance; while the source has only its own ID
// pre-Ack, target=0 is a sentinel that gets rewritten when the
// target allocates its ID. The dispatcher in hofsm.go writes both
// once Ack arrives.
type hoKey struct {
	src int64
	tgt int64
}

// HOFlowSnapshot is the URLLC snapshot the source side captures
// when initiating handover preparation. The target side reads it
// from the HandoverRequest IE catalogue (PDCP duplication active +
// flow-level URLLC affinity).
//
// TS 38.423 clause 8.2 handover flow preservation: a dedicated FlowConfig variant for
// XnAP rather than depending on ocu/internal/e1ap.FlowConfig keeps
// the package import-light.
type HOFlowSnapshot struct {
	FiveQI               uint8
	URLLC                bool
	PDCPDuplication      bool
	ARPPriority          uint8
	PreemptCapability    bool
	PreemptVulnerability bool
}

// hoFSM returns the per-UE handover FSM, lazily creating one on
// first use.
func (p *Peer) hoFSM(srcID, tgtID int64) *fsm.Machine {
	p.hoFSMMu.Lock()
	if p.hoFSMs == nil {
		p.hoFSMs = make(map[hoKey]*fsm.Machine)
	}
	k := hoKey{src: srcID, tgt: tgtID}
	if mc, ok := p.hoFSMs[k]; ok {
		p.hoFSMMu.Unlock()
		return mc
	}
	mc := newHOMachine(srcID, tgtID, p, p.hoFSMTimers, peerHOLogger{p})
	p.hoFSMs[k] = mc
	p.hoFSMMu.Unlock()
	mc.Start()
	return mc
}

// rekeyHOFSM transfers an entry from (src, 0) to (src, tgt) once
// the target allocates its XnAP UE ID. Called from the source side
// when HandoverRequestAcknowledge arrives.
func (p *Peer) rekeyHOFSM(srcID, tgtID int64) {
	p.hoFSMMu.Lock()
	defer p.hoFSMMu.Unlock()
	if p.hoFSMs == nil {
		return
	}
	from := hoKey{src: srcID, tgt: 0}
	mc, ok := p.hoFSMs[from]
	if !ok {
		return
	}
	delete(p.hoFSMs, from)
	p.hoFSMs[hoKey{src: srcID, tgt: tgtID}] = mc
}

func (p *Peer) dropHOFSM(srcID, tgtID int64) {
	p.hoFSMMu.Lock()
	mc, ok := p.hoFSMs[hoKey{src: srcID, tgt: tgtID}]
	delete(p.hoFSMs, hoKey{src: srcID, tgt: tgtID})
	p.hoFSMMu.Unlock()
	if ok {
		mc.Stop()
	}
}

// HOStateFor returns the FSM state for a given UE pair. Falls back
// to HOStateIdle if no FSM exists.
func (p *Peer) HOStateFor(srcID, tgtID int64) HOState {
	p.hoFSMMu.Lock()
	mc, ok := p.hoFSMs[hoKey{src: srcID, tgt: tgtID}]
	p.hoFSMMu.Unlock()
	if !ok {
		return HOStateIdle
	}
	st, _ := mc.State().(HOState)
	return st
}

// ───── HOEffects implementation ───────────────────────────────────

func (p *Peer) onHandoverCompleted(srcID, tgtID int64) {
	p.log.Infof("[xnap-%s] handover COMPLETED src=%d tgt=%d", p.cfg.Name, srcID, tgtID)
	p.dropHOFSM(srcID, tgtID)
	p.releaseHOFlow(srcID)
	if cb := p.hoObservers().success; cb != nil {
		cb()
	}
}

func (p *Peer) onHandoverCancelled(srcID, tgtID int64, reason string) {
	p.log.Warnf("[xnap-%s] handover CANCELLED src=%d tgt=%d reason=%s",
		p.cfg.Name, srcID, tgtID, reason)
	p.dropHOFSM(srcID, tgtID)
	p.releaseHOFlow(srcID)
	if cb := p.hoObservers().cancel; cb != nil {
		cb()
	}
}

func (p *Peer) onHandoverError(srcID, tgtID int64, reason string) {
	p.log.Warnf("[xnap-%s] handover ERROR src=%d tgt=%d reason=%s",
		p.cfg.Name, srcID, tgtID, reason)
	p.dropHOFSM(srcID, tgtID)
	p.releaseHOFlow(srcID)
	if cb := p.hoObservers().fail; cb != nil {
		cb()
	}
}

// HOObservers is the upper-layer registration for handover
// counters. main.go wires these to cpCounters.OnHO* helpers.
type HOObservers struct {
	attempt func()
	success func()
	fail    func()
	cancel  func()
}

// SetHOObservers installs counter / log hooks. Safe to call before
// Start. Subsequent calls overwrite the prior set.
func (p *Peer) SetHOObservers(attempt, success, fail, cancel func()) {
	p.hoObsMu.Lock()
	p.hoObs = HOObservers{attempt: attempt, success: success, fail: fail, cancel: cancel}
	p.hoObsMu.Unlock()
}

func (p *Peer) hoObservers() HOObservers {
	p.hoObsMu.Lock()
	defer p.hoObsMu.Unlock()
	return p.hoObs
}

// ───── URLLC flow snapshot bookkeeping ────────────────────────────

// StageHOFlow records the URLLC posture the source side wants
// carried across handover. Called from the orchestrator before it
// initiates HandoverRequestSend; the source side may consult the
// snapshot when building the HandoverRequest IEs and the target
// side reads it when adopting the UE.
func (p *Peer) StageHOFlow(srcID int64, snap HOFlowSnapshot) {
	p.hoFSMMu.Lock()
	if p.hoFlows == nil {
		p.hoFlows = make(map[int64]HOFlowSnapshot)
	}
	p.hoFlows[srcID] = snap
	p.hoFSMMu.Unlock()
}

// HOFlowFor returns the URLLC snapshot for a UE, if staged.
func (p *Peer) HOFlowFor(srcID int64) (HOFlowSnapshot, bool) {
	p.hoFSMMu.Lock()
	defer p.hoFSMMu.Unlock()
	snap, ok := p.hoFlows[srcID]
	return snap, ok
}

func (p *Peer) releaseHOFlow(srcID int64) {
	p.hoFSMMu.Lock()
	delete(p.hoFlows, srcID)
	p.hoFSMMu.Unlock()
}

// peerHOLogger adapts the package Logger to the FSM HOLogger.
type peerHOLogger struct{ p *Peer }

func (l peerHOLogger) Infof(f string, a ...any) { l.p.log.Infof(f, a...) }
func (l peerHOLogger) Warnf(f string, a ...any) { l.p.log.Warnf(f, a...) }

// HOView is the per-UE row a dashboard can render.
type HOView struct {
	SrcXnUEID int64
	TgtXnUEID int64
	State     HOState
	URLLC     bool
}

// HandoversSnapshot returns the per-handover view enriched with
// FSM state + URLLC affinity for the staged flow snapshot.
func (p *Peer) HandoversSnapshot() []HOView {
	p.hoFSMMu.Lock()
	defer p.hoFSMMu.Unlock()
	out := make([]HOView, 0, len(p.hoFSMs))
	for k, mc := range p.hoFSMs {
		st, _ := mc.State().(HOState)
		snap, urllc := p.hoFlows[k.src], false
		urllc = snap.URLLC
		out = append(out, HOView{
			SrcXnUEID: k.src,
			TgtXnUEID: k.tgt,
			State:     st,
			URLLC:     urllc,
		})
	}
	return out
}

// errNoHandover indicates the dispatcher couldn't find an FSM for
// the requested (src, tgt) pair — typically a duplicate / out-of-
// order PDU.
var errNoHandover = fmt.Errorf("xnap: no handover FSM for given UE pair")
