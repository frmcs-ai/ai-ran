// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"fmt"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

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

const (
	EvSCTPUp   = 1
	EvSCTPDown = 2
	EvRxPDU    = 3
	EvTimeout  = 4
)

const TimerSetupResponse = "t-e1-setup-response"

type effects interface {
	sendE1SetupRequest() error
	onConnected()
	onDisconnected()
}

func newFSM(name string, fx effects, setupTimeout time.Duration, queueEntries int) *fsm.Machine {
	return fsm.New(name, StateDown, handlerFor(fx, setupTimeout), queueEntries)
}

func handlerFor(fx effects, setupTimeout time.Duration) fsm.Handler {
	return func(state fsm.State, ev fsm.Event) fsm.Action {
		s, _ := state.(State)
		switch ev.Type {
		case EvSCTPUp:
			if s != StateDown {
				return fsm.Action{}
			}
			if err := fx.sendE1SetupRequest(); err != nil {
				return fsm.Action{Next: StateError}
			}
			return fsm.Action{
				Next: StateSetupSent,
				Timers: []fsm.TimerOp{{
					ID: TimerSetupResponse, After: setupTimeout,
					OnFire: fsm.Event{Type: EvTimeout, Data: map[string]any{"timer": TimerSetupResponse}},
				}},
			}

		case EvRxPDU:
			pdu, _ := ev.Data["pdu"].(*DecodedPDU)
			if pdu == nil {
				return fsm.Action{}
			}
			if pdu.ProcedureCode != ProcGNBCUCPE1Setup && pdu.ProcedureCode != ProcGNBCUUPE1Setup {
				return fsm.Action{}
			}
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

		case EvTimeout:
			tk, _ := ev.Data["timer"].(string)
			if tk == TimerSetupResponse && s == StateSetupSent {
				return fsm.Action{Next: StateError}
			}

		case EvSCTPDown:
			fx.onDisconnected()
			return fsm.Action{
				Next:   StateDown,
				Timers: []fsm.TimerOp{{ID: TimerSetupResponse, Cancel: true}},
			}
		}
		return fsm.Action{}
	}
}
