// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	runtime "github.com/makemytechnology/asn1go/pkg/runtime"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

// f1TunnelAddr wraps raw transport-address bytes as the F1AP BIT
// STRING flavour.
func f1TunnelAddr(b []byte) f1apgen.TransportLayerAddress {
	return f1apgen.TransportLayerAddress(runtime.BitString{
		Bytes:     append([]byte(nil), b...),
		BitLength: uint64(len(b) * 8),
	})
}

// arpNoPriority is TS 38.473 PriorityLevel's own "no-priority"
// member: the ASN.1 is INTEGER { spare (0), highest (1), lowest (14),
// no-priority (15) } (0..15), so 15 is the value that says "the AMF
// gave no ARP", and 0 is the reserved spare that must not be sent.
const arpNoPriority = 15

// arpFor maps a flow's decoded ARP onto the F1AP
// NGRAN Allocation and Retention Priority IE.
//
// The values are DERIVED from what the AMF sent, not chosen here.
// This builder used to write PriorityLevel(8) with pre-emption
// capability and vulnerability both 0 for every DRB regardless of the
// flow, so the DU scheduled every bearer at one priority and no bearer
// was ever marked pre-emptable — while the CU-UP was being told the
// real ARP over E1. Two halves of one bearer, two different answers.
//
// TS 38.473 declares the two flags
// "Pre-emptionCapability ::= ENUMERATED { shall-not-trigger-pre-emption,
// may-trigger-pre-emption }" and
// "Pre-emptionVulnerability ::= ENUMERATED { not-pre-emptable,
// pre-emptable }", so false is index 0 and true index 1 in each.
func arpFor(f FlowConfig) f1apgen.NGRANAllocationAndRetentionPriority {
	prio := int64(f.ARPPriority)
	if f.ARPPriority == 0 {
		// 0 is "spare" and is not a priority a UE may be given.
		prio = arpNoPriority
	}
	cap0 := int64(0)
	if f.PreemptCapability {
		cap0 = 1
	}
	vul := int64(0)
	if f.PreemptVulnerability {
		vul = 1
	}
	return f1apgen.NGRANAllocationAndRetentionPriority{
		PriorityLevel:           f1apgen.PriorityLevel(prio),
		PreEmptionCapability:    f1apgen.PreEmptionCapability(cap0),
		PreEmptionVulnerability: f1apgen.PreEmptionVulnerability(vul),
	}
}

// qosInformationFor builds the mandatory QoSInformation CHOICE of a
// DRBs-To-Be-Setup(-Mod)-Item on its NR arm: the DRB-Information
// choice extension (TS 38.473 §9.3.1.45) with a non-dynamic 5QI
// descriptor, the flow's ARP and the flow's QFI mapped to the DRB.
// SST follows the URLLC flag (TS 23.501 §5.15.2: SST 2 = URLLC,
// SST 1 = eMBB).
func qosInformationFor(f FlowConfig) f1apgen.QoSInformation {
	sst := byte(1)
	if f.URLLC {
		sst = 2
	}
	params := f1apgen.QoSFlowLevelQoSParameters{
		QoSCharacteristics: f1apgen.QoSCharacteristics{
			Present: f1apgen.QoSCharacteristicsPresentNonDynamic5QI,
			NonDynamic5QI: &f1apgen.NonDynamic5QIDescriptor{
				FiveQI: int64(f.FiveQI),
			},
		},
		NGRANallocationRetentionPriority: arpFor(f),
	}
	return f1apgen.QoSInformation{
		Present: f1apgen.QoSInformationPresentChoiceExtension,
		ChoiceExtension: &f1apgen.QoSInformationExtIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdDRBInformation),
			Criticality: f1apgen.Criticality(CriticalityIgnore),
			Value: f1apgen.QoSInformationExtIEsValue{
				Present: f1apgen.QoSInformationExtIEsValuePresentDRBInformation,
				DRBInformation: &f1apgen.DRBInformation{
					DRBQoS: params,
					SNSSAI: f1apgen.SNSSAI{SST: []byte{sst}},
					FlowsMappedToDRBList: f1apgen.FlowsMappedToDRBList{{
						QoSFlowIdentifier:         f1apgen.QoSFlowIdentifier(f.QFI),
						QoSFlowLevelQoSParameters: params,
					}},
				},
			},
		},
	}
}

// FlowConfig is the per-QoS-Flow input the orchestrator passes
// when building DRB-To-Be-Setup IEs. Mirror of the e1ap.FlowConfig
// shape but kept package-local so f1ap doesn't depend on e1ap.
//
// The orchestrator copies fields across; the URLLC flag drives RLC
// mode and PDCP duplication.
type FlowConfig struct {
	PDUSessionID    uint8
	QFI             uint8
	FiveQI          uint8
	URLLC           bool
	RLCMode         string // "UM" / "AM" — TS 38.322 §6.2.3
	PDCPDuplication bool

	// Allocation and Retention Priority, decoded from the AMF's NGAP
	// PDU Session Resource Setup (ngap.FlowProfile). The same three
	// values already reach the CU-UP through e1ap.FlowConfig; they
	// belong here so the DU is told the same thing, instead of the
	// builder writing a second, different ARP of its own.
	//
	// ARPPriority is TS 38.473 §9.3.1.x PriorityLevel, declared
	// INTEGER { spare (0), highest (1), lowest (14), no-priority (15) }
	// (0..15).
	ARPPriority          uint8
	PreemptCapability    bool
	PreemptVulnerability bool
}

