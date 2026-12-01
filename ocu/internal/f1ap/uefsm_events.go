// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

// Event types for the per-UE F1AP UE Context FSM. Its structure mirrors the
// RRC per-UE FSM.
//
// Spec reference: TS 38.473 v19.3.0 §8.3 UE Context Management
// (specs/3gpp/ran/ts_138473v190300p__F1AP.pdf).
//
// Naming convention: Ev<Procedure><Direction>. "Send" prefix means a
// CU-CP-initiated PDU that we're about to ship to the DU.
// "Resp"/"Failure"/"Complete" are inbound PDUs from the DU.
//
// All UE-related events carry the CU-UE F1AP ID in Event.Data["cu_ue"]
// (uint32). Inbound events additionally carry the SCTP assoc + stream
// IDs for correlation.
const (
	// UE Context Setup (TS 38.473 §8.3.1)
	EvUeCtxSetupSend     = 1 // CU sends UE CONTEXT SETUP REQUEST
	EvUeCtxSetupResponse = 2 // DU replies UE CONTEXT SETUP RESPONSE
	EvUeCtxSetupFailure  = 3 // DU replies UE CONTEXT SETUP FAILURE

	// UE Context Release (TS 38.473 §8.3.3 — gNB-CU initiated)
	EvUeCtxReleaseSend     = 10 // CU sends UE CONTEXT RELEASE COMMAND
	EvUeCtxReleaseComplete = 11 // DU replies UE CONTEXT RELEASE COMPLETE

	// UE Context Modification (TS 38.473 §8.3.4 — gNB-CU initiated)
	EvUeCtxModSend     = 20 // CU sends UE CONTEXT MODIFICATION REQUEST
	EvUeCtxModResponse = 21 // DU replies UE CONTEXT MODIFICATION RESPONSE
	EvUeCtxModFailure  = 22 // DU replies UE CONTEXT MODIFICATION FAILURE

	// UE Context Modification Required (TS 38.473 §8.3.5 — gNB-DU initiated)
	EvUeCtxModRequired = 30 // DU asks CU to apply a modification
	EvUeCtxModConfirm  = 31 // CU responds Confirm
	EvUeCtxModRefuse   = 32 // CU responds Refuse

	// Timer expiries (libs/fsm timer table → Event{Type:EvTimer*}).
	EvTimerUeCtxSetup = 40 // T_UeCtxSetup expired
	EvTimerUeCtxRel   = 41 // T_UeCtxRel expired
	EvTimerUeCtxMod   = 42 // T_UeCtxMod expired

	// Transport.
	EvF1AssocLost = 50 // SCTP association dropped (cf. TS 38.473 §8.2.1)
)

// UeEventName returns a short label for logs + tests. Keep in sync
// with the constants above.
func UeEventName(t int) string {
	switch t {
	case EvUeCtxSetupSend:
		return "send(UEContextSetupRequest)"
	case EvUeCtxSetupResponse:
		return "UEContextSetupResponse"
	case EvUeCtxSetupFailure:
		return "UEContextSetupFailure"
	case EvUeCtxReleaseSend:
		return "send(UEContextReleaseCommand)"
	case EvUeCtxReleaseComplete:
		return "UEContextReleaseComplete"
	case EvUeCtxModSend:
		return "send(UEContextModificationRequest)"
	case EvUeCtxModResponse:
		return "UEContextModificationResponse"
	case EvUeCtxModFailure:
		return "UEContextModificationFailure"
	case EvUeCtxModRequired:
		return "UEContextModificationRequired"
	case EvUeCtxModConfirm:
		return "UEContextModificationConfirm"
	case EvUeCtxModRefuse:
		return "UEContextModificationRefuse"
	case EvTimerUeCtxSetup:
		return "T-UeCtxSetup-expired"
	case EvTimerUeCtxRel:
		return "T-UeCtxRel-expired"
	case EvTimerUeCtxMod:
		return "T-UeCtxMod-expired"
	case EvF1AssocLost:
		return "F1-association-lost"
	}
	return "?"
}
