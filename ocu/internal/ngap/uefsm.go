// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// UeState is the per-UE NGAP UE Context state machine on the gNB-CU
// side. Mirrors the F1AP per-UE FSM shape.
//
// Spec reference: TS 38.413 §8 NGAP Elementary Procedures.
//
//	§8.6.1 Initial UE Message (RAN→AMF) — entry into IDLE→INITIAL_SENT
//	§8.3.1 Initial Context Setup (AMF→RAN) — Initial Context Setup
//	§8.3.3 UE Context Release (AMF→RAN)
//	§8.3.4 UE Context Modification (AMF→RAN)
type UeState uint8

const (
	UeStateIdle           UeState = iota // pre-Initial UE Message
	UeStateInitialSent                   // §8.6.1 INITIAL UE MESSAGE sent; awaiting AMF
	UeStateInitialCtxSent                // §8.3.1 Setup Request inbound; awaiting our Response
	UeStateConnected                     // §8.3.1 Response sent; UE active
	UeStateModRequested                  // §8.3.4 Modification Request inbound
	UeStateRelRequested                  // §8.3.3 Release Command inbound
	UeStateReleased                      // Release Complete sent; ready for cleanup
	UeStateError
)

// String implements fsm.State.
func (s UeState) String() string {
	switch s {
	case UeStateIdle:
		return "IDLE"
	case UeStateInitialSent:
		return "INITIAL_SENT"
	case UeStateInitialCtxSent:
		return "INIT_CTX_SENT"
	case UeStateConnected:
		return "CONNECTED"
	case UeStateModRequested:
		return "MOD_REQUESTED"
	case UeStateRelRequested:
		return "REL_REQUESTED"
	case UeStateReleased:
		return "RELEASED"
	case UeStateError:
		return "ERROR"
	}
	return fmt.Sprintf("?(%d)", s)
}

// UeEffects is what the FSM calls back into when a transition needs
// to emit a PDU or surface a state change.
type UeEffects interface {
	sendInitialUeMessage(ranUE uint64) error
	sendInitialCtxSetupResponse(ranUE uint64) error
	sendUeCtxReleaseComplete(ranUE uint64) error
	sendUeCtxModResponse(ranUE uint64) error
	onUeConnected(ranUE uint64)
	onUeReleased(ranUE uint64)
	onUeError(ranUE uint64, reason string)
}

// UeLogger is the minimal logging surface.
type UeLogger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
}

type ueNopLogger struct{}

func (ueNopLogger) Infof(string, ...any) {}
func (ueNopLogger) Warnf(string, ...any) {}

// newUeMachine builds the per-UE FSM. ranUE is captured in the
// closure so timer events and effect calls always know which UE
// they're for.
func newUeMachine(ranUE uint64, eff UeEffects, tcfg UeTimerConfig, log UeLogger) *fsm.Machine {
	if log == nil {
		log = ueNopLogger{}
	}
	name := fmt.Sprintf("ng-ue-%d", ranUE)
	return fsm.New(name, UeStateIdle, ueHandler(ranUE, eff, tcfg, log), tcfg.QueueEntries)
}

