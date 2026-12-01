// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"fmt"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
)

// BearerDRBSetup is the identity and QoS mapping decoded from the mandatory
// NG-RAN arm of System-BearerContextSetupRequest.  It is intentionally the
// only input CU-UP admission accepts: local TS 37.483 v17.4.0 defines the PDU
// session, DRB and QoS-flow lists in that request, so none of these identities
// may be invented by the receiving process.
type BearerDRBSetup struct {
	PDUSessionID    uint8
	DRBID           uint8
	QFIs            []uint8
	NGULAddr        []byte
	NGULTEID        uint32
	RLCMode         uint8
	PDCPSNSizeUL    uint8
	PDCPSNSizeDL    uint8
	DiscardTimerMS  uint32
	TReorderingMS   uint32
	PDCPDuplication bool
	DefaultDRB      bool
	SDAPHeaderUL    bool
	SDAPHeaderDL    bool
}

type BearerSetupRequest struct {
	Security                    SecuritySetup
	UEDLAggregateMaximumBitRate uint64
	ServingPLMN                 [3]byte
	ActivityNotificationLevel   uint8
	DRBs                        []BearerDRBSetup
}

// SecuritySetup is the mandatory E1 SecurityInformation decoded by CU-UP.
// Keys and algorithms are copied exactly from the CU-CP request; CU-UP never
// selects or substitutes security material locally.
type SecuritySetup struct {
	CipherAlgorithm    uint8
	IntegrityAlgorithm uint8
	IntegrityPresent   bool
	EncryptionKey      [16]byte
	IntegrityKey       [16]byte
}

// BearerSetup contains every mandatory BearerContextSetupRequest input plus
// the explicit local PDCP/SDAP policy used to build each DRB. Local TS 37.483
// v17.4.0 clause 9.2.2.1 marks SecurityInformation, UE DL Aggregate Maximum
// Bit Rate, Serving PLMN, Activity Notification Level and the System Bearer
// Context Setup Request mandatory; callers cannot omit them through an
// untyped extra-IE escape hatch.
type BearerSetup struct {
	Flows                       []FlowConfig
	Security                    SecuritySetup
	UEDLAggregateMaximumBitRate uint64
	ServingPLMN                 [3]byte
	ActivityNotificationLevel   uint8
	PDCPSNSizeUL                uint8
	PDCPSNSizeDL                uint8
	DiscardTimerMS              uint32
	TReorderingMS               uint32
	SDAPHeaderUL                bool
	SDAPHeaderDL                bool
}

func boolPreemption(v bool) e1apgen.PreEmptionCapability {
	if v {
		return e1apgen.PreEmptionCapability_MayTriggerPreEmption
	}
	return e1apgen.PreEmptionCapability_ShallNotTriggerPreEmption
}

func boolVulnerability(v bool) e1apgen.PreEmptionVulnerability {
	if v {
		return e1apgen.PreEmptionVulnerability_PreEmptable
	}
	return e1apgen.PreEmptionVulnerability_NotPreEmptable
}

func e1RLCMode(mode string) (e1apgen.RLCMode, error) {
	switch mode {
	case "AM":
		return e1apgen.RLCMode_RlcAm, nil
	case "UM":
		return e1apgen.RLCMode_RlcUmBidirectional, nil
	default:
		return 0, fmt.Errorf("unsupported E1 RLC mode %q", mode)
	}
}

