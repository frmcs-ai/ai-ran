// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

// FlowConfig is the per-QoS-Flow input the orchestrator passes
// when calling SendBearerContextSetupWithFlows. It captures the
// QoS information the NGAP layer extracted from
// PDUSessionResourceSetupRequestTransfer plus URLLC behavior the
// libs/qos table applied.
//
// The E1AP setup path uses this to:
//   - tag the bearer with URLLC behavior so the CU-UP enables PDCP
//     duplication (TS 38.323 §5.2.1.2) and a shorter PDCP-SN config
//   - propagate ARP into the BearerContextSetup IEs the CU-UP needs
//     to honour pre-emption (TS 37.483 §8.3.1 GBR QoS Information)
//   - hand the F1AP DRB Setup the matching RLC mode (UM for ultra-
//     low-latency, AM for reliability)
type FlowConfig struct {
	PDUSessionID              uint8
	PDUSessionType            uint8
	SliceSST                  uint8
	SliceSD                   uint32
	SliceSDPresent            bool
	IntegrityProtection       uint8
	ConfidentialityProtection uint8
	NGULAddr                  []byte
	NGULTEID                  uint32
	QFI                       uint8
	FiveQI                    uint8
	URLLC                     bool
	RLCMode                   string // "UM" / "AM" — TS 38.322 §6.2.3
	PDCPDuplication           bool
	ARPPriority               uint8
	PreemptCapability         bool
	PreemptVulnerability      bool
	PDB                       uint16 // packet delay budget (ms)
}

// AnyURLLC reports whether at least one flow needs URLLC behavior.
// Used to short-circuit the URLLC config path at the bearer level.
func AnyURLLC(flows []FlowConfig) bool {
	for _, f := range flows {
		if f.URLLC {
			return true
		}
	}
	return false
}

// HighestPriorityARP returns the lowest (= highest-priority) ARP
// across the provided flows. Used by admission preemption.
// Returns 15 (lowest priority) when the list is empty.
func HighestPriorityARP(flows []FlowConfig) uint8 {
	best := uint8(15)
	for _, f := range flows {
		if f.ARPPriority > 0 && f.ARPPriority < best {
			best = f.ARPPriority
		}
	}
	return best
}
