// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// bearerFSM returns the per-bearer FSM, lazily creating one on
// first use.
func (m *Manager) bearerFSM(cucp UEID) *fsm.Machine {
	m.bearerFSMMu.Lock()
	if mc, ok := m.bearerFSMs[cucp]; ok {
		m.bearerFSMMu.Unlock()
		return mc
	}
	mc := newBearerMachine(cucp, m, m.bearerTimers, e1apFSMLogger{m: m, cucp: cucp})
	m.bearerFSMs[cucp] = mc
	m.bearerFSMMu.Unlock()
	mc.Start()
	return mc
}

// dropBearerFSM stops + removes the per-bearer FSM.
func (m *Manager) dropBearerFSM(cucp UEID) {
	m.bearerFSMMu.Lock()
	mc, ok := m.bearerFSMs[cucp]
	delete(m.bearerFSMs, cucp)
	m.bearerFSMMu.Unlock()
	if ok {
		mc.Stop()
	}
}

// BearerStateFor returns the per-bearer FSM state. Falls back to
// BearerStateIdle if no FSM exists.
func (m *Manager) BearerStateFor(cucp UEID) BearerState {
	m.bearerFSMMu.Lock()
	mc, ok := m.bearerFSMs[cucp]
	m.bearerFSMMu.Unlock()
	if !ok {
		return BearerStateIdle
	}
	st, _ := mc.State().(BearerState)
	return st
}

// ───── BearerEffects implementation ───────────────────────────────
//
// PDU encode + send happen in the Manager's existing send*Request
// methods. The FSM effects are no-ops on the send side; the on*
// callbacks drive bookkeeping.

func (m *Manager) sendBearerSetupRequest(UEID) error   { return nil }
func (m *Manager) sendBearerModRequest(UEID) error     { return nil }
func (m *Manager) sendBearerReleaseCommand(UEID) error { return nil }

func (m *Manager) onBearerActive(cucp UEID) {
	m.e1BearerLog(cucp, 0).Infof("[e1ap] bearer state transition to ACTIVE")
}

func (m *Manager) onBearerReleased(cucp UEID) {
	m.e1BearerLog(cucp, 0).Infof("[e1ap] bearer state transition to RELEASED; context removed")
	m.bearers.Remove(cucp)
	m.dropBearerFSM(cucp)
	if cb := m.releaseHook(); cb != nil {
		cb(cucp)
	}
}

func (m *Manager) onBearerError(cucp UEID, reason string) {
	m.e1BearerLog(cucp, 0).Warnf("[e1ap] bearer state transition to ERROR reason=%s; context dropped", reason)
	m.bearers.Remove(cucp)
	m.dropBearerFSM(cucp)
	if cb := m.releaseHook(); cb != nil {
		cb(cucp)
	}
	if cb := m.fsmErrCB(); cb != nil {
		cb()
	}
}

// SetFSMErrorObserver registers a counter callback bumped each
// time a per-bearer FSM lands in ERROR.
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

// OnBearerReleased registers a callback fired after a bearer FSM
// transitions to RELEASED or ERROR. Used by upper layers (the
// orchestrator) to clean up per-UE state like PDCP duplication
// policy entries that were pre-armed for URLLC.
func (m *Manager) OnBearerReleased(cb func(UEID)) {
	m.releaseMu.Lock()
	m.releaseCB = cb
	m.releaseMu.Unlock()
}

func (m *Manager) releaseHook() func(UEID) {
	m.releaseMu.Lock()
	defer m.releaseMu.Unlock()
	return m.releaseCB
}

// e1apFSMLogger adapts the package Logger to the FSM BearerLogger.
type e1apFSMLogger struct {
	m    *Manager
	cucp UEID
}

func (l e1apFSMLogger) Infof(f string, a ...any) { l.m.e1BearerLog(l.cucp, 0).Debugf(f, a...) }
func (l e1apFSMLogger) Warnf(f string, a ...any) { l.m.e1BearerLog(l.cucp, 0).Warnf(f, a...) }

// BearerView is the per-bearer row a dashboard can render. State
// is the FSM-driven value; the underlying BearerContext.State
// inline field is a coarse mirror.
type BearerView struct {
	CUCPUEID UEID
	CUUPUEID UEID
	State    BearerState
}

// dropBearersOnAssocLoss posts EvE1AssocLost for every bearer so
// any in-flight procedure cancels its guard timer cleanly.
func (m *Manager) dropBearersOnAssocLoss() {
	for _, b := range m.bearers.snapshot() {
		m.bearerFSM(b.CUCPUEID).Send(fsm.Event{Type: EvE1AssocLost})
	}
}

// BearersSnapshot returns the per-bearer view enriched with FSM
// state. Use this instead of BearerTable.snapshot when rendering
// dashboards.
func (m *Manager) BearersSnapshot() []BearerView {
	raw := m.bearers.snapshot()
	out := make([]BearerView, 0, len(raw))
	for _, b := range raw {
		out = append(out, BearerView{
			CUCPUEID: b.CUCPUEID,
			CUUPUEID: b.CUUPUEID,
			State:    m.BearerStateFor(b.CUCPUEID),
		})
	}
	return out
}
