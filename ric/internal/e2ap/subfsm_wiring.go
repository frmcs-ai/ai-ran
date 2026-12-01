// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// subFSM returns the per-subscription FSM, lazily creating one on
// first use.
func (s *Server) subFSM(subID uint64) *fsm.Machine {
	s.subFSMMu.Lock()
	if mc, ok := s.subFSMs[subID]; ok {
		s.subFSMMu.Unlock()
		return mc
	}
	mc := newSubMachine(subID, s, s.subFSMTimers, s.subFSMQueueEntries, e2apSubLogger{s})
	s.subFSMs[subID] = mc
	s.subFSMMu.Unlock()
	mc.Start()
	return mc
}

// dropSubFSM stops + removes the per-subscription FSM.
func (s *Server) dropSubFSM(subID uint64) {
	s.subFSMMu.Lock()
	mc, ok := s.subFSMs[subID]
	delete(s.subFSMs, subID)
	s.subFSMMu.Unlock()
	if ok {
		mc.Stop()
	}
}

// SubStateFor returns the FSM state for a given subscription ID.
// Falls back to SubStateIdle if no FSM exists.
func (s *Server) SubStateFor(subID uint64) SubState {
	s.subFSMMu.Lock()
	mc, ok := s.subFSMs[subID]
	s.subFSMMu.Unlock()
	if !ok {
		return SubStateIdle
	}
	st, _ := mc.State().(SubState)
	return st
}

// ───── SubEffects implementation ──────────────────────────────────
//
// PDU encode + send happen in the existing Server methods. The
// FSM effects are no-ops on the send side; the on* callbacks drive
// bookkeeping.

func (s *Server) sendSubscriptionRequest(uint64) error       { return nil }
func (s *Server) sendSubscriptionDeleteRequest(uint64) error { return nil }

func (s *Server) onSubscriptionActive(subID uint64) {
	s.log.Infof("[e2ap] Subscription %d → ACTIVE", subID)
}

func (s *Server) onSubscriptionDeleted(subID uint64) {
	s.dropSubFSM(subID)
}

func (s *Server) onIndication(uint64) {
	// Bookkeeping hook — actual Indication delivery is the
	// IndicationConsumer path (see SetIndicationConsumer).
}

func (s *Server) onSubscriptionError(subID uint64, reason string) {
	s.log.Warnf("[e2ap] Subscription %d → ERROR (%s); dropping", subID, reason)
	s.dropSubFSM(subID)
}

// SubKey computes the synthetic 64-bit subscription ID from the
// RIC Request Identifier components. Public so the test for the
// wiring + the existing subRegistry callers can share the layout.
func SubKey(requestorID, instanceID int64) uint64 {
	return (uint64(requestorID) << 32) | uint64(uint32(instanceID))
}

// e2apSubLogger adapts the package Logger to the FSM SubLogger.
type e2apSubLogger struct{ s *Server }

func (l e2apSubLogger) Infof(f string, a ...any) { l.s.log.Infof(f, a...) }
func (l e2apSubLogger) Warnf(f string, a ...any) { l.s.log.Warnf(f, a...) }

// SubView is the per-subscription row a dashboard can render.
// State comes from the FSM; the rest mirrors SubscriptionRequest.
type SubView struct {
	RequestorID   uint16
	InstanceID    uint16
	RANFunctionID uint16
	Assoc         uint64 // sctp.AssocID as uint64 to keep this package import-light
	State         SubState
}

// SubscriptionsSnapshot returns the per-subscription view enriched
// with FSM state. Use this for dashboards.
func (s *Server) SubscriptionsSnapshot() []SubView {
	raw := s.LiveSubscriptions()
	out := make([]SubView, 0, len(raw))
	for _, r := range raw {
		out = append(out, SubView{
			RequestorID:   r.ID.RequestorID,
			InstanceID:    r.ID.InstanceID,
			RANFunctionID: r.RANFunctionID,
			Assoc:         uint64(r.Assoc),
			State:         s.SubStateFor(SubKey(int64(r.ID.RequestorID), int64(r.ID.InstanceID))),
		})
	}
	return out
}
