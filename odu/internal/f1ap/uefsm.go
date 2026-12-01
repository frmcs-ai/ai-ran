// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// UeState is the per-UE F1AP DU-side state machine. Mirrors the CU
// FSM shape but tracks the DU as the responder side.
//
// Spec reference: TS 38.473 v19.3.0 §8.3 UE Context Management +
// §8.4.1 Initial UL RRC Message Transfer.
//
//	§8.4.1 — DU sends Initial UL RRC Message (UE entry into IDLE→INIT_SENT)
//	§8.3.1 — CU sends Setup Request; DU responds Setup Response
//	§8.3.3 — CU sends Release Command; DU responds Release Complete
//	§8.3.4 — CU sends Modification Request; DU responds Modification Response
type UeState uint8

const (
	UeStateIdle       UeState = iota // pre-Initial UL RRC
	UeStateInitSent                  // §8.4.1 Initial UL RRC sent; awaiting CU
	UeStateSetupSent                 // §8.3.1 Setup Response sent; UE active
	UeStateConfigured                // alias of SetupSent at procedural completion
	UeStateModSent                   // §8.3.4 Modification Response sent
	UeStateRelSent                   // §8.3.3 Release Complete sent
	UeStateReleased                  // CU has confirmed; ready for cleanup
	UeStateError                     // timer expiry or hard failure
)

// String implements fsm.State.
func (s UeState) String() string {
	switch s {
	case UeStateIdle:
		return "IDLE"
	case UeStateInitSent:
		return "INIT_SENT"
	case UeStateSetupSent:
		return "SETUP_SENT"
	case UeStateConfigured:
		return "CONFIGURED"
	case UeStateModSent:
		return "MOD_SENT"
	case UeStateRelSent:
		return "REL_SENT"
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
	// Outbound sends — the existing send paths in the f1ap.Manager
	// do the encoding + sctp send before posting Ev*. These hooks
	// are no-ops on the send side; the on* callbacks drive
	// bookkeeping.
	sendInitialULRRC(duUE uint32) error
	sendUeCtxSetupResponse(duUE uint32) error
	sendUeCtxReleaseComplete(duUE uint32) error
	sendUeCtxModResponse(duUE uint32) error

	onUeConfigured(duUE uint32)
	onUeReleased(duUE uint32)
	onUeError(duUE uint32, reason string)
}

// UeLogger is the minimal logging surface.
type UeLogger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
}

type ueNopLogger struct{}

func (ueNopLogger) Infof(string, ...any) {}
func (ueNopLogger) Warnf(string, ...any) {}

// newUeMachine builds the per-UE FSM.
func newUeMachine(duUE uint32, eff UeEffects, tcfg UeTimerConfig, queueEntries int, log UeLogger) *fsm.Machine {
	if log == nil {
		log = ueNopLogger{}
	}
	name := fmt.Sprintf("du-f1-ue-%d", duUE)
	return fsm.New(name, UeStateIdle, ueHandler(duUE, eff, tcfg, log), queueEntries)
}

