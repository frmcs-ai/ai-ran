// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// SubKey computes a synthetic 64-bit subscription ID from the
// (RequestorID, InstanceID) tuple.
func SubKey(requestorID, instanceID uint16) uint64 {
	return (uint64(requestorID) << 16) | uint64(instanceID)
}

// subFSM returns the per-subscription FSM, lazily creating one on
// first use.
func (m *Manager) subFSM(subID uint64) *fsm.Machine {
	m.subFSMMu.Lock()
	if mc, ok := m.subFSMs[subID]; ok {
		m.subFSMMu.Unlock()
		return mc
	}
	mc := newSubMachine(subID, m, m.subFSMTimers, m.subFSMQueueEntries, duE2SubLogger{m})
	m.subFSMs[subID] = mc
	m.subFSMMu.Unlock()
	mc.Start()
	return mc
}

func (m *Manager) dropSubFSM(subID uint64) {
	m.subFSMMu.Lock()
	mc, ok := m.subFSMs[subID]
	delete(m.subFSMs, subID)
	m.subFSMMu.Unlock()
	if ok {
		mc.Stop()
	}
}

// SubStateFor returns the FSM state. Falls back to SubStateIdle.
func (m *Manager) SubStateFor(subID uint64) SubState {
	m.subFSMMu.Lock()
	mc, ok := m.subFSMs[subID]
	m.subFSMMu.Unlock()
	if !ok {
		return SubStateIdle
	}
	st, _ := mc.State().(SubState)
	return st
}

// ───── SubEffects implementation ──────────────────────────────────

func (m *Manager) fsmSendSubscriptionResponse(uint64) error       { return nil }
func (m *Manager) fsmSendSubscriptionDeleteResponse(uint64) error { return nil }

func (m *Manager) onSubscriptionActive(subID uint64) {
	m.log.Infof("[e2ap] Subscription %d → ACTIVE", subID)
}

func (m *Manager) onSubscriptionDeleted(subID uint64) {
	m.dropSubFSM(subID)
}

func (m *Manager) onSubscriptionError(subID uint64, reason string) {
	m.log.Warnf("[e2ap] Subscription %d → ERROR (%s)", subID, reason)
	m.dropSubFSM(subID)
}

// dropSubsOnAssocLoss posts EvE2NodeAssocLost for every live
// subscription so guard timers cancel cleanly when the RIC drops.
func (m *Manager) dropSubsOnAssocLoss() {
	for _, s := range m.subs.Snapshot() {
		m.subFSM(SubKey(s.ID.RequestorID, s.ID.InstanceID)).
			Send(fsm.Event{Type: EvE2NodeAssocLost})
	}
}

// SubView is the per-subscription row a dashboard can render.
type SubView struct {
	RequestorID   uint16
	InstanceID    uint16
	RANFunctionID uint16
	State         SubState
}

// SubscriptionsSnapshot returns the per-subscription view enriched
// with FSM state.
func (m *Manager) SubscriptionsSnapshot() []SubView {
	raw := m.subs.Snapshot()
	out := make([]SubView, 0, len(raw))
	for _, s := range raw {
		out = append(out, SubView{
			RequestorID:   s.ID.RequestorID,
			InstanceID:    s.ID.InstanceID,
			RANFunctionID: s.RANFunctionID,
			State:         m.SubStateFor(SubKey(s.ID.RequestorID, s.ID.InstanceID)),
		})
	}
	return out
}

// duE2SubLogger adapts the package Logger to the FSM SubLogger.
type duE2SubLogger struct{ m *Manager }

func (l duE2SubLogger) Infof(f string, a ...any) { l.m.log.Infof(f, a...) }
func (l duE2SubLogger) Warnf(f string, a ...any) { l.m.log.Warnf(f, a...) }
