// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

// Event types for the per-UE F1AP DU-side state machine (Phase 5
// of the control-plane FSM rollout; mirrors ocu/internal/f1ap but
// from the responder side).
//
// Spec reference: TS 38.473 v19.3.0 §8.3 UE Context Management.
//
// Event direction convention from the DU side:
//   *Inbound  — request arrived from CU (we respond)
//   *Outbound — we initiated something toward CU (e.g. Initial UL RRC)
const (
	// §8.4.1 Initial UL RRC Message Transfer (DU originates).
	EvInitialULRRCSent = 1

	// §8.3.1 UE Context Setup (CU initiates; DU responds).
	EvUeCtxSetupRequest  = 10
	EvUeCtxSetupResponse = 11 // we sent it
	EvUeCtxSetupFailure  = 12 // we sent it

	// §8.3.3 UE Context Release (CU initiates; DU responds).
	EvUeCtxReleaseCommand  = 20
	EvUeCtxReleaseComplete = 21 // we sent it

	// §8.3.4 UE Context Modification (CU initiates; DU responds).
	EvUeCtxModRequest  = 30
	EvUeCtxModResponse = 31 // we sent it
	EvUeCtxModFailure  = 32 // we sent it

	// Timer expiries (DU-side guard for staying-too-long-in-flight).
	EvTimerUeCtxSetup = 40
	EvTimerUeCtxMod   = 41
	EvTimerUeCtxRel   = 42

	// Transport.
	EvF1AssocLost = 50 // CU disconnected
)

// UeEventName returns a short label for logs + tests.
func UeEventName(t int) string {
	switch t {
	case EvInitialULRRCSent:
		return "send(Initial UL RRC Message Transfer)"
	case EvUeCtxSetupRequest:
		return "UE CONTEXT SETUP REQUEST"
	case EvUeCtxSetupResponse:
		return "send(UE CONTEXT SETUP RESPONSE)"
	case EvUeCtxSetupFailure:
		return "send(UE CONTEXT SETUP FAILURE)"
	case EvUeCtxReleaseCommand:
		return "UE CONTEXT RELEASE COMMAND"
	case EvUeCtxReleaseComplete:
		return "send(UE CONTEXT RELEASE COMPLETE)"
	case EvUeCtxModRequest:
		return "UE CONTEXT MODIFICATION REQUEST"
	case EvUeCtxModResponse:
		return "send(UE CONTEXT MODIFICATION RESPONSE)"
	case EvUeCtxModFailure:
		return "send(UE CONTEXT MODIFICATION FAILURE)"
	case EvTimerUeCtxSetup:
		return "T-UeCtxSetup-expired"
	case EvTimerUeCtxMod:
		return "T-UeCtxMod-expired"
	case EvTimerUeCtxRel:
		return "T-UeCtxRel-expired"
	case EvF1AssocLost:
		return "F1-association-lost"
	}
	return "?"
}
