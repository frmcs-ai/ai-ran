// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// HOState is the per-UE handover state machine.
//
// Two arms share the same FSM: source-gNB and target-gNB. Whether
// a given event drives the source arm or target arm depends on
// which side received/sent the PDU — the dispatcher in
// hofsm_wiring.go picks the right Ev*.
//
// Spec reference: TS 38.423 v19.3.0 §8.2 NG-RAN Mobility Procedures.
//
//	§8.2.1 Handover Preparation
//	§8.2.2 SN Status Transfer
//	§8.2.3 Handover Cancel
//	§8.2.8 Handover Success
type HOState uint8

const (
	HOStateIdle             HOState = iota
	HOStatePrepRequestSent          // §8.2.1 source-side: Request sent; T_HandoverPrep running
	HOStatePrepRequestRecv          // §8.2.1 target-side: Request received; building Ack
	HOStateExecutionPending         // §8.2.1 source-side: Ack received; awaiting Success
	HOStateExecutionStarted         // target-side: Ack sent; waiting for UE attach
	HOStateCompleted                // §8.2.8 Handover Success
	HOStateCancelled                // §8.2.3 Cancel sent/received before completion
	HOStateError                    // §8.2.1.4 Abnormal Conditions or Prep Failure
)

// String implements fsm.State.
func (s HOState) String() string {
	switch s {
	case HOStateIdle:
		return "IDLE"
	case HOStatePrepRequestSent:
		return "PREP_REQ_SENT"
	case HOStatePrepRequestRecv:
		return "PREP_REQ_RECV"
	case HOStateExecutionPending:
		return "EXEC_PENDING"
	case HOStateExecutionStarted:
		return "EXEC_STARTED"
	case HOStateCompleted:
		return "COMPLETED"
	case HOStateCancelled:
		return "CANCELLED"
	case HOStateError:
		return "ERROR"
	}
	return fmt.Sprintf("?(%d)", s)
}

// HOEffects is what the FSM calls back into for bookkeeping. PDU
// encoding + send happen in the Peer's existing methods; effects
// are no-ops on the send side, the on* callbacks drive state
// migration in the orchestrator.
type HOEffects interface {
	onHandoverCompleted(srcXnUEID, tgtXnUEID int64)
	onHandoverCancelled(srcXnUEID, tgtXnUEID int64, reason string)
	onHandoverError(srcXnUEID, tgtXnUEID int64, reason string)
}

// HOLogger is the minimal logging surface.
type HOLogger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
}

type hoNopLogger struct{}

func (hoNopLogger) Infof(string, ...any) {}
func (hoNopLogger) Warnf(string, ...any) {}

// newHOMachine builds the per-UE handover FSM.
// srcXnUEID is the Source-NG-RAN-node-UE-XnAP-ID; tgtXnUEID is the
// Target-NG-RAN-node-UE-XnAP-ID (zero until allocated by target).
func newHOMachine(srcXnUEID, tgtXnUEID int64, eff HOEffects, tcfg HOTimerConfig, log HOLogger) *fsm.Machine {
	if log == nil {
		log = hoNopLogger{}
	}
	name := fmt.Sprintf("xn-ho-%d-%d", srcXnUEID, tgtXnUEID)
	return fsm.New(name, HOStateIdle, hoHandler(srcXnUEID, tgtXnUEID, eff, tcfg, log), tcfg.QueueEntries)
}

