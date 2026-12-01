// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

// Event types for the per-bearer E1AP Bearer Context FSM. Its structure
// mirrors the F1AP and NGAP UE FSMs.
//
// Spec reference: TS 37.483 v19.3.0 §8.3 Bearer Context Management
// (specs/3gpp/e1/ts_137483v190300p__E1AP.pdf).
const (
	// §8.3.1 Bearer Context Setup — CU-CP initiated.
	EvBearerSetupSend     = 1
	EvBearerSetupResponse = 2
	EvBearerSetupFailure  = 3

	// §8.3.2 Bearer Context Modification — CU-CP initiated.
	EvBearerModSend     = 10
	EvBearerModResponse = 11
	EvBearerModFailure  = 12

	// §8.3.3 Bearer Context Modification Required — CU-UP initiated.
	EvBearerModRequired = 20
	EvBearerModConfirm  = 21

	// §8.3.4 Bearer Context Release — CU-CP initiated.
	EvBearerReleaseSend     = 30
	EvBearerReleaseComplete = 31

	// §8.3.5 Bearer Context Release Request — CU-UP initiated.
	EvBearerReleaseRequest = 40

	// Timer expiries.
	EvTimerBearerSetup = 50 // T_E1BearerSetup expired
	EvTimerBearerMod   = 51 // T_E1BearerMod expired
	EvTimerBearerRel   = 52 // T_E1BearerRel expired

	// Transport.
	EvE1AssocLost = 60 // SCTP E1 association dropped
)

// BearerEventName returns a short label for logs + tests.
func BearerEventName(t int) string {
	switch t {
	case EvBearerSetupSend:
		return "send(Bearer Context Setup Request)"
	case EvBearerSetupResponse:
		return "Bearer Context Setup Response"
	case EvBearerSetupFailure:
		return "Bearer Context Setup Failure"
	case EvBearerModSend:
		return "send(Bearer Context Modification Request)"
	case EvBearerModResponse:
		return "Bearer Context Modification Response"
	case EvBearerModFailure:
		return "Bearer Context Modification Failure"
	case EvBearerModRequired:
		return "Bearer Context Modification Required"
	case EvBearerModConfirm:
		return "send(Bearer Context Modification Confirm)"
	case EvBearerReleaseSend:
		return "send(Bearer Context Release Command)"
	case EvBearerReleaseComplete:
		return "Bearer Context Release Complete"
	case EvBearerReleaseRequest:
		return "Bearer Context Release Request"
	case EvTimerBearerSetup:
		return "T-E1BearerSetup-expired"
	case EvTimerBearerMod:
		return "T-E1BearerMod-expired"
	case EvTimerBearerRel:
		return "T-E1BearerRel-expired"
	case EvE1AssocLost:
		return "E1-association-lost"
	}
	return "?"
}