// buildSystemBCSetupRequest translates the already-decoded NGAP session and
// QoS policy into the mandatory standard E1 payload. One DRB is allocated per
// session and carries every negotiated QFI for that session. DRB identifiers
// are transaction-local protocol identities, assigned monotonically; session
// and QFI values are copied unchanged from NGAP.
func buildSystemBCSetupRequest(setup BearerSetup) (*e1apgen.SystemBearerContextSetupRequest, error) {
	flows := setup.Flows
	if len(flows) == 0 {
		return nil, fmt.Errorf("E1 bearer setup has no negotiated QoS flows")
	}
	type session struct {
		first FlowConfig
		flows []FlowConfig
	}
	order := make([]uint8, 0)
	bySession := make(map[uint8]*session)
	for _, f := range flows {
		if f.QFI > 63 || f.FiveQI == 0 || f.SliceSST == 0 ||
			(len(f.NGULAddr) != 4 && len(f.NGULAddr) != 16) || f.NGULTEID == 0 {
			return nil, fmt.Errorf("incomplete E1 flow session=%d qfi=%d five_qi=%d sst=%d ng_addr_bytes=%d ng_teid=%#x",
				f.PDUSessionID, f.QFI, f.FiveQI, f.SliceSST, len(f.NGULAddr), f.NGULTEID)
		}
		s := bySession[f.PDUSessionID]
		if s == nil {
			s = &session{first: f}
			bySession[f.PDUSessionID] = s
			order = append(order, f.PDUSessionID)
		} else if s.first.PDUSessionType != f.PDUSessionType || s.first.SliceSST != f.SliceSST ||
			s.first.SliceSD != f.SliceSD || s.first.SliceSDPresent != f.SliceSDPresent || string(s.first.NGULAddr) != string(f.NGULAddr) || s.first.NGULTEID != f.NGULTEID {
			return nil, fmt.Errorf("conflicting E1 session metadata for PDU session %d", f.PDUSessionID)
		}
		s.flows = append(s.flows, f)
	}
	if len(order) > 32 {
		return nil, fmt.Errorf("E1 bearer setup has %d sessions; only 32 DRB identities are available", len(order))
	}

	items := make([]e1apgen.PDUSessionResourceToSetupItem, 0, len(order))
	for i, sid := range order {
		s := bySession[sid]
		qosFlows := make(e1apgen.QoSFlowQoSParameterList, 0, len(s.flows))
		var rlcMode e1apgen.RLCMode
		var duplication bool
		for j, f := range s.flows {
			mode, err := e1RLCMode(f.RLCMode)
			if err != nil {
				return nil, err
			}
			if j == 0 {
				rlcMode = mode
			} else if rlcMode != mode {
				return nil, fmt.Errorf("PDU session %d requires multiple RLC modes on one DRB", sid)
			}
			duplication = duplication || f.PDCPDuplication
			qosFlows = append(qosFlows, e1apgen.QoSFlowQoSParameterItem{
				QoSFlowIdentifier: e1apgen.QoSFlowIdentifier(f.QFI),
				QoSFlowLevelQoSParameters: e1apgen.QoSFlowLevelQoSParameters{
					QoSCharacteristics: e1apgen.QoSCharacteristics{
						Present:       e1apgen.QoSCharacteristicsPresentNonDynamic5QI,
						NonDynamic5QI: &e1apgen.NonDynamic5QIDescriptor{FiveQI: int64(f.FiveQI)},
					},
					NGRANallocationRetentionPriority: e1apgen.NGRANAllocationAndRetentionPriority{
						PriorityLevel:           e1apgen.PriorityLevel(f.ARPPriority),
						PreEmptionCapability:    boolPreemption(f.PreemptCapability),
						PreEmptionVulnerability: boolVulnerability(f.PreemptVulnerability),
					},
				},
			})
		}
		ulSN, err := pdcpSNSize(setup.PDCPSNSizeUL)
		if err != nil {
			return nil, err
		}
		dlSN, err := pdcpSNSize(setup.PDCPSNSizeDL)
		if err != nil {
			return nil, err
		}
		discard, err := discardTimer(setup.DiscardTimerMS)
		if err != nil {
			return nil, err
		}
		reordering, err := tReordering(setup.TReorderingMS)
		if err != nil {
			return nil, err
		}
		pdcp := e1apgen.PDCPConfiguration{
			PDCPSNSizeUL:     ulSN,
			PDCPSNSizeDL:     dlSN,
			RLCMode:          rlcMode,
			DiscardTimer:     &discard,
			TReorderingTimer: &e1apgen.TReorderingTimer{TReordering: reordering},
		}
		if duplication {
			v := e1apgen.PDCPDuplication_True
			pdcp.PDCPDuplication = &v
		}
		sd := []byte(nil)
		if s.first.SliceSDPresent {
			sd = []byte{byte(s.first.SliceSD >> 16), byte(s.first.SliceSD >> 8), byte(s.first.SliceSD)}
		}
		items = append(items, e1apgen.PDUSessionResourceToSetupItem{
			PDUSessionID:   e1apgen.PDUSessionID(sid),
			PDUSessionType: e1apgen.PDUSessionType(s.first.PDUSessionType),
			SNSSAI:         e1apgen.SNSSAI{SST: []byte{s.first.SliceSST}, SD: sd},
			SecurityIndication: e1apgen.SecurityIndication{
				IntegrityProtectionIndication:       e1apgen.IntegrityProtectionIndication(s.first.IntegrityProtection),
				ConfidentialityProtectionIndication: e1apgen.ConfidentialityProtectionIndication(s.first.ConfidentialityProtection),
			},
			NGULUPTNLInformation: e1apgen.UPTNLInformation{
				Present:   e1apgen.UPTNLInformationPresentGTPTunnel,
				GTPTunnel: &e1apgen.GTPTunnel{TransportLayerAddress: e1TunnelAddr(s.first.NGULAddr), GTPTEID: teidBytes(s.first.NGULTEID)},
			},
			DRBToSetupListNGRAN: e1apgen.DRBToSetupListNGRAN{{
				DRBID: e1apgen.DRBID(i + 1),
				SDAPConfiguration: e1apgen.SDAPConfiguration{
					DefaultDRB:   e1apgen.DefaultDRB_True,
					SDAPHeaderUL: sdapUL(setup.SDAPHeaderUL),
					SDAPHeaderDL: sdapDL(setup.SDAPHeaderDL),
				},
				PDCPConfiguration:           pdcp,
				CellGroupInformation:        e1apgen.CellGroupInformation{{CellGroupID: 0}},
				QosFlowInformationToBeSetup: qosFlows,
			}},
		})
	}
	return BuildNGRANSystemRequest(items), nil
}