func hoHandler(srcXnUEID, tgtXnUEID int64, eff HOEffects, tcfg HOTimerConfig, log HOLogger) fsm.Handler {
	return func(s fsm.State, ev fsm.Event) fsm.Action {
		state, _ := s.(HOState)
		log.Infof("[xn-ho-%d-%d] %s + %s", srcXnUEID, tgtXnUEID, state, HOEventName(ev.Type))

		switch ev.Type {

		// ─── §8.2.1 source arm: send Request, await Ack ──────────────
		case EvHandoverRequestSend:
			if state != HOStateIdle {
				return fsm.Action{}
			}
			return fsm.Action{
				Next: HOStatePrepRequestSent,
				Timers: []fsm.TimerOp{{
					ID: TimerHandoverPrep, After: tcfg.prep(),
					OnFire: fsm.Event{Type: EvTimerHandoverPrep},
				}},
			}

		case EvHandoverRequestAckRecv:
			if state != HOStatePrepRequestSent {
				return fsm.Action{}
			}
			return fsm.Action{
				Next: HOStateExecutionPending,
				Timers: []fsm.TimerOp{
					{ID: TimerHandoverPrep, Cancel: true},
					{ID: TimerHandoverExec, After: tcfg.exec(),
						OnFire: fsm.Event{Type: EvTimerHandoverExec}},
				},
			}

		case EvHandoverRequestFailRecv:
			if state != HOStatePrepRequestSent {
				return fsm.Action{}
			}
			log.Warnf("[xn-ho-%d-%d] Preparation Failure → ERROR (§8.2.1.3)", srcXnUEID, tgtXnUEID)
			eff.onHandoverError(srcXnUEID, tgtXnUEID, "preparation-failure")
			return fsm.Action{
				Next:   HOStateError,
				Timers: []fsm.TimerOp{{ID: TimerHandoverPrep, Cancel: true}},
			}

		case EvTimerHandoverPrep:
			if state != HOStatePrepRequestSent {
				return fsm.Action{}
			}
			log.Warnf("[xn-ho-%d-%d] T_HandoverPrep expired → ERROR (§8.2.1.4)", srcXnUEID, tgtXnUEID)
			eff.onHandoverError(srcXnUEID, tgtXnUEID, "preparation-timeout")
			return fsm.Action{Next: HOStateError}

		// ─── §8.2.1 target arm: receive Request, send Ack ───────────
		case EvHandoverRequestRecv:
			if state != HOStateIdle {
				return fsm.Action{}
			}
			return fsm.Action{Next: HOStatePrepRequestRecv}

		case EvHandoverRequestAckSend:
			if state != HOStatePrepRequestRecv {
				return fsm.Action{}
			}
			return fsm.Action{
				Next: HOStateExecutionStarted,
				Timers: []fsm.TimerOp{{
					ID: TimerHandoverExec, After: tcfg.exec(),
					OnFire: fsm.Event{Type: EvTimerHandoverExec},
				}},
			}

		case EvHandoverRequestFailSend:
			if state != HOStatePrepRequestRecv {
				return fsm.Action{}
			}
			log.Warnf("[xn-ho-%d-%d] target sent Preparation Failure → ERROR", srcXnUEID, tgtXnUEID)
			eff.onHandoverError(srcXnUEID, tgtXnUEID, "target-rejected")
			return fsm.Action{Next: HOStateError}

		// ─── §8.2.2 SN Status Transfer (observation only) ───────────
		case EvSNStatusTransferSend, EvSNStatusTransferRecv:
			// No state change — happens during EXEC_PENDING/EXEC_STARTED
			// to align PDCP SNs at target.
			return fsm.Action{}

		// ─── §8.2.8 Handover Success ────────────────────────────────
		case EvHandoverSuccess:
			if state != HOStateExecutionPending && state != HOStateExecutionStarted {
				return fsm.Action{}
			}
			eff.onHandoverCompleted(srcXnUEID, tgtXnUEID)
			return fsm.Action{
				Next:   HOStateCompleted,
				Timers: []fsm.TimerOp{{ID: TimerHandoverExec, Cancel: true}},
			}

		case EvTimerHandoverExec:
			if state != HOStateExecutionPending && state != HOStateExecutionStarted {
				return fsm.Action{}
			}
			log.Warnf("[xn-ho-%d-%d] T_HandoverExec expired → ERROR", srcXnUEID, tgtXnUEID)
			eff.onHandoverError(srcXnUEID, tgtXnUEID, "execution-timeout")
			return fsm.Action{Next: HOStateError}

		// ─── §8.2.3 Handover Cancel ─────────────────────────────────
		case EvHandoverCancelSend, EvHandoverCancelRecv:
			if state == HOStateCompleted || state == HOStateError {
				return fsm.Action{}
			}
			eff.onHandoverCancelled(srcXnUEID, tgtXnUEID, "cancel")
			return fsm.Action{
				Next: HOStateCancelled,
				Timers: []fsm.TimerOp{
					{ID: TimerHandoverPrep, Cancel: true},
					{ID: TimerHandoverExec, Cancel: true},
				},
			}

		// ─── Transport ──────────────────────────────────────────────
		case EvXnAssocLost:
			if state == HOStateCompleted {
				return fsm.Action{}
			}
			eff.onHandoverError(srcXnUEID, tgtXnUEID, "xn-association-lost")
			return fsm.Action{
				Next: HOStateError,
				Timers: []fsm.TimerOp{
					{ID: TimerHandoverPrep, Cancel: true},
					{ID: TimerHandoverExec, Cancel: true},
				},
			}
		}
		return fsm.Action{}
	}
}
