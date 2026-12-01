// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// BearerState is the per-bearer E1AP Bearer Context state machine
// on the CU-CP side. Mirrors the F1AP per-UE FSM and NGAP per-UE
// FSM shapes.
//
// Spec reference: TS 37.483 v19.3.0 §8.3 Bearer Context Management.
//
//	§8.3.1 Bearer Context Setup           (CU-CP initiated)
//	§8.3.2 Bearer Context Modification    (CU-CP initiated)
//	§8.3.3 Bearer Context Modification Required (CU-UP initiated)
//	§8.3.4 Bearer Context Release         (CU-CP initiated)
//	§8.3.5 Bearer Context Release Request (CU-UP initiated)
type BearerState uint8

const (
	BearerStateIdle      BearerState = iota // pre-Setup
	BearerStateSetupSent                    // §8.3.1 Setup Request sent; T_E1BearerSetup running
	BearerStateActive                       // §8.3.1 Response received; bearer carrying user traffic
	BearerStateModSent                      // §8.3.2 Mod Request sent; T_E1BearerMod running
	BearerStateRelSent                      // §8.3.4 Release Command sent; T_E1BearerRel running
	BearerStateReleased                     // Release Complete received OR assoc loss
	BearerStateError                        // timer expiry or unrecoverable failure
)

// String implements fsm.State.
func (s BearerState) String() string {
	switch s {
	case BearerStateIdle:
		return "IDLE"
	case BearerStateSetupSent:
		return "SETUP_SENT"
	case BearerStateActive:
		return "ACTIVE"
	case BearerStateModSent:
		return "MOD_SENT"
	case BearerStateRelSent:
		return "REL_SENT"
	case BearerStateReleased:
		return "RELEASED"
	case BearerStateError:
		return "ERROR"
	}
	return fmt.Sprintf("?(%d)", s)
}

// BearerEffects is what the FSM calls back into when a transition
// needs to emit a PDU or surface a state change.
type BearerEffects interface {
	sendBearerSetupRequest(cucp UEID) error
	sendBearerModRequest(cucp UEID) error
	sendBearerReleaseCommand(cucp UEID) error
	onBearerActive(cucp UEID)
	onBearerReleased(cucp UEID)
	onBearerError(cucp UEID, reason string)
}

// BearerLogger is the minimal logging surface.
type BearerLogger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
}

type bearerNopLogger struct{}

func (bearerNopLogger) Infof(string, ...any) {}
func (bearerNopLogger) Warnf(string, ...any) {}

// newBearerMachine builds the per-bearer FSM.
func newBearerMachine(cucp UEID, eff BearerEffects, tcfg BearerTimerConfig, log BearerLogger) *fsm.Machine {
	if log == nil {
		log = bearerNopLogger{}
	}
	name := fmt.Sprintf("e1-bearer-%d", cucp)
	return fsm.New(name, BearerStateIdle, bearerHandler(cucp, eff, tcfg, log), tcfg.QueueEntries)
}

