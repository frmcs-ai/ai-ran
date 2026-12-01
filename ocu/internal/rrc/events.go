// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrc

// Event types for the per-UE RRC FSM. Each Ev* constant cites the
// TS 38.331 v19.3.0 (2026-08, specs/3gpp/rrc/ts_138331v190300p__NR-RRC.pdf)
// section that triggers it.
//
// Naming convention: Ev<Procedure><Direction>. UL events are inbound
// from F1AP — Initial UL RRC Message Transfer on SRB0 (TS 38.473
// §8.4.1) for first-attach messages, UL RRC Message Transfer on
// SRB1+ (TS 38.473 §8.4.3) for everything after. DL events are
// CU-CP-initiated procedures sent via F1AP DL RRC Message Transfer
// (§8.4.2). EvTimer* events are timer expiries from libs/fsm's
// timer table.
//
// CU-side note: TS 38.331 specifies timers from the UE's perspective.
// We mirror them on the CU as guard timers bounding the network's
// wait for the matching UE response — the wall-clock budget is the
// same since the UE's T-x and the CU's "wait for X" have the same
// procedural meaning.
const (
	// Inbound (UL RRC) — UE → gNB-DU → gNB-CU-CP.
	EvRRCSetupRequest         = 1  // TS 38.331 §5.3.3.3 (UL CCCH SRB0)
	EvRRCSetupComplete        = 2  // TS 38.331 §5.3.3 RRCSetupComplete on UL DCCH SRB1
	EvRRCReestablishmentReq   = 3  // TS 38.331 §5.3.7.4 (UL CCCH SRB0)
	EvRRCReestablishmentComp  = 4  // TS 38.331 §5.3.7.5 (UL DCCH SRB1) — Reception of RRCReestablishment by the UE → it replies Complete
	EvRRCResumeRequest        = 5  // TS 38.331 §5.3.13.3 (UL CCCH SRB0) — UE transmits RRCResumeRequest
	EvRRCResumeComplete       = 6  // TS 38.331 §5.3.13.4 — UE replies Complete after RRCResume
	EvSecurityModeComplete    = 7  // TS 38.331 §5.3.4.3 — UE replies Complete after passing integrity check
	EvSecurityModeFailure     = 8  // TS 38.331 §5.3.4.3 — UE submits SecurityModeFailure if integrity check fails
	EvReconfigurationComplete = 9  // TS 38.331 §5.3.5.3 — UE replies after applying RRCReconfiguration
	EvULInformationTransfer   = 10 // TS 38.331 §5.7.2 (UL NAS bearer)
	EvUECapabilityInformation = 11 // TS 38.331 §5.6.1 (response to UECapabilityEnquiry)

	// CU-CP-internal triggers from upper layers.
	EvSendReconfiguration = 20 // §5.3.5.2 Initiation; Data["withSync"]=bool selects T304 arming
	EvSendRelease         = 21 // §5.3.8.2 Initiation; trigger from NGAP UE Context Release Command (TS 38.413 §8.3.3)
	EvSendSecurityMode    = 22 // §5.3.4.2 Initiation (after NAS security context established by AMF)
	EvSendDLInfoTransfer  = 23 // §5.7.1 DL NAS bearer
	EvF1UEContextReleased = 24 // F1AP UE Context Release Complete (TS 38.473 §8.3.3 gNB-CU initiated)

	// Timer expiries (libs/fsm timer table → Event{Type:EvTimer*}).
	// All four CU guard durations come from TimerConfig; the UE-side timer
	// definitions are in TS 38.331 §7.1.1 "Timers (Informative)".
	EvTimerT300 = 30 // §5.3.3.7 T300 expiry: reset MAC, release MAC config, re-establish RLC, → IDLE
	EvTimerT301 = 31 // §5.3.7.7 T301 expiry or selected cell no longer suitable → IDLE
	EvTimerT304 = 32 // §5.3.5.8.2 T304 expiry → initiate re-establishment procedure
	EvTimerT319 = 33 // §5.3.13.5 Handling of failure to resume RRC Connection (T319 expiry)
)

// EventName maps event IDs to a short label for logs + tests. Add
// here whenever a new EvXxx constant is added above.
func EventName(t int) string {
	switch t {
	case EvRRCSetupRequest:
		return "RRCSetupRequest"
	case EvRRCSetupComplete:
		return "RRCSetupComplete"
	case EvRRCReestablishmentReq:
		return "RRCReestablishmentRequest"
	case EvRRCReestablishmentComp:
		return "RRCReestablishmentComplete"
	case EvRRCResumeRequest:
		return "RRCResumeRequest"
	case EvRRCResumeComplete:
		return "RRCResumeComplete"
	case EvSecurityModeComplete:
		return "SecurityModeComplete"
	case EvSecurityModeFailure:
		return "SecurityModeFailure"
	case EvReconfigurationComplete:
		return "RRCReconfigurationComplete"
	case EvULInformationTransfer:
		return "ULInformationTransfer"
	case EvUECapabilityInformation:
		return "UECapabilityInformation"
	case EvSendReconfiguration:
		return "send(RRCReconfiguration)"
	case EvSendRelease:
		return "send(RRCRelease)"
	case EvSendSecurityMode:
		return "send(SecurityModeCommand)"
	case EvSendDLInfoTransfer:
		return "send(DLInformationTransfer)"
	case EvF1UEContextReleased:
		return "F1UEContextReleased"
	case EvTimerT300:
		return "T300-expired"
	case EvTimerT301:
		return "T301-expired"
	case EvTimerT304:
		return "T304-expired"
	case EvTimerT319:
		return "T319-expired"
	}
	return "?"
}