func ueHandler(duUE uint32, eff UeEffects, tcfg UeTimerConfig, log UeLogger) fsm.Handler {
	return func(s fsm.State, ev fsm.Event) fsm.Action {
		state, _ := s.(UeState)
		log.Infof("[du-f1-ue-%d] %s + %s", duUE, state, UeEventName(ev.Type))

		switch ev.Type {

		// ─── §8.4.1 Initial UL RRC (DU originates) ──────────────────
		case EvInitialULRRCSent:
			if state != UeStateIdle {
				return fsm.Action{}
			}
			// NO supervision timer here: after Initial UL RRC the CU's
			// next step is DL RRC (Msg4) and the UE Context Setup only
			// arrives much later — after Msg5, NGAP InitialUEMessage and
			// the network's authentication exchange.
			// The DU sits in INIT_SENT relaying DL/UL RRC transfers for
			// as long as the CU keeps the UE; a premature local guard
			// here dropped UEs mid-registration. The configured processing
			// guard is armed only when the CU initiates §8.3.1 UE Context
			// Setup.
			return fsm.Action{Next: UeStateInitSent}

		// ─── §8.3.1 UE Context Setup (CU→DU) ────────────────────────
		case EvUeCtxSetupRequest:
			if state != UeStateInitSent && state != UeStateIdle {
				return fsm.Action{}
			}
			// Stay in INIT_SENT while we process; the Response or
			// Failure transition fires from the response send path.
			// TS 38.473 §8.3.1 defines the response/failure behavior but
			// no wall-clock value; validated local policy bounds processing.
			return fsm.Action{
				Timers: []fsm.TimerOp{{
					ID: TimerUeCtxSetup, After: tcfg.Setup,
					OnFire: fsm.Event{Type: EvTimerUeCtxSetup},
				}},
			}

		case EvUeCtxSetupResponse:
			eff.onUeConfigured(duUE)
			return fsm.Action{
				Next:   UeStateConfigured,
				Timers: []fsm.TimerOp{{ID: TimerUeCtxSetup, Cancel: true}},
			}

		case EvUeCtxSetupFailure:
			log.Warnf("[du-f1-ue-%d] UE Context Setup Failure (§8.3.1.3)", duUE)
			eff.onUeError(duUE, "setup-failure")
			return fsm.Action{
				Next:   UeStateError,
				Timers: []fsm.TimerOp{{ID: TimerUeCtxSetup, Cancel: true}},
			}

		case EvTimerUeCtxSetup:
			// Local supervision expiry; §8.3.1.4 specifies message
			// abnormalities, not this timer.
			if state != UeStateInitSent {
				return fsm.Action{}
			}
			log.Warnf("[du-f1-ue-%d] local UE-context setup guard expired → ERROR", duUE)
			eff.onUeError(duUE, "setup-timeout")
			return fsm.Action{Next: UeStateError}

		// ─── §8.3.4 UE Context Modification ─────────────────────────
		case EvUeCtxModRequest:
			if state != UeStateConfigured {
				return fsm.Action{}
			}
			return fsm.Action{
				Timers: []fsm.TimerOp{{
					ID: TimerUeCtxMod, After: tcfg.Mod,
					OnFire: fsm.Event{Type: EvTimerUeCtxMod},
				}},
			}

		case EvUeCtxModResponse:
			return fsm.Action{
				Next:   UeStateConfigured,
				Timers: []fsm.TimerOp{{ID: TimerUeCtxMod, Cancel: true}},
			}

		case EvUeCtxModFailure:
			// §8.3.4.3 — modification didn't apply; UE stays configured.
			return fsm.Action{
				Next:   UeStateConfigured,
				Timers: []fsm.TimerOp{{ID: TimerUeCtxMod, Cancel: true}},
			}

		case EvTimerUeCtxMod:
			log.Warnf("[du-f1-ue-%d] local UE-context modification guard expired → ERROR", duUE)
			eff.onUeError(duUE, "mod-timeout")
			return fsm.Action{Next: UeStateError}

		// ─── §8.3.3 UE Context Release (CU→DU) ──────────────────────
		case EvUeCtxReleaseCommand:
			if state == UeStateIdle || state == UeStateReleased || state == UeStateError {
				return fsm.Action{}
			}
			return fsm.Action{
				Next: UeStateRelSent,
				Timers: []fsm.TimerOp{
					{ID: TimerUeCtxSetup, Cancel: true},
					{ID: TimerUeCtxMod, Cancel: true},
					{ID: TimerUeCtxRel, After: tcfg.Rel,
						OnFire: fsm.Event{Type: EvTimerUeCtxRel}},
				},
			}

		case EvUeCtxReleaseComplete:
			eff.onUeReleased(duUE)
			return fsm.Action{
				Next:   UeStateReleased,
				Timers: []fsm.TimerOp{{ID: TimerUeCtxRel, Cancel: true}},
			}

		case EvTimerUeCtxRel:
			log.Warnf("[du-f1-ue-%d] local UE-context release guard expired → RELEASED (forced)", duUE)
			eff.onUeReleased(duUE)
			return fsm.Action{Next: UeStateReleased}

		// ─── Transport-level events ────────────────────────────────
		case EvF1AssocLost:
			eff.onUeReleased(duUE)
			return fsm.Action{
				Next: UeStateReleased,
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
