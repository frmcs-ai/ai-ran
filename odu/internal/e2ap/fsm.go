// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"fmt"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// State of the E2 association from the E2 Node side. Mirrors the
// state diagram in O-RAN.WG3.E2AP §7 (E2 General Aspects).
type State uint8

const (
	StateDown State = iota
	StateSetupSent
	StateConnected
	StateError
)

func (s State) String() string {
	switch s {
	case StateDown:
		return "DOWN"
	case StateSetupSent:
		return "SETUP_SENT"
	case StateConnected:
		return "CONNECTED"
	case StateError:
		return "ERROR"
	}
	return fmt.Sprintf("?(%d)", s)
}

// Event types — stable integer constants for trace parsing.
const (
	EvSCTPUp   = 1
	EvSCTPDown = 2
	EvRxPDU    = 3
	EvTimeout  = 4
	EvShutdown = 5
)

const TimerSetupResponse = "t-e2-setup-response"

type effects interface {
	sendE2SetupRequest() error
	onConnected()
	onDisconnected()
}

func newFSM(name string, fx effects, responseTimeout time.Duration, queueEntries int) *fsm.Machine {
	return fsm.New(name, StateDown, handlerFor(fx, responseTimeout), queueEntries)
}

func handlerFor(fx effects, responseTimeout time.Duration) fsm.Handler {
	return func(state fsm.State, ev fsm.Event) fsm.Action {
		s, _ := state.(State)
		switch ev.Type {
		case EvSCTPUp:
			if s != StateDown {
				return fsm.Action{}
			}
			if err := fx.sendE2SetupRequest(); err != nil {
				return fsm.Action{Next: StateError}
			}
			return fsm.Action{
				Next: StateSetupSent,
				Timers: []fsm.TimerOp{{
					ID: TimerSetupResponse, After: responseTimeout,
					OnFire: fsm.Event{Type: EvTimeout, Data: map[string]any{"timer": TimerSetupResponse}},
				}},
			}

		case EvRxPDU:
			pdu, _ := ev.Data["pdu"].(*DecodedPDU)
			if pdu == nil {
				return fsm.Action{}
			}
			return rxPDU(s, pdu, fx)

		case EvTimeout:
			tk, _ := ev.Data["timer"].(string)
			if tk == TimerSetupResponse && s == StateSetupSent {
				return fsm.Action{Next: StateError}
			}
			return fsm.Action{}

		case EvSCTPDown:
			fx.onDisconnected()
			return fsm.Action{
				Next:   StateDown,
				Timers: []fsm.TimerOp{{ID: TimerSetupResponse, Cancel: true}},
			}

		case EvShutdown:
			return fsm.Action{Next: StateDown}
		}
		return fsm.Action{}
	}
}

func rxPDU(s State, pdu *DecodedPDU, fx effects) fsm.Action {
	switch pdu.ProcedureCode {
	case ProcE2Setup:
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			if s != StateSetupSent {
				return fsm.Action{}
			}
			fx.onConnected()
			return fsm.Action{
				Next:   StateConnected,
				Timers: []fsm.TimerOp{{ID: TimerSetupResponse, Cancel: true}},
			}
		case PresentUnsuccessfulOutcome:
			return fsm.Action{
				Next:   StateError,
				Timers: []fsm.TimerOp{{ID: TimerSetupResponse, Cancel: true}},
			}
		}
	}
	return fsm.Action{}
}
