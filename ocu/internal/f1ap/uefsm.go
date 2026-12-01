// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// UeState is the per-UE F1AP UE Context state machine on the CU side.
//
// Spec reference: TS 38.473 v19.3.0 §8.3 UE Context Management.
// The CU-side procedures we track here:
//
//	§8.3.1 UE Context Setup (gNB-CU initiated; DU replies)
//	§8.3.3 UE Context Release (gNB-CU initiated)
//	§8.3.4 UE Context Modification (gNB-CU initiated)
//	§8.3.5 UE Context Modification Required (gNB-DU initiated)
//
// The Initial UL RRC Message Transfer (§8.4.1) is what triggers UE
// creation in the first place — the UE arrives in StateIdle and
// transitions to StateSetupSent when the CU issues UE CONTEXT
// SETUP REQUEST.
type UeState uint8

const (
	StateIdle       UeState = iota // pre-Setup; UE just registered via Initial UL RRC
	StateSetupSent                 // §8.3.1 Setup Request sent; T_UeCtxSetup running
	StateConfigured                // §8.3.1 Setup Response received; UE active
	StateModSent                   // §8.3.4 Modification Request sent; T_UeCtxMod running
	StateRelSent                   // §8.3.3 Release Command sent; T_UeCtxRel running
	StateReleased                  // Release Complete received; ready for cleanup
	StateError                     // timer expiry or unrecoverable error
)

// String implements fsm.State.
func (s UeState) String() string {
	switch s {
	case StateIdle:
		return "IDLE"
	case StateSetupSent:
		return "SETUP_SENT"
	case StateConfigured:
		return "CONFIGURED"
	case StateModSent:
		return "MOD_SENT"
	case StateRelSent:
		return "REL_SENT"
	case StateReleased:
		return "RELEASED"
	case StateError:
		return "ERROR"
	}
	return fmt.Sprintf("?(%d)", s)
}

// UeEffects is what the FSM calls back into when a transition needs
// to emit a PDU or surface a Setup/Release completion. Implemented
// by the F1AP Manager (see ueFSMEffects.go).
//
// Effects run on the FSM's single goroutine, so callers don't need
// extra locking when mutating their own per-UE bookkeeping.
type UeEffects interface {
	// sendSetupRequest encodes + ships UE CONTEXT SETUP REQUEST.
	sendUeCtxSetupRequest(cuUE uint32) error
	// sendReleaseCommand encodes + ships UE CONTEXT RELEASE COMMAND.
	sendUeCtxReleaseCommand(cuUE uint32) error
	// sendModificationRequest encodes + ships UE CONTEXT MODIFICATION REQUEST.
	sendUeCtxModificationRequest(cuUE uint32) error
	// onConfigured fires once UE CONTEXT SETUP RESPONSE arrives.
	onUeConfigured(cuUE uint32)
	// onReleased fires once UE CONTEXT RELEASE COMPLETE arrives or
	// the UE drops via association loss.
	onUeReleased(cuUE uint32)
	// onUeError is fired on guard-timer expiry or hard failure so
	// callers can drop their per-UE state.
	onUeError(cuUE uint32, reason string)
}

// UeLogger is the minimal logging surface for FSM transition logs.
type UeLogger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
}

type ueNopLogger struct{}

func (ueNopLogger) Infof(string, ...any) {}
func (ueNopLogger) Warnf(string, ...any) {}

// newUeMachine builds the per-UE FSM. cuUE is captured in the
// closure so timer events and effect calls always know which UE
// they're for.
func newUeMachine(cuUE uint32, eff UeEffects, tcfg UeTimerConfig, log UeLogger) *fsm.Machine {
	if log == nil {
		log = ueNopLogger{}
	}
	name := fmt.Sprintf("f1-ue-%d", cuUE)
	return fsm.New(name, StateIdle, ueHandler(cuUE, eff, tcfg, log), tcfg.QueueEntries)
}