func pdcpSNSize(bits uint8) (e1apgen.PDCPSNSize, error) {
	switch bits {
	case 12:
		return e1apgen.PDCPSNSize_S12, nil
	case 18:
		return e1apgen.PDCPSNSize_S18, nil
	}
	return 0, fmt.Errorf("unsupported PDCP SN size %d; local TS 37.483 permits 12 or 18 for NR DRBs", bits)
}

func discardTimer(ms uint32) (e1apgen.DiscardTimer, error) {
	values := []uint32{10, 20, 30, 40, 50, 60, 75, 100, 150, 200, 250, 300, 500, 750, 1500}
	for i, v := range values {
		if ms == v {
			return e1apgen.DiscardTimer(i), nil
		}
	}
	return 0, fmt.Errorf("unsupported E1 PDCP discard timer %dms", ms)
}

func tReordering(ms uint32) (e1apgen.TReordering, error) {
	values := []uint32{0, 1, 2, 4, 5, 8, 10, 15, 20, 30, 40, 50, 60, 80, 100, 120, 140, 160, 180, 200, 220, 240, 260, 280, 300, 500, 750, 1000, 1250, 1500, 1750, 2000, 2250, 2500, 2750, 3000}
	for i, v := range values {
		if ms == v {
			return e1apgen.TReordering(i), nil
		}
	}
	return 0, fmt.Errorf("unsupported E1 PDCP t-Reordering %dms", ms)
}

func discardTimerMS(v e1apgen.DiscardTimer) (uint32, error) {
	values := []uint32{10, 20, 30, 40, 50, 60, 75, 100, 150, 200, 250, 300, 500, 750, 1500}
	if int(v) < 0 || int(v) >= len(values) {
		return 0, fmt.Errorf("unsupported E1 PDCP discard timer %s", v.String())
	}
	return values[int(v)], nil
}

func tReorderingMS(v e1apgen.TReordering) (uint32, error) {
	values := []uint32{0, 1, 2, 4, 5, 8, 10, 15, 20, 30, 40, 50, 60, 80, 100, 120, 140, 160, 180, 200, 220, 240, 260, 280, 300, 500, 750, 1000, 1250, 1500, 1750, 2000, 2250, 2500, 2750, 3000}
	if int(v) < 0 || int(v) >= len(values) {
		return 0, fmt.Errorf("unsupported E1 PDCP t-Reordering %s", v.String())
	}
	return values[int(v)], nil
}

func sdapUL(present bool) e1apgen.SDAPHeaderUL {
	if present {
		return e1apgen.SDAPHeaderUL_Present
	}
	return e1apgen.SDAPHeaderUL_Absent
}
func sdapDL(present bool) e1apgen.SDAPHeaderDL {
	if present {
		return e1apgen.SDAPHeaderDL_Present
	}
	return e1apgen.SDAPHeaderDL_Absent
}

