// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"fmt"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// State of the F1-C association from the O-DU side (TS 38.473 §8.2.3
// F1 Setup procedure + general lifecycle).
type State uint8

const (
	StateDown           State = iota // no SCTP association
	StateSetupSent                   // F1 Setup Request sent, awaiting outcome
	StateConnected                   // F1 Setup Response received; association live
	StateConfigUpdate                // gNB-DU Configuration Update outstanding
	StateError                       // setup attempts exhausted, awaiting reset
	StateSetupRetryWait              // local backoff before re-attempting F1 Setup (§8.2.3.3)
)

// String makes State satisfy fsm.State.
func (s State) String() string {
	switch s {
	case StateDown:
		return "DOWN"
	case StateSetupSent:
		return "SETUP_SENT"
	case StateConnected:
		return "CONNECTED"
	case StateConfigUpdate:
		return "CONFIG_UPDATE"
	case StateError:
		return "ERROR"
	case StateSetupRetryWait:
		return "SETUP_RETRY_WAIT"
	}
	return fmt.Sprintf("?(%d)", s)
}

// Event types for the F1AP machine. Numeric constants are stable for
// log/trace parsing.
const (
	EvSCTPUp   = 1 // SCTP association established
	EvSCTPDown = 2 // SCTP association lost
	EvRxPDU    = 3 // ingress F1AP PDU; Data["pdu"] = *DecodedPDU
	EvTimeout  = 4 // generic timeout; Data["timer"] = string
	EvShutdown = 5 // operator/initialiser-driven shutdown
)

// Timer IDs.
const (
	TimerSetupResponse = "t-f1-setup-response" // configured local response guard
	TimerSetupRetry    = "t-f1-setup-retry"    // TS 38.473 §8.2.3.3 — wait before re-initiating F1 Setup
)

// ProcTimerConfig holds explicit local supervision and retry policy.
// TS 38.473 §8.2.3.3 only fixes the lower-bound semantics of a received
// Time To Wait IE; §8.2.3.4 says abnormal conditions are not applicable
// and does not specify wall-clock timer values. Config.Validate therefore
// requires every local choice instead of manufacturing defaults here.
type ProcTimerConfig struct {
	ResponseTimeout   time.Duration
	MaxRetries        int
	BackoffInitial    time.Duration
	BackoffMax        time.Duration
	MissingTimeToWait time.Duration
}

// retryDelay computes the exponential-backoff delay before setup
// attempt N (1-based), honouring `atLeast` — the Time To Wait IE the
// peer supplied in F1 Setup Failure (TS 38.473 §8.2.3.3: the DU
// shall wait at least the indicated time).
func retryDelay(tc ProcTimerConfig, attempt int, atLeast time.Duration) time.Duration {
	d := tc.BackoffInitial
	for i := 1; i < attempt; i++ {
		// Avoid time.Duration overflow before applying the configured cap.
		if d >= tc.BackoffMax-d {
			d = tc.BackoffMax
			break
		}
		d += d
	}
	if d > tc.BackoffMax {
		d = tc.BackoffMax
	}
	if d < atLeast {
		d = atLeast
	}
	return d
}

// New constructs the F1AP FSM. The caller's `effects` interface is
// invoked on transitions for side effects (Send, etc.) — the FSM
// itself stays I/O-free.
func newFSM(name string, fx effects, tc ProcTimerConfig, queueEntries int) *fsm.Machine {
	h := handlerFor(fx, tc)
	return fsm.New(name, StateDown, h, queueEntries)
}

// effects is the contract the FSM expects from the Manager: outbound
// sends + state-change notifications. Kept minimal so the FSM is
// trivial to unit-test in isolation.
type effects interface {
	sendF1SetupRequest() error
	onConnected()
	onDisconnected()
	// setupFailureWaitHint surfaces the Time To Wait IE (seconds →
	// duration) from the most recent F1 Setup Failure, or 0
	// (TS 38.473 §9.2.1.5 TimeToWait).
	setupFailureWaitHint() time.Duration
	// onSetupExhausted fires once when every allowed F1 Setup
	// attempt has failed (timeout or Failure outcome) and the FSM
	// parks in ERROR.
	onSetupExhausted(reason string)
}

