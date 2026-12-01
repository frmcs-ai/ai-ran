// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// ueFSM returns the per-UE FSM, lazily creating one on first use.
func (m *Manager) ueFSM(duUE UEID) *fsm.Machine {
	m.ueFSMMu.Lock()
	if mc, ok := m.ueFSMs[duUE]; ok {
		m.ueFSMMu.Unlock()
		return mc
	}
	mc := newUeMachine(uint32(duUE), m, m.ueFSMTimers, m.ueFSMQueue, duFSMLogger{m})
	m.ueFSMs[duUE] = mc
	m.ueFSMMu.Unlock()
	mc.Start()
	return mc
}

// dropUeFSM stops + removes the per-UE FSM.
func (m *Manager) dropUeFSM(duUE UEID) {
	m.ueFSMMu.Lock()
	mc, ok := m.ueFSMs[duUE]
	delete(m.ueFSMs, duUE)
	m.ueFSMMu.Unlock()
	if ok {
		mc.Stop()
	}
}

// UeStateFor returns the per-UE FSM state. Falls back to
// UeStateIdle if no FSM exists.
func (m *Manager) UeStateFor(duUE UEID) UeState {
	m.ueFSMMu.Lock()
	mc, ok := m.ueFSMs[duUE]
	m.ueFSMMu.Unlock()
	if !ok {
		return UeStateIdle
	}
	st, _ := mc.State().(UeState)
	return st
}

// ───── UeEffects implementation ───────────────────────────────────

func (m *Manager) sendInitialULRRC(uint32) error         { return nil }
func (m *Manager) sendUeCtxSetupResponse(uint32) error   { return nil }
func (m *Manager) sendUeCtxReleaseComplete(uint32) error { return nil }
func (m *Manager) sendUeCtxModResponse(uint32) error     { return nil }

func (m *Manager) onUeConfigured(duUE uint32) {
	m.log.Infof("[f1ap] UE %d → CONFIGURED", duUE)
}

func (m *Manager) onUeReleased(duUE uint32) {
	id := UEID(duUE)
	m.ues.Remove(id)
	m.dropUeFSM(id)
}

func (m *Manager) onUeError(duUE uint32, reason string) {
	id := UEID(duUE)
	m.log.Warnf("[f1ap] UE %d → ERROR (%s); dropping", duUE, reason)
	m.ues.Remove(id)
	m.dropUeFSM(id)
}

// duFSMLogger adapts the Logger interface to the FSM UeLogger.
type duFSMLogger struct{ m *Manager }

func (l duFSMLogger) Infof(f string, a ...any) { l.m.log.Infof(f, a...) }
func (l duFSMLogger) Warnf(f string, a ...any) { l.m.log.Warnf(f, a...) }

// dropUEsOnAssocLoss posts EvF1AssocLost for every UE so any
// in-flight procedure cancels its guard timer cleanly.
func (m *Manager) dropUEsOnAssocLoss() {
	for _, u := range m.ues.Snapshot() {
		m.ueFSM(u.UEID).Send(fsm.Event{Type: EvF1AssocLost})
	}
}

// UEView is the per-UE row a dashboard can render. State is the
// FSM-driven value.
type UEView struct {
	UEID     UEID
	StreamID uint16
	State    UeState
}

// UEsSnapshot returns the per-UE view enriched with FSM state.
func (m *Manager) UEsSnapshot() []UEView {
	raw := m.ues.Snapshot()
	out := make([]UEView, 0, len(raw))
	for _, u := range raw {
		out = append(out, UEView{
			UEID:     u.UEID,
			StreamID: u.StreamID,
			State:    m.UeStateFor(u.UEID),
		})
	}
	return out
}
