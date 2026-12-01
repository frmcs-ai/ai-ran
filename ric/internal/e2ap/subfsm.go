// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// SubState is the per-subscription E2AP RIC state machine.
//
// States correspond to the procedures in O-RAN.WG3.TS.E2AP-R004-v08.00 and
// the generated request/response PDU names. Timer durations remain deployment
// policy unless the applicable procedure mandates otherwise.
type SubState uint8

const (
	SubStateIdle          SubState = iota // pre-Subscribe
	SubStateSubscribeSent                 // request sent; subscription guard running
	SubStateActive                        // response received; receiving indications
	SubStateDeleteSent                    // delete request sent; delete guard running
	SubStateDeleted                       // delete response received or E2 node lost
	SubStateError                         // timer expiry or hard failure
)

// String implements fsm.State.
func (s SubState) String() string {
	switch s {
	case SubStateIdle:
		return "IDLE"
	case SubStateSubscribeSent:
		return "SUBSCRIBE_SENT"
	case SubStateActive:
		return "ACTIVE"
	case SubStateDeleteSent:
		return "DELETE_SENT"
	case SubStateDeleted:
		return "DELETED"
	case SubStateError:
		return "ERROR"
	}
	return fmt.Sprintf("?(%d)", s)
}

// SubEffects is what the FSM calls back into when a transition
// needs to emit a PDU or surface a state change.
type SubEffects interface {
	sendSubscriptionRequest(subID uint64) error
	sendSubscriptionDeleteRequest(subID uint64) error
	onSubscriptionActive(subID uint64)
	onSubscriptionDeleted(subID uint64)
	onIndication(subID uint64)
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
	name := fmt.Sprintf("ric-sub-%d", subID)
	return fsm.New(name, SubStateIdle, subHandler(subID, eff, tcfg, log), queueEntries)
}

func subHandler(subID uint64, eff SubEffects, tcfg SubTimerConfig, log SubLogger) fsm.Handler {
	return func(s fsm.State, ev fsm.Event) fsm.Action {
		state, _ := s.(SubState)
		log.Infof("[ric-sub-%d] %s + %s", subID, state, SubEventName(ev.Type))

		switch ev.Type {

		// RIC Subscription.
		case EvSubscriptionSend:
			if state != SubStateIdle {
				return fsm.Action{}
			}
			if err := eff.sendSubscriptionRequest(subID); err != nil {
				log.Warnf("[ric-sub-%d] send RIC SUBSCRIPTION REQUEST: %v", subID, err)
				return fsm.Action{}
			}
			return fsm.Action{
				Next: SubStateSubscribeSent,
				Timers: []fsm.TimerOp{{
					ID: TimerSubscription, After: tcfg.sub(),
					OnFire: fsm.Event{Type: EvTimerSubscription},
				}},
			}

		case EvSubscriptionResponse:
			if state != SubStateSubscribeSent {
				return fsm.Action{}
			}
			eff.onSubscriptionActive(subID)
			return fsm.Action{
				Next:   SubStateActive,
				Timers: []fsm.TimerOp{{ID: TimerSubscription, Cancel: true}},
			}

		case EvSubscriptionFailure:
			if state != SubStateSubscribeSent {
				return fsm.Action{}
			}
			log.Warnf("[ric-sub-%d] Subscription Failure → ERROR", subID)
			eff.onSubscriptionError(subID, "subscription-failure")
			return fsm.Action{
				Next:   SubStateError,
				Timers: []fsm.TimerOp{{ID: TimerSubscription, Cancel: true}},
			}

		case EvTimerSubscription:
			if state != SubStateSubscribeSent {
				return fsm.Action{}
			}
			log.Warnf("[ric-sub-%d] configured subscription guard expired → ERROR", subID)
			eff.onSubscriptionError(subID, "subscription-timeout")
			return fsm.Action{Next: SubStateError}

		// RIC Indication (no transition).
		case EvSubscriptionIndication:
			if state == SubStateActive {
				eff.onIndication(subID)
			}
			return fsm.Action{}

		// RIC Subscription Modification (no transition).
		case EvSubscriptionModRequest, EvSubscriptionModResponse, EvSubscriptionModFailure:
			// Modification is handled as a point-in-time operation and does
			// not alter this implementation's subscription-level state.
			return fsm.Action{}

		// RIC Subscription Delete.
		case EvSubscriptionDeleteSend:
			if state == SubStateIdle || state == SubStateDeleted || state == SubStateError {
				return fsm.Action{}
			}
			if err := eff.sendSubscriptionDeleteRequest(subID); err != nil {
				log.Warnf("[ric-sub-%d] send DELETE REQUEST: %v", subID, err)
				return fsm.Action{}
			}
			return fsm.Action{
				Next: SubStateDeleteSent,
				Timers: []fsm.TimerOp{
					{ID: TimerSubscription, Cancel: true},
					{ID: TimerSubscriptionDelete, After: tcfg.del(),
						OnFire: fsm.Event{Type: EvTimerSubscriptionDelete}},
				},
			}

		case EvSubscriptionDeleteResponse:
			if state != SubStateDeleteSent {
				return fsm.Action{}
			}
			eff.onSubscriptionDeleted(subID)
			return fsm.Action{
				Next:   SubStateDeleted,
				Timers: []fsm.TimerOp{{ID: TimerSubscriptionDelete, Cancel: true}},
			}

		case EvSubscriptionDeleteFailure:
			// Local cleanup policy: a rejected delete releases local state.
			if state != SubStateDeleteSent {
				return fsm.Action{}
			}
			log.Warnf("[ric-sub-%d] Delete Failure → DELETED (forced)", subID)
			eff.onSubscriptionDeleted(subID)
			return fsm.Action{
				Next:   SubStateDeleted,
				Timers: []fsm.TimerOp{{ID: TimerSubscriptionDelete, Cancel: true}},
			}

		case EvTimerSubscriptionDelete:
			if state != SubStateDeleteSent {
				return fsm.Action{}
			}
			// Local cleanup policy: guard expiry releases local state.
			log.Warnf("[ric-sub-%d] configured delete guard expired → DELETED (forced)", subID)
			eff.onSubscriptionDeleted(subID)
			return fsm.Action{Next: SubStateDeleted}

		// ─── Transport-level events ────────────────────────────────
		case EvE2NodeLost:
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
