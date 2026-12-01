// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

// Event types for the per-UE NGAP UE Context FSM; its structure mirrors the
// F1AP and RRC per-UE FSMs.
//
// Spec reference: checked-in local TS 38.413 v19.3.0 clause 8. UE-associated procedures live
// under §8.3, §8.4 (Mobility), §8.6 (NAS Transport).
const (
	// §8.6.1 Initial UE Message — RAN-initiated, first contact.
	EvInitialUeMessageSend = 1 // CU emits INITIAL UE MESSAGE to AMF

	// §8.3.1 Initial Context Setup — AMF-initiated, RAN responds.
	EvInitialCtxSetupRequest  = 2 // INITIAL CONTEXT SETUP REQUEST from AMF
	EvInitialCtxSetupResponse = 3 // RAN replies CONTEXT SETUP RESPONSE
	EvInitialCtxSetupFailure  = 4 // RAN replies CONTEXT SETUP FAILURE

	// §8.3.3 UE Context Release — AMF-initiated.
	EvUeCtxReleaseCommand  = 10 // UE CONTEXT RELEASE COMMAND from AMF
	EvUeCtxReleaseComplete = 11 // RAN replies UE CONTEXT RELEASE COMPLETE

	// §8.3.4 UE Context Modification — AMF-initiated.
	EvUeCtxModRequest  = 20 // UE CONTEXT MODIFICATION REQUEST from AMF
	EvUeCtxModResponse = 21 // RAN replies UE CONTEXT MODIFICATION RESPONSE
	EvUeCtxModFailure  = 22 // RAN replies UE CONTEXT MODIFICATION FAILURE

	// §8.6 NAS Transport — fire-and-forget UL/DL.
	EvDlNasTransport = 30 // DOWNLINK NAS TRANSPORT from AMF
	EvUlNasTransport = 31 // RAN sends UPLINK NAS TRANSPORT

	// Timer expiries.
	EvTimerInitialCtxSetup = 40 // T_NgInitCtxSetup expired
	EvTimerUeCtxRel        = 41 // T_NgUeCtxRel expired
	EvTimerUeCtxMod        = 42 // T_NgUeCtxMod expired

	// Transport.
	EvNgAssocLost = 50 // SCTP association toward AMF dropped (§8.7.4 Reset territory)
)

// UeEventName returns a short label for logs + tests.
func UeEventName(t int) string {
	switch t {
	case EvInitialUeMessageSend:
		return "send(INITIAL UE MESSAGE)"
	case EvInitialCtxSetupRequest:
		return "INITIAL CONTEXT SETUP REQUEST"
	case EvInitialCtxSetupResponse:
		return "send(INITIAL CONTEXT SETUP RESPONSE)"
	case EvInitialCtxSetupFailure:
		return "send(INITIAL CONTEXT SETUP FAILURE)"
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
	case EvDlNasTransport:
		return "DOWNLINK NAS TRANSPORT"
	case EvUlNasTransport:
		return "send(UPLINK NAS TRANSPORT)"
	case EvTimerInitialCtxSetup:
		return "T-NgInitCtxSetup-expired"
	case EvTimerUeCtxRel:
		return "T-NgUeCtxRel-expired"
	case EvTimerUeCtxMod:
		return "T-NgUeCtxMod-expired"
	case EvNgAssocLost:
		return "NG-association-lost"
	}
	return "?"
}
