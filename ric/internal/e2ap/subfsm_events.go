// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

// Event types for the per-subscription E2AP RIC FSM. Procedure semantics come
// from O-RAN.WG3.TS.E2AP-R004-v08.00; names bind to the generated E2AP codec,
// while local timer durations remain explicit deployment policy.
const (
	// RIC Subscription — RIC originator.
	EvSubscriptionSend     = 1 // RIC sends RIC SUBSCRIPTION REQUEST
	EvSubscriptionResponse = 2 // E2 Node returns RIC SUBSCRIPTION RESPONSE
	EvSubscriptionFailure  = 3 // E2 Node returns RIC SUBSCRIPTION FAILURE

	// RIC Subscription Delete — RIC originator.
	EvSubscriptionDeleteSend     = 10 // RIC sends RIC SUBSCRIPTION DELETE REQUEST
	EvSubscriptionDeleteResponse = 11 // E2 Node returns DELETE RESPONSE
	EvSubscriptionDeleteFailure  = 12 // E2 Node returns DELETE FAILURE

	// RIC Indication (E2 Node→RIC) — observed in ACTIVE state.
	EvSubscriptionIndication = 20

	// RIC Subscription Modification — point-in-time.
	EvSubscriptionModRequest  = 30
	EvSubscriptionModResponse = 31
	EvSubscriptionModFailure  = 32

	// Timer expiries.
	EvTimerSubscription       = 40 // T_RICSubscription expired
	EvTimerSubscriptionDelete = 41 // T_RICSubscriptionDelete expired

	// Transport.
	EvE2NodeLost = 50 // E2 Node SCTP association dropped
)

// SubEventName returns a short label for logs + tests.
func SubEventName(t int) string {
	switch t {
	case EvSubscriptionSend:
		return "send(RIC SUBSCRIPTION REQUEST)"
	case EvSubscriptionResponse:
		return "RIC SUBSCRIPTION RESPONSE"
	case EvSubscriptionFailure:
		return "RIC SUBSCRIPTION FAILURE"
	case EvSubscriptionDeleteSend:
		return "send(RIC SUBSCRIPTION DELETE REQUEST)"
	case EvSubscriptionDeleteResponse:
		return "RIC SUBSCRIPTION DELETE RESPONSE"
	case EvSubscriptionDeleteFailure:
		return "RIC SUBSCRIPTION DELETE FAILURE"
	case EvSubscriptionIndication:
		return "RIC INDICATION"
	case EvSubscriptionModRequest:
		return "send(RIC SUBSCRIPTION MODIFICATION REQUEST)"
	case EvSubscriptionModResponse:
		return "RIC SUBSCRIPTION MODIFICATION RESPONSE"
	case EvSubscriptionModFailure:
		return "RIC SUBSCRIPTION MODIFICATION FAILURE"
	case EvTimerSubscription:
		return "T-RICSubscription-expired"
	case EvTimerSubscriptionDelete:
		return "T-RICSubscriptionDelete-expired"
	case EvE2NodeLost:
		return "E2-node-lost"
	}
	return "?"
}