// RLCModeFor returns the F1AP RLCMode enum for a flow config.
// URLLC flows with RLC=UM map to UM-Bidirectional; otherwise AM.
//
// Spec: TS 38.473 §9.3.1.65 RLCMode + TS 38.322 §6.2.3.
func RLCModeFor(f FlowConfig) f1apgen.RLCMode {
	if f.RLCMode == "UM" {
		return f1apgen.RLCMode_RlcUmBidirectional
	}
	return f1apgen.RLCMode_RlcAm
}

// DRBTunnel is the CU-UP-side F1-U UL tunnel for one DRB — the
// endpoint the DU must send UL PDCP PDUs toward (TS 38.473
// §9.3.1.32 ULUPTNLInformation-ToBeSetup-List). The orchestrator
// fills it from the E1 BearerContextSetupResponse handoff.
type DRBTunnel struct {
	DRBID uint8
	Addr  []byte // transport address (4B IPv4 / 16B IPv6)
	TEID  uint32
}

// SendUEContextModificationForFlows is the URLLC-aware variant of
// SendUEContextModificationRequest — it builds the DRBs-To-Be-
// Setup-Mod-List from the supplied flow configs (RLC mode + DRB
// IDs) and emits the modification.
func (m *Manager) SendUEContextModificationForFlows(cuUEID UEID, flows []FlowConfig) error {
	return m.SendUEContextModificationWithTunnels(cuUEID, flows, nil)
}

// SendUEContextModificationWithTunnels is the E1→F1 handoff
// variant: each DRB additionally carries the CU-UP's UL F1-U GTP
// tunnel so the DU knows where to send UL traffic.
func (m *Manager) SendUEContextModificationWithTunnels(cuUEID UEID, flows []FlowConfig, tunnels []DRBTunnel) error {
	var extra []f1apgen.UEContextModificationRequestIEsEntry
	if entry, ok := BuildDRBsToBeSetupWithTunnels(flows, tunnels); ok {
		extra = append(extra, entry)
	}
	return m.SendUEContextModificationRequest(cuUEID, extra)
}

// BuildDRBsToBeSetup builds the DRBs-To-Be-Setup-List IE entry for
// a UE Context Modification Request carrying URLLC-aware DRB
// config.
//
// Returns the wrapped IE entry ready to append to the
// UEContextModificationRequest ProtocolIEs slice. Returns the zero
// IE if there are no flows.
//
// Spec reference: TS 38.473 §9.2.2.7 UE CONTEXT MODIFICATION
// REQUEST + §9.3.1.32 DRBs-To-Be-Setup-Mod-Item.
func BuildDRBsToBeSetup(flows []FlowConfig) (f1apgen.UEContextModificationRequestIEsEntry, bool) {
	return BuildDRBsToBeSetupWithTunnels(flows, nil)
}

// BuildDRBsToBeSetupWithTunnels additionally attaches each DRB's UL
// F1-U tunnel (§9.3.1.32 ULUPTNLInformation-ToBeSetup-List) when a
// matching DRBTunnel is supplied.
func BuildDRBsToBeSetupWithTunnels(flows []FlowConfig, tunnels []DRBTunnel) (f1apgen.UEContextModificationRequestIEsEntry, bool) {
	if len(flows) == 0 {
		return f1apgen.UEContextModificationRequestIEsEntry{}, false
	}
	byDRB := map[uint8]DRBTunnel{}
	for _, t := range tunnels {
		byDRB[t.DRBID] = t
	}
	list := make(f1apgen.DRBsToBeSetupModList, 0, len(flows))
	for i, f := range flows {
		drbID := f1apgen.DRBID(int64(i + 1))
		mode := RLCModeFor(f)
		item := f1apgen.DRBsToBeSetupModItem{
			DRBID:          drbID,
			RLCMode:        mode,
			QoSInformation: qosInformationFor(f),
		}
		if t, ok := byDRB[uint8(i+1)]; ok && len(t.Addr) > 0 {
			item.ULUPTNLInformationToBeSetupList = f1apgen.ULUPTNLInformationToBeSetupList{{
				ULUPTNLInformation: f1apgen.UPTransportLayerInformation{
					Present: f1apgen.UPTransportLayerInformationPresentGTPTunnel,
					GTPTunnel: &f1apgen.GTPTunnel{
						TransportLayerAddress: f1TunnelAddr(t.Addr),
						GTPTEID:               f1apgen.GTPTEID{byte(t.TEID >> 24), byte(t.TEID >> 16), byte(t.TEID >> 8), byte(t.TEID)},
					},
				},
			}}
		}
		list = append(list, f1apgen.DRBsToBeSetupModItemIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdDRBsToBeSetupModItem),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.DRBsToBeSetupModItemIEsValue{
				Present:              f1apgen.DRBsToBeSetupModItemIEsValuePresentDRBsToBeSetupModItem,
				DRBsToBeSetupModItem: &item,
			},
		})
	}
	return f1apgen.UEContextModificationRequestIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdDRBsToBeSetupModList),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextModificationRequestIEsValue{
			Present:              f1apgen.UEContextModificationRequestIEsValuePresentDRBsToBeSetupModList,
			DRBsToBeSetupModList: &list,
		},
	}, true
}
