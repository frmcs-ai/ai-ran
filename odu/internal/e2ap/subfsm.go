// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// SubState is the per-subscription E2AP state machine on the
// DU/E2-Node side. Symmetric to the RIC-side sub FSM but from the
// responder angle.
//
// Spec reference: O-RAN.WG3.E2AP-R004-v08.00 §8.2 RIC Functional procedures.
type SubState uint8

const (
	SubStateIdle            SubState = iota // pre-Subscribe
	SubStateRequestReceived                 // §8.2.1 inbound; processing
	SubStateActive                          // §8.2.1 Response sent; producing Indications
	SubStateDeleteReceived                  // §8.2.2 inbound; processing
	SubStateDeleted                         // §8.2.2 Response sent OR RIC lost
	SubStateError                           // hard failure / Subscribe-Failure response
)

// String implements fsm.State.
func (s SubState) String() string {
	switch s {
	case SubStateIdle:
		return "IDLE"
	case SubStateRequestReceived:
		return "REQ_RECEIVED"
	case SubStateActive:
		return "ACTIVE"
	case SubStateDeleteReceived:
		return "DELETE_RECEIVED"
	case SubStateDeleted:
		return "DELETED"
	case SubStateError:
		return "ERROR"
	}
	return fmt.Sprintf("?(%d)", s)
}

// SubEffects is what the FSM calls back into when a transition
// needs to surface a state change. PDU encoding + send happen in
// the Manager's existing methods; effects are no-ops on the send
// side, the on* callbacks drive bookkeeping.
type SubEffects interface {
	fsmSendSubscriptionResponse(subID uint64) error
	fsmSendSubscriptionDeleteResponse(subID uint64) error

	onSubscriptionActive(subID uint64)
	onSubscriptionDeleted(subID uint64)
	onSubscriptionError(subID uint64, reason string)
}

// SubLogger is the minimal logging surface.
type SubLogger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
}

type subNopLogger struct{}

func (subNopLogger) Infof(string, ...any) {}
func (subNopLogger) Warnf(string, ...any) {}

// newSubMachine builds the per-subscription FSM.
func newSubMachine(subID uint64, eff SubEffects, tcfg SubTimerConfig, queueEntries int, log SubLogger) *fsm.Machine {
	if log == nil {
		log = subNopLogger{}
	}
	name := fmt.Sprintf("du-e2-sub-%d", subID)
	return fsm.New(name, SubStateIdle, subHandler(subID, eff, tcfg, log), queueEntries)
}

func subHandler(subID uint64, eff SubEffects, tcfg SubTimerConfig, log SubLogger) fsm.Handler {
	return func(s fsm.State, ev fsm.Event) fsm.Action {
		state, _ := s.(SubState)
		log.Infof("[du-e2-sub-%d] %s + %s", subID, state, SubEventName(ev.Type))

		switch ev.Type {

		// ─── §8.2.1 RIC Subscription (RIC→E2 Node) ──────────────────
		case EvSubscriptionRequest:
			if state != SubStateIdle {
				return fsm.Action{}
			}
			return fsm.Action{
				Next: SubStateRequestReceived,
				Timers: []fsm.TimerOp{{
					ID: TimerSubscription, After: tcfg.sub(),
					OnFire: fsm.Event{Type: EvTimerSubscription},
				}},
			}

		case EvSubscriptionResponse:
			if state != SubStateRequestReceived {
				return fsm.Action{}
			}
			eff.onSubscriptionActive(subID)
			return fsm.Action{
				Next:   SubStateActive,
				Timers: []fsm.TimerOp{{ID: TimerSubscription, Cancel: true}},
			}

		case EvSubscriptionFailure:
			if state != SubStateRequestReceived {
				return fsm.Action{}
			}
			log.Warnf("[du-e2-sub-%d] Subscription Failure → ERROR (§8.2.1.3)", subID)
			eff.onSubscriptionError(subID, "subscription-failure")
			return fsm.Action{
				Next:   SubStateError,
				Timers: []fsm.TimerOp{{ID: TimerSubscription, Cancel: true}},
			}

		case EvTimerSubscription:
			if state != SubStateRequestReceived {
				return fsm.Action{}
			}
			log.Warnf("[du-e2-sub-%d] T_Subscription expired → ERROR (§8.2.1.4)", subID)
			eff.onSubscriptionError(subID, "subscription-timeout")
			return fsm.Action{Next: SubStateError}

		// ─── §8.2.3 RIC Indication ──────────────────────────────────
		case EvIndicationSent:
			// Sent from ACTIVE; no state change.
			return fsm.Action{}

		// ─── §8.2.2 RIC Subscription Delete (RIC→E2 Node) ──────────
		case EvSubscriptionDeleteRequest:
			if state != SubStateActive {
				return fsm.Action{}
			}
			return fsm.Action{
				Next: SubStateDeleteReceived,
				Timers: []fsm.TimerOp{{
					ID: TimerSubscriptionDelete, After: tcfg.del(),
					OnFire: fsm.Event{Type: EvTimerSubscriptionDelete},
				}},
			}

		case EvSubscriptionDeleteResponse:
			if state != SubStateDeleteReceived {
				return fsm.Action{}
			}
			eff.onSubscriptionDeleted(subID)
			return fsm.Action{
				Next:   SubStateDeleted,
				Timers: []fsm.TimerOp{{ID: TimerSubscriptionDelete, Cancel: true}},
			}

		case EvSubscriptionDeleteFailure:
			if state != SubStateDeleteReceived {
				return fsm.Action{}
			}
			// §8.2.2.3 — log, force-released anyway.
			log.Warnf("[du-e2-sub-%d] Delete Failure → DELETED (forced)", subID)
			eff.onSubscriptionDeleted(subID)
			return fsm.Action{
				Next:   SubStateDeleted,
				Timers: []fsm.TimerOp{{ID: TimerSubscriptionDelete, Cancel: true}},
			}

		case EvTimerSubscriptionDelete:
			if state != SubStateDeleteReceived {
				return fsm.Action{}
			}
			log.Warnf("[du-e2-sub-%d] T_SubscriptionDelete expired → DELETED (forced) (§8.2.2.4)", subID)
			eff.onSubscriptionDeleted(subID)
			return fsm.Action{Next: SubStateDeleted}

		// ─── Transport ──────────────────────────────────────────────
		case EvE2NodeAssocLost:
			eff.onSubscriptionDeleted(subID)
			return fsm.Action{
				Next: SubStateDeleted,
				Timers: []fsm.TimerOp{
					{ID: TimerSubscription, Cancel: true},
					{ID: TimerSubscriptionDelete, Cancel: true},
				},
			}
		}
		return fsm.Action{}
	}
}