// ueHandler returns the (state, event) → Action function.
func ueHandler(ranUE uint64, eff UeEffects, tcfg UeTimerConfig, log UeLogger) fsm.Handler {
	return func(s fsm.State, ev fsm.Event) fsm.Action {
		state, _ := s.(UeState)
		log.Infof("[ng-ue-%d] %s + %s", ranUE, state, UeEventName(ev.Type))

		switch ev.Type {

		// ─── §8.6.1 Initial UE Message ─────────────────────────────
		case EvInitialUeMessageSend:
			if state != UeStateIdle {
				return fsm.Action{}
			}
			if err := eff.sendInitialUeMessage(ranUE); err != nil {
				log.Warnf("[ng-ue-%d] send INITIAL UE MESSAGE: %v", ranUE, err)
				return fsm.Action{}
			}
			// Arm Initial Context Setup guard timer — the AMF should
			// reply with INITIAL CONTEXT SETUP REQUEST shortly.
			return fsm.Action{
				Next: UeStateInitialSent,
				Timers: []fsm.TimerOp{{
					ID: TimerInitialCtxSetup, After: tcfg.initCtx(),
					OnFire: fsm.Event{Type: EvTimerInitialCtxSetup},
				}},
			}

		// ─── §8.3.1 Initial Context Setup ──────────────────────────
		case EvInitialCtxSetupRequest:
			if state != UeStateInitialSent {
				return fsm.Action{}
			}
			// Cancel the wait timer; we now have a request to process.
			return fsm.Action{
				Next:   UeStateInitialCtxSent,
				Timers: []fsm.TimerOp{{ID: TimerInitialCtxSetup, Cancel: true}},
			}

		case EvInitialCtxSetupResponse:
			if state != UeStateInitialCtxSent {
				return fsm.Action{}
			}
			if err := eff.sendInitialCtxSetupResponse(ranUE); err != nil {
				log.Warnf("[ng-ue-%d] send INITIAL CONTEXT SETUP RESPONSE: %v", ranUE, err)
				return fsm.Action{}
			}
			eff.onUeConnected(ranUE)
			return fsm.Action{Next: UeStateConnected}

		case EvInitialCtxSetupFailure:
			// §8.3.1.3 Unsuccessful Operation.
			if state != UeStateInitialCtxSent {
				return fsm.Action{}
			}
			log.Warnf("[ng-ue-%d] Initial Context Setup Failure → ERROR (§8.3.1.3)", ranUE)
			eff.onUeError(ranUE, "init-ctx-setup-failure")
			return fsm.Action{Next: UeStateError}

		case EvTimerInitialCtxSetup:
			// §8.3.1.4 Abnormal Conditions.
			if state != UeStateInitialSent && state != UeStateInitialCtxSent {
				return fsm.Action{}
			}
			log.Warnf("[ng-ue-%d] T_NgInitCtxSetup expired → ERROR (§8.3.1.4)", ranUE)
			eff.onUeError(ranUE, "init-ctx-setup-timeout")
			return fsm.Action{Next: UeStateError}

		// ─── §8.3.4 UE Context Modification (AMF→RAN) ──────────────
		case EvUeCtxModRequest:
			if state != UeStateConnected {
				return fsm.Action{}
			}
			return fsm.Action{
				Next: UeStateModRequested,
				Timers: []fsm.TimerOp{{
					ID: TimerUeCtxMod, After: tcfg.mod(),
					OnFire: fsm.Event{Type: EvTimerUeCtxMod},
				}},
			}

		case EvUeCtxModResponse:
			if state != UeStateModRequested {
				return fsm.Action{}
			}
			if err := eff.sendUeCtxModResponse(ranUE); err != nil {
				log.Warnf("[ng-ue-%d] send UE CONTEXT MODIFICATION RESPONSE: %v", ranUE, err)
			}
			return fsm.Action{
				Next:   UeStateConnected,
				Timers: []fsm.TimerOp{{ID: TimerUeCtxMod, Cancel: true}},
			}

		case EvUeCtxModFailure:
			// §8.3.4.3 — modification didn't apply; UE stays connected.
			if state != UeStateModRequested {
				return fsm.Action{}
			}
			return fsm.Action{
				Next:   UeStateConnected,
				Timers: []fsm.TimerOp{{ID: TimerUeCtxMod, Cancel: true}},
			}

		case EvTimerUeCtxMod:
			if state != UeStateModRequested {
				return fsm.Action{}
			}
			log.Warnf("[ng-ue-%d] T_NgUeCtxMod expired → ERROR (§8.3.4.4)", ranUE)
			eff.onUeError(ranUE, "ue-ctx-mod-timeout")
			return fsm.Action{Next: UeStateError}

		// ─── §8.3.3 UE Context Release (AMF→RAN) ──────────────────
		case EvUeCtxReleaseCommand:
			if state == UeStateIdle || state == UeStateReleased || state == UeStateError {
				return fsm.Action{}
			}
			return fsm.Action{
				Next: UeStateRelRequested,
				Timers: []fsm.TimerOp{
					{ID: TimerInitialCtxSetup, Cancel: true},
					{ID: TimerUeCtxMod, Cancel: true},
					{ID: TimerUeCtxRel, After: tcfg.rel(),
						OnFire: fsm.Event{Type: EvTimerUeCtxRel}},
				},
			}

		case EvUeCtxReleaseComplete:
			if state != UeStateRelRequested {
				return fsm.Action{}
			}
			if err := eff.sendUeCtxReleaseComplete(ranUE); err != nil {
				log.Warnf("[ng-ue-%d] send UE CONTEXT RELEASE COMPLETE: %v", ranUE, err)
			}
			eff.onUeReleased(ranUE)
			return fsm.Action{
				Next:   UeStateReleased,
				Timers: []fsm.TimerOp{{ID: TimerUeCtxRel, Cancel: true}},
			}

		case EvTimerUeCtxRel:
			if state != UeStateRelRequested {
				return fsm.Action{}
			}
			// §8.3.3.4 — force release even on timeout.
			log.Warnf("[ng-ue-%d] T_NgUeCtxRel expired → RELEASED (forced) (§8.3.3.4)", ranUE)
			eff.onUeReleased(ranUE)
			return fsm.Action{Next: UeStateReleased}

		// ─── §8.6 NAS Transport (no state change) ──────────────────
		case EvDlNasTransport, EvUlNasTransport:
			return fsm.Action{}

		// ─── Transport-level events ────────────────────────────────
		case EvNgAssocLost:
			eff.onUeReleased(ranUE)
			return fsm.Action{
				Next: UeStateReleased,
				Timers: []fsm.TimerOp{
					{ID: TimerInitialCtxSetup, Cancel: true},
					{ID: TimerUeCtxMod, Cancel: true},
					{ID: TimerUeCtxRel, Cancel: true},
				},
			}
		}
		return fsm.Action{}
	}
}