func parseSystemBCSetupRequest(sys *e1apgen.SystemBearerContextSetupRequest) (BearerSetupRequest, error) {
	if sys == nil || sys.Present != e1apgen.SystemBearerContextSetupRequestPresentNGRANBearerContextSetupRequest ||
		sys.NGRANBearerContextSetupRequest == nil {
		return BearerSetupRequest{}, fmt.Errorf("missing NG-RAN System-BearerContextSetupRequest")
	}
	var out BearerSetupRequest
	for _, entry := range *sys.NGRANBearerContextSetupRequest {
		if entry.Value.Present != e1apgen.NGRANBearerContextSetupRequestValuePresentPDUSessionResourceToSetupList ||
			entry.Value.PDUSessionResourceToSetupList == nil {
			continue
		}
		for _, sess := range *entry.Value.PDUSessionResourceToSetupList {
			gt := sess.NGULUPTNLInformation.GTPTunnel
			if gt == nil || (len(gt.TransportLayerAddress.Bytes) != 4 && len(gt.TransportLayerAddress.Bytes) != 16) || len(gt.GTPTEID) != 4 || len(sess.DRBToSetupListNGRAN) == 0 {
				return BearerSetupRequest{}, fmt.Errorf("PDU session %d has incomplete NG-U or DRB setup", sess.PDUSessionID)
			}
			for _, drb := range sess.DRBToSetupListNGRAN {
				if drb.DRBID < 1 || len(drb.QosFlowInformationToBeSetup) == 0 {
					return BearerSetupRequest{}, fmt.Errorf("PDU session %d has incomplete DRB/QFI mapping", sess.PDUSessionID)
				}
				if drb.PDCPConfiguration.DiscardTimer == nil || drb.PDCPConfiguration.TReorderingTimer == nil {
					return BearerSetupRequest{}, fmt.Errorf("PDU session %d DRB %d lacks explicit PDCP timers", sess.PDUSessionID, drb.DRBID)
				}
				discardMS, err := discardTimerMS(*drb.PDCPConfiguration.DiscardTimer)
				if err != nil {
					return BearerSetupRequest{}, err
				}
				reorderingMS, err := tReorderingMS(drb.PDCPConfiguration.TReorderingTimer.TReordering)
				if err != nil {
					return BearerSetupRequest{}, err
				}
				ulSN, err := pdcpSNBits(drb.PDCPConfiguration.PDCPSNSizeUL)
				if err != nil {
					return BearerSetupRequest{}, err
				}
				dlSN, err := pdcpSNBits(drb.PDCPConfiguration.PDCPSNSizeDL)
				if err != nil {
					return BearerSetupRequest{}, err
				}
				x := BearerDRBSetup{PDUSessionID: uint8(sess.PDUSessionID), DRBID: uint8(drb.DRBID), NGULAddr: append([]byte(nil), gt.TransportLayerAddress.Bytes...), NGULTEID: teidFromBytes(gt.GTPTEID), RLCMode: uint8(drb.PDCPConfiguration.RLCMode), PDCPSNSizeUL: ulSN, PDCPSNSizeDL: dlSN, DiscardTimerMS: discardMS, TReorderingMS: reorderingMS, PDCPDuplication: drb.PDCPConfiguration.PDCPDuplication != nil, DefaultDRB: drb.SDAPConfiguration.DefaultDRB == e1apgen.DefaultDRB_True, SDAPHeaderUL: drb.SDAPConfiguration.SDAPHeaderUL == e1apgen.SDAPHeaderUL_Present, SDAPHeaderDL: drb.SDAPConfiguration.SDAPHeaderDL == e1apgen.SDAPHeaderDL_Present}
				for _, flow := range drb.QosFlowInformationToBeSetup {
					x.QFIs = append(x.QFIs, uint8(flow.QoSFlowIdentifier))
				}
				out.DRBs = append(out.DRBs, x)
			}
		}
	}
	if len(out.DRBs) == 0 {
		return BearerSetupRequest{}, fmt.Errorf("System-BearerContextSetupRequest contains no admitted DRBs")
	}
	return out, nil
}

func pdcpSNBits(v e1apgen.PDCPSNSize) (uint8, error) {
	switch v {
	case e1apgen.PDCPSNSize_S12:
		return 12, nil
	case e1apgen.PDCPSNSize_S18:
		return 18, nil
	}
	return 0, fmt.Errorf("unsupported NR PDCP SN size %s", v.String())
}
