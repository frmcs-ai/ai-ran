// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// ueFSM returns the per-UE FSM, lazily creating one on first use.
func (m *Manager) ueFSM(ranUE uint64) *fsm.Machine {
	m.fsmMu.Lock()
	if mc, ok := m.fsms[ranUE]; ok {
		m.fsmMu.Unlock()
		return mc
	}
	mc := newUeMachine(ranUE, m, m.fsmTimers, ngapFSMLogger{m: m, ranUE: ranUE})
	m.fsms[ranUE] = mc
	m.fsmMu.Unlock()
	mc.Start()
	return mc
}

// dropUeFSM stops + removes the per-UE FSM. Called from
// onUeReleased + onUeError once the UE reaches a terminal state.
func (m *Manager) dropUeFSM(ranUE uint64) {
	m.fsmMu.Lock()
	mc, ok := m.fsms[ranUE]
	delete(m.fsms, ranUE)
	m.fsmMu.Unlock()
	if ok {
		mc.Stop()
	}
}

// UeStateFor returns the per-UE FSM state. Falls back to
// UeStateIdle if no FSM exists.
func (m *Manager) UeStateFor(ranUE uint64) UeState {
	m.fsmMu.Lock()
	mc, ok := m.fsms[ranUE]
	m.fsmMu.Unlock()
	if !ok {
		return UeStateIdle
	}
	st, _ := mc.State().(UeState)
	return st
}

// ───── UeEffects implementation ───────────────────────────────────
//
// PDU encode + sctp send happen in the Manager's existing methods
// (HandleInitialContextSetupRequest etc.). The FSM effects are
// no-ops on the send side; the on* callbacks drive bookkeeping.

func (m *Manager) sendInitialUeMessage(uint64) error        { return nil }
func (m *Manager) sendInitialCtxSetupResponse(uint64) error { return nil }
func (m *Manager) sendUeCtxReleaseComplete(uint64) error    { return nil }
func (m *Manager) sendUeCtxModResponse(uint64) error        { return nil }

func (m *Manager) onUeConnected(ranUE uint64) {
	m.ranUELog(ranUE).Infof("[ngap] UE state transition to CONNECTED")
}

func (m *Manager) onUeReleased(ranUE uint64) {
	m.ranUELog(ranUE).Infof("[ngap] UE state transition to RELEASED; context removed")
	m.ues.Remove(ranUE)
	m.dropUeFSM(ranUE)
}

func (m *Manager) onUeError(ranUE uint64, reason string) {
	m.ranUELog(ranUE).Warnf("[ngap] UE state transition to ERROR reason=%s; context dropped", reason)
	m.ues.Remove(ranUE)
	m.dropUeFSM(ranUE)
	if cb := m.fsmErrCB(); cb != nil {
		cb()
	}
}

// SetFSMErrorObserver registers a counter callback bumped each
// time a per-UE FSM lands in ERROR.
func (m *Manager) SetFSMErrorObserver(cb func()) {
	m.fsmErrMu.Lock()
	m.fsmErrObs = cb
	m.fsmErrMu.Unlock()
}

func (m *Manager) fsmErrCB() func() {
	m.fsmErrMu.Lock()
	defer m.fsmErrMu.Unlock()
	return m.fsmErrObs
}

// ngapFSMLogger adapts the package's Logger interface (Infof +
// Warnf + Errorf) to the FSM's UeLogger (Infof + Warnf only).
type ngapFSMLogger struct {
	m     *Manager
	ranUE uint64
}

func (n ngapFSMLogger) Infof(f string, a ...any) { n.m.ranUELog(n.ranUE).Debugf(f, a...) }
func (n ngapFSMLogger) Warnf(f string, a ...any) { n.m.ranUELog(n.ranUE).Warnf(f, a...) }

// dropUEsOnAssocLoss posts EvNgAssocLost for every UE so any
// in-flight procedure cancels its guard timer cleanly.
func (m *Manager) dropUEsOnAssocLoss() {
	ues := m.ues.Snapshot()
	m.log.Warnf("[ngap] association lost; releasing_ues=%d", len(ues))
	for _, c := range ues {
		m.ueFSM(c.ID.RAN).Send(fsm.Event{Type: EvNgAssocLost})
	}
}

// NgUEView is the per-UE row a dashboard can render. State is the
// FSM-driven value; the underlying UEContext.State inline field is
// a coarse mirror.
type NgUEView struct {
	RANID    uint64
	AMFID    uint64
	StreamID uint16
	State    UeState
}

// UEsSnapshot returns the per-UE view enriched with FSM state.
func (m *Manager) UEsSnapshot() []NgUEView {
	raw := m.ues.Snapshot()
	out := make([]NgUEView, 0, len(raw))
	for _, c := range raw {
		out = append(out, NgUEView{
			RANID:    c.ID.RAN,
			AMFID:    c.ID.AMF,
			StreamID: c.StreamID,
			State:    m.UeStateFor(c.ID.RAN),
		})
	}
	return out
}
