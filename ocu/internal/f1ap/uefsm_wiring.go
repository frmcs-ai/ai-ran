// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// ueFSM returns the per-UE FSM, lazily creating one on first use.
// Safe to call from any goroutine.
func (m *Manager) ueFSM(cuUE UEID) *fsm.Machine {
	m.fsmMu.Lock()
	if mc, ok := m.fsms[cuUE]; ok {
		m.fsmMu.Unlock()
		return mc
	}
	mc := newUeMachine(uint32(cuUE), m, m.fsmTimers, f1FSMLogger{log: m.ueLog(cuUE)})
	m.fsms[cuUE] = mc
	m.fsmMu.Unlock()
	mc.Start()
	return mc
}

type f1FSMLogger struct{ log logpkg.Logger }

func (l f1FSMLogger) Infof(format string, args ...any) { l.log.Debugf(format, args...) }
func (l f1FSMLogger) Warnf(format string, args ...any) { l.log.Warnf(format, args...) }

// dropUeFSM stops + removes the FSM for a given UE. Called from
// onUeReleased + onUeError once the UE has reached a terminal state.
func (m *Manager) dropUeFSM(cuUE UEID) {
	m.fsmMu.Lock()
	mc, ok := m.fsms[cuUE]
	delete(m.fsms, cuUE)
	m.fsmMu.Unlock()
	if ok {
		mc.Stop()
	}
}

// UeState returns the per-UE FSM state. Falls back to StateIdle if
// no FSM exists (the UE hasn't been touched by any procedure yet).
// Useful for dashboards / debug.
func (m *Manager) UeState(cuUE UEID) UeState {
	m.fsmMu.Lock()
	mc, ok := m.fsms[cuUE]
	m.fsmMu.Unlock()
	if !ok {
		return StateIdle
	}
	st, _ := mc.State().(UeState)
	return st
}

// ───── UeEffects implementation ───────────────────────────────────
//
// Manager.SendXxx methods do the actual PDU encoding + srv.SendTo
// before posting EvUeCtx* to the FSM. So these "send" effects are
// intentionally no-ops — they just need to satisfy the interface
// so the FSM can drive its state transitions + timers + onXxx
// bookkeeping callbacks.

func (m *Manager) sendUeCtxSetupRequest(uint32) error        { return nil }
func (m *Manager) sendUeCtxReleaseCommand(uint32) error      { return nil }
func (m *Manager) sendUeCtxModificationRequest(uint32) error { return nil }

// onUeConfigured fires when UE CONTEXT SETUP RESPONSE arrives. The
// CU now has a working F1 leg for this UE; nothing to do at the
// Manager level beyond log — upper-layer hooks fire from the
// existing handleUEContextSetupResponse path.
func (m *Manager) onUeConfigured(cuUE uint32) {
	m.ueLog(UEID(cuUE)).Infof("[f1ap] UE state transition to CONFIGURED")
}

// onUeReleased fires on Release Complete (or T_UeCtxRel expiry,
// or F1 association loss). Drop the UE from the table + tear down
// its FSM.
func (m *Manager) onUeReleased(cuUE uint32) {
	id := UEID(cuUE)
	m.ueLog(id).Infof("[f1ap] UE state transition to RELEASED; context removed")
	m.ues.Remove(id)
	m.dropUeFSM(id)
}

// onUeError surfaces guard-timer expiry / setup failure. Treat as
// an immediate release on the CU side.
func (m *Manager) onUeError(cuUE uint32, reason string) {
	id := UEID(cuUE)
	m.ueLog(id).Warnf("[f1ap] UE state transition to ERROR reason=%s; context dropped", reason)
	m.ues.Remove(id)
	m.dropUeFSM(id)
	if cb := m.fsmErrCB(); cb != nil {
		cb()
	}
}

// SetFSMErrorObserver registers a callback bumped each time a
// per-UE FSM transitions to ERROR. Used by main.go to wire
// cpCounters.OnF1APUeFSMError.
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

// dropUEsOnAssoc walks the UE table and posts EvF1AssocLost for
// every UE living on the given assoc. Called from the SCTP-server
// OnDrop callback so the FSMs cancel timers + release cleanly.
func (m *Manager) dropUEsOnAssoc(a sctp.AssocID) {
	for _, ue := range m.ues.Snapshot() {
		if ue.Assoc == a {
			m.ueFSM(ue.CUUE).Send(fsm.Event{Type: EvF1AssocLost})
		}
	}
}

// UEView is the per-UE row a dashboard can render. It pairs the
// raw UEContext with the FSM-driven state — the latter is the
// source of truth post-FSM-wiring, while UEContext.State is a
// coarse mirror that may lag.
type UEView struct {
	CUUE     UEID
	DUUE     UEID
	Assoc    sctp.AssocID
	StreamID uint16
	State    UeState
}

// UEsSnapshot returns the per-UE view enriched with FSM state. Use
// this instead of UETable.Snapshot() when rendering dashboards.
func (m *Manager) UEsSnapshot() []UEView {
	raw := m.ues.Snapshot()
	out := make([]UEView, 0, len(raw))
	for _, u := range raw {
		out = append(out, UEView{
			CUUE:     u.CUUE,
			DUUE:     u.DUUE,
			Assoc:    u.Assoc,
			StreamID: u.StreamID,
			State:    m.UeState(u.CUUE),
		})
	}
	return out
}
