// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

// Event types for the per-subscription E2AP FSM on the DU/E2-Node
// side. Phase-6 of the control-plane FSM rollout — mirrors the
// RIC-side ric/internal/e2ap subfsm from the responder angle.
//
// Spec reference: O-RAN.WG3.E2AP-R004-v08.00 §8.2 RIC Functional procedures.
const (
	// §8.2.1 RIC Subscription — RIC initiates; E2 Node responds.
	EvSubscriptionRequest  = 1 // inbound from RIC
	EvSubscriptionResponse = 2 // we sent it
	EvSubscriptionFailure  = 3 // we sent it (reject)

	// §8.2.3 RIC Indication — E2 Node originates (observed in ACTIVE).
	EvIndicationSent = 10

	// §8.2.2 RIC Subscription Delete — RIC initiates; E2 Node responds.
	EvSubscriptionDeleteRequest  = 20 // inbound
	EvSubscriptionDeleteResponse = 21 // we sent it
	EvSubscriptionDeleteFailure  = 22 // we sent it

	// Timer expiries.
	EvTimerSubscription       = 30
	EvTimerSubscriptionDelete = 31

	// Transport.
	EvE2NodeAssocLost = 40 // RIC SCTP association dropped
)

// SubEventName returns a short label for logs + tests.
func SubEventName(t int) string {
	switch t {
	case EvSubscriptionRequest:
		return "RIC SUBSCRIPTION REQUEST"
	case EvSubscriptionResponse:
		return "send(RIC SUBSCRIPTION RESPONSE)"
	case EvSubscriptionFailure:
		return "send(RIC SUBSCRIPTION FAILURE)"
	case EvIndicationSent:
		return "send(RIC INDICATION)"
	case EvSubscriptionDeleteRequest:
		return "RIC SUBSCRIPTION DELETE REQUEST"
	case EvSubscriptionDeleteResponse:
		return "send(RIC SUBSCRIPTION DELETE RESPONSE)"
	case EvSubscriptionDeleteFailure:
		return "send(RIC SUBSCRIPTION DELETE FAILURE)"
	case EvTimerSubscription:
		return "T-Subscription-expired"
	case EvTimerSubscriptionDelete:
		return "T-SubscriptionDelete-expired"
	case EvE2NodeAssocLost:
		return "E2-association-lost"
	}
	return "?"
}