// ueHandler returns the (state, event) → Action function. Each
// transition cites the TS 38.473 §8.3.x section that justifies it.
func ueHandler(cuUE uint32, eff UeEffects, tcfg UeTimerConfig, log UeLogger) fsm.Handler {
	return func(s fsm.State, ev fsm.Event) fsm.Action {
		state, _ := s.(UeState)
		log.Infof("[f1-ue-%d] %s + %s", cuUE, state, UeEventName(ev.Type))

		switch ev.Type {

		// ─── §8.3.1 UE Context Setup (gNB-CU initiated) ────────────
		case EvUeCtxSetupSend:
			if state != StateIdle {
				return fsm.Action{}
			}
			if err := eff.sendUeCtxSetupRequest(cuUE); err != nil {
				log.Warnf("[f1-ue-%d] send UE CONTEXT SETUP REQUEST: %v", cuUE, err)
				return fsm.Action{}
			}
			return fsm.Action{
				Next: StateSetupSent,
				Timers: []fsm.TimerOp{{
					ID: TimerUeCtxSetup, After: tcfg.setup(),
					OnFire: fsm.Event{Type: EvTimerUeCtxSetup},
				}},
			}

		case EvUeCtxSetupResponse:
			if state != StateSetupSent {
				return fsm.Action{}
			}
			eff.onUeConfigured(cuUE)
			return fsm.Action{
				Next:   StateConfigured,
				Timers: []fsm.TimerOp{{ID: TimerUeCtxSetup, Cancel: true}},
			}

		case EvUeCtxSetupFailure:
			// §8.3.1.3 Unsuccessful Operation — drop the UE.
			if state != StateSetupSent {
				return fsm.Action{}
			}
			log.Warnf("[f1-ue-%d] UE Context Setup Failure → ERROR", cuUE)
			eff.onUeError(cuUE, "setup-failure")
			return fsm.Action{
				Next:   StateError,
				Timers: []fsm.TimerOp{{ID: TimerUeCtxSetup, Cancel: true}},
			}

		case EvTimerUeCtxSetup:
			// §8.3.1.4 Abnormal Conditions — no response within
			// the network-engineering bound.
			if state != StateSetupSent {
				return fsm.Action{}
			}
			log.Warnf("[f1-ue-%d] T_UeCtxSetup expired → ERROR (§8.3.1.4)", cuUE)
			eff.onUeError(cuUE, "setup-timeout")
			return fsm.Action{Next: StateError}

		// ─── §8.3.4 UE Context Modification (gNB-CU initiated) ─────
		case EvUeCtxModSend:
			if state != StateConfigured {
				return fsm.Action{}
			}
			if err := eff.sendUeCtxModificationRequest(cuUE); err != nil {
				log.Warnf("[f1-ue-%d] send UE CONTEXT MODIFICATION REQUEST: %v", cuUE, err)
				return fsm.Action{}
			}
			return fsm.Action{
				Next: StateModSent,
				Timers: []fsm.TimerOp{{
					ID: TimerUeCtxMod, After: tcfg.mod(),
					OnFire: fsm.Event{Type: EvTimerUeCtxMod},
				}},
			}

		case EvUeCtxModResponse:
			if state != StateModSent {
				return fsm.Action{}
			}
			return fsm.Action{
				Next:   StateConfigured,
				Timers: []fsm.TimerOp{{ID: TimerUeCtxMod, Cancel: true}},
			}

		case EvUeCtxModFailure:
			if state != StateModSent {
				return fsm.Action{}
			}
			log.Warnf("[f1-ue-%d] UE Context Modification Failure", cuUE)
			// §8.3.4.3 Unsuccessful Operation — back to CONFIGURED,
			// the modification didn't apply but the UE context lives.
			return fsm.Action{
				Next:   StateConfigured,
				Timers: []fsm.TimerOp{{ID: TimerUeCtxMod, Cancel: true}},
			}

		case EvTimerUeCtxMod:
			if state != StateModSent {
				return fsm.Action{}
			}
			log.Warnf("[f1-ue-%d] T_UeCtxMod expired → ERROR (§8.3.4.4)", cuUE)
			eff.onUeError(cuUE, "mod-timeout")
			return fsm.Action{Next: StateError}

		// ─── §8.3.5 UE Context Modification Required (DU init) ──────
		case EvUeCtxModRequired:
			// Inbound from DU. No state change required at the
			// association level; the CU's response (Confirm/Refuse)
			// is application-driven. We just observe.
			return fsm.Action{}

		case EvUeCtxModConfirm, EvUeCtxModRefuse:
			// Outbound responses to §8.3.5 — also no state change.
			return fsm.Action{}

		// ─── §8.3.3 UE Context Release (gNB-CU initiated) ──────────
		case EvUeCtxReleaseSend:
			// Allowed from any non-IDLE/RELEASED/ERROR state.
			if state == StateIdle || state == StateReleased || state == StateError {
				return fsm.Action{}
			}
			if err := eff.sendUeCtxReleaseCommand(cuUE); err != nil {
				log.Warnf("[f1-ue-%d] send UE CONTEXT RELEASE COMMAND: %v", cuUE, err)
				return fsm.Action{}
			}
			// Cancel any in-flight mod timer; release supersedes.
			return fsm.Action{
				Next: StateRelSent,
				Timers: []fsm.TimerOp{
					{ID: TimerUeCtxMod, Cancel: true},
					{ID: TimerUeCtxSetup, Cancel: true},
					{ID: TimerUeCtxRel, After: tcfg.rel(),
						OnFire: fsm.Event{Type: EvTimerUeCtxRel}},
				},
			}

		case EvUeCtxReleaseComplete:
			if state != StateRelSent {
				return fsm.Action{}
			}
			eff.onUeReleased(cuUE)
			return fsm.Action{
				Next:   StateReleased,
				Timers: []fsm.TimerOp{{ID: TimerUeCtxRel, Cancel: true}},
			}

		case EvTimerUeCtxRel:
			if state != StateRelSent {
				return fsm.Action{}
			}
			// §8.3.3.4 Abnormal Conditions — DU didn't acknowledge.
			// Treat as released anyway so the CU stops holding state.
			log.Warnf("[f1-ue-%d] T_UeCtxRel expired → RELEASED (forced) (§8.3.3.4)", cuUE)
			eff.onUeReleased(cuUE)
			return fsm.Action{Next: StateReleased}

		// ─── Transport-level events ────────────────────────────────
		case EvF1AssocLost:
			// Association dropped while a procedure was in flight.
			// Cancel everything and surface as released.
			eff.onUeReleased(cuUE)
			return fsm.Action{
				Next: StateReleased,
				Timers: []fsm.TimerOp{
					{ID: TimerUeCtxSetup, Cancel: true},
					{ID: TimerUeCtxMod, Cancel: true},
					{ID: TimerUeCtxRel, Cancel: true},
				},
			}
		}
		return fsm.Action{}
	}
}