func handlerFor(fx effects, tc ProcTimerConfig) fsm.Handler {
	// attempt counts failed F1 Setup attempts since the association
	// came up. Owned exclusively by the Machine's loop goroutine —
	// no locking needed (libs/fsm single-mutator discipline).
	attempt := 0

	armResponse := fsm.TimerOp{
		ID: TimerSetupResponse, After: tc.ResponseTimeout,
		OnFire: fsm.Event{Type: EvTimeout, Data: map[string]any{"timer": TimerSetupResponse}},
	}
	cancelAll := []fsm.TimerOp{
		{ID: TimerSetupResponse, Cancel: true},
		{ID: TimerSetupRetry, Cancel: true},
	}

	// scheduleRetry moves to SETUP_RETRY_WAIT (bounded attempts) or
	// ERROR once retries are exhausted. TS 38.473 §8.2.3.3 governs
	// failure outcomes carrying Time To Wait; no-response retry is
	// explicit local liveness policy.
	scheduleRetry := func(reason string, atLeast time.Duration) fsm.Action {
		attempt++
		if attempt > tc.MaxRetries {
			fx.onSetupExhausted(reason)
			return fsm.Action{Next: StateError, Timers: cancelAll}
		}
		d := retryDelay(tc, attempt, atLeast)
		return fsm.Action{
			Next: StateSetupRetryWait,
			Timers: []fsm.TimerOp{
				{ID: TimerSetupResponse, Cancel: true},
				{
					ID: TimerSetupRetry, After: d,
					OnFire: fsm.Event{Type: EvTimeout, Data: map[string]any{"timer": TimerSetupRetry}},
				},
			},
		}
	}

	return func(state fsm.State, ev fsm.Event) fsm.Action {
		s, _ := state.(State)
		switch ev.Type {
		case EvSCTPUp:
			if s != StateDown {
				return fsm.Action{}
			}
			attempt = 0
			if err := fx.sendF1SetupRequest(); err != nil {
				return fsm.Action{Next: StateError}
			}
			return fsm.Action{Next: StateSetupSent, Timers: []fsm.TimerOp{armResponse}}

		case EvRxPDU:
			pdu, _ := ev.Data["pdu"].(*DecodedPDU)
			if pdu == nil {
				return fsm.Action{}
			}
			switch pdu.ProcedureCode {
			case ProcF1Setup:
				switch pdu.Present {
				case PresentSuccessfulOutcome:
					if s != StateSetupSent {
						return fsm.Action{}
					}
					attempt = 0
					fx.onConnected()
					return fsm.Action{Next: StateConnected, Timers: cancelAll}
				case PresentUnsuccessfulOutcome:
					if s != StateSetupSent {
						return fsm.Action{}
					}
					// §8.2.3.3: honour Time To Wait before the
					// bounded re-attempt.
					return scheduleRetry("setup-failure", fx.setupFailureWaitHint())
				}
			case ProcErrorIndication:
				// Per TS 38.473 §8.2.2.2 we may stay up; the local
				// message the peer rejected is handled in the
				// Manager (ErrorIndication correlation).
				return fsm.Action{}
			}
			return fsm.Action{}

		case EvTimeout:
			timer, _ := ev.Data["timer"].(string)
			switch {
			case timer == TimerSetupResponse && s == StateSetupSent:
				// TS 38.473 §8.2.3.4 is "Not applicable" and fixes no
				// timer. This configured local liveness guard treats a
				// missing response as a failed attempt.
				return scheduleRetry("setup-timeout", 0)
			case timer == TimerSetupRetry && s == StateSetupRetryWait:
				if err := fx.sendF1SetupRequest(); err != nil {
					fx.onSetupExhausted("setup-send-error")
					return fsm.Action{Next: StateError}
				}
				return fsm.Action{Next: StateSetupSent, Timers: []fsm.TimerOp{armResponse}}
			}
			return fsm.Action{}

		case EvSCTPDown:
			attempt = 0
			fx.onDisconnected()
			return fsm.Action{Next: StateDown, Timers: cancelAll}

		case EvShutdown:
			return fsm.Action{Next: StateDown, Timers: cancelAll}
		}
		return fsm.Action{}
	}
}