func bearerHandler(cucp UEID, eff BearerEffects, tcfg BearerTimerConfig, log BearerLogger) fsm.Handler {
	return func(s fsm.State, ev fsm.Event) fsm.Action {
		state, _ := s.(BearerState)
		log.Infof("[e1-bearer-%d] %s + %s", cucp, state, BearerEventName(ev.Type))

		switch ev.Type {

		// ─── §8.3.1 Bearer Context Setup ────────────────────────────
		case EvBearerSetupSend:
			if state != BearerStateIdle {
				return fsm.Action{}
			}
			if err := eff.sendBearerSetupRequest(cucp); err != nil {
				log.Warnf("[e1-bearer-%d] send Bearer Context Setup Request: %v", cucp, err)
				return fsm.Action{}
			}
			return fsm.Action{
				Next: BearerStateSetupSent,
				Timers: []fsm.TimerOp{{
					ID: TimerBearerSetup, After: tcfg.setup(),
					OnFire: fsm.Event{Type: EvTimerBearerSetup},
				}},
			}

		case EvBearerSetupResponse:
			if state != BearerStateSetupSent {
				return fsm.Action{}
			}
			eff.onBearerActive(cucp)
			return fsm.Action{
				Next:   BearerStateActive,
				Timers: []fsm.TimerOp{{ID: TimerBearerSetup, Cancel: true}},
			}

		case EvBearerSetupFailure:
			// §8.3.1.3 Unsuccessful Operation.
			if state != BearerStateSetupSent {
				return fsm.Action{}
			}
			log.Warnf("[e1-bearer-%d] Setup Failure → ERROR (§8.3.1.3)", cucp)
			eff.onBearerError(cucp, "setup-failure")
			return fsm.Action{
				Next:   BearerStateError,
				Timers: []fsm.TimerOp{{ID: TimerBearerSetup, Cancel: true}},
			}

		case EvTimerBearerSetup:
			// §8.3.1.4 Abnormal Conditions.
			if state != BearerStateSetupSent {
				return fsm.Action{}
			}
			log.Warnf("[e1-bearer-%d] T_E1BearerSetup expired → ERROR (§8.3.1.4)", cucp)
			eff.onBearerError(cucp, "setup-timeout")
			return fsm.Action{Next: BearerStateError}

		// ─── §8.3.2 Bearer Context Modification ─────────────────────
		case EvBearerModSend:
			if state != BearerStateActive {
				return fsm.Action{}
			}
			if err := eff.sendBearerModRequest(cucp); err != nil {
				log.Warnf("[e1-bearer-%d] send Modification Request: %v", cucp, err)
				return fsm.Action{}
			}
			return fsm.Action{
				Next: BearerStateModSent,
				Timers: []fsm.TimerOp{{
					ID: TimerBearerMod, After: tcfg.mod(),
					OnFire: fsm.Event{Type: EvTimerBearerMod},
				}},
			}

		case EvBearerModResponse:
			if state != BearerStateModSent {
				return fsm.Action{}
			}
			return fsm.Action{
				Next:   BearerStateActive,
				Timers: []fsm.TimerOp{{ID: TimerBearerMod, Cancel: true}},
			}

		case EvBearerModFailure:
			// §8.3.2.3 — modification failed but bearer stays active.
			if state != BearerStateModSent {
				return fsm.Action{}
			}
			return fsm.Action{
				Next:   BearerStateActive,
				Timers: []fsm.TimerOp{{ID: TimerBearerMod, Cancel: true}},
			}

		case EvTimerBearerMod:
			if state != BearerStateModSent {
				return fsm.Action{}
			}
			log.Warnf("[e1-bearer-%d] T_E1BearerMod expired → ERROR (§8.3.2.4)", cucp)
			eff.onBearerError(cucp, "mod-timeout")
			return fsm.Action{Next: BearerStateError}

		// ─── §8.3.3 Bearer Context Modification Required (UP-init) ─
		case EvBearerModRequired, EvBearerModConfirm:
			// Inbound from UP; CU-CP confirm is point-in-time. No
			// state machine transition needed.
			return fsm.Action{}

		// ─── §8.3.5 Bearer Context Release Request (UP-init) ────────
		case EvBearerReleaseRequest:
			// UP asks CP to release. The CP responds with §8.3.4
			// Release Command, which is the EvBearerReleaseSend path.
			// No automatic transition here; upper layer decides.
			return fsm.Action{}

		// ─── §8.3.4 Bearer Context Release (CU-CP initiated) ────────
		case EvBearerReleaseSend:
			if state == BearerStateIdle || state == BearerStateReleased || state == BearerStateError {
				return fsm.Action{}
			}
			if err := eff.sendBearerReleaseCommand(cucp); err != nil {
				log.Warnf("[e1-bearer-%d] send Release Command: %v", cucp, err)
				return fsm.Action{}
			}
			return fsm.Action{
				Next: BearerStateRelSent,
				Timers: []fsm.TimerOp{
					{ID: TimerBearerSetup, Cancel: true},
					{ID: TimerBearerMod, Cancel: true},
					{ID: TimerBearerRel, After: tcfg.rel(),
						OnFire: fsm.Event{Type: EvTimerBearerRel}},
				},
			}

		case EvBearerReleaseComplete:
			if state != BearerStateRelSent {
				return fsm.Action{}
			}
			eff.onBearerReleased(cucp)
			return fsm.Action{
				Next:   BearerStateReleased,
				Timers: []fsm.TimerOp{{ID: TimerBearerRel, Cancel: true}},
			}

		case EvTimerBearerRel:
			if state != BearerStateRelSent {
				return fsm.Action{}
			}
			// §8.3.4.3 — force release on timeout.
			log.Warnf("[e1-bearer-%d] T_E1BearerRel expired → RELEASED (forced) (§8.3.4.3)", cucp)
			eff.onBearerReleased(cucp)
			return fsm.Action{Next: BearerStateReleased}

		// ─── Transport-level events ────────────────────────────────
		case EvE1AssocLost:
			eff.onBearerReleased(cucp)
			return fsm.Action{
				Next: BearerStateReleased,
				Timers: []fsm.TimerOp{
					{ID: TimerBearerSetup, Cancel: true},
					{ID: TimerBearerMod, Cancel: true},
					{ID: TimerBearerRel, Cancel: true},
				},
			}
		}
		return fsm.Action{}
	}
}
