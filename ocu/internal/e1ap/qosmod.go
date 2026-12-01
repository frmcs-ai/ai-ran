// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Per-bearer QoS modification (TS 37.483 §8.3.2 Bearer Context
// Modification, gNB-CU-CP initiated): the CU-CP retargets a QoS
// flow's 5QI on the CU-UP by carrying an updated FlowMappingInfo
// inside DRB-To-Modify-List-NG-RAN. Driven by the E2SM-RC Style-2
// (QoS flow mapping) control action via the orchestrator.
package e1ap

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
)

// QoSFlowUpdate names one flow retarget: the QFI keeps its identity
// but moves to a new 5QI (and optionally new GBR budget).
type QoSFlowUpdate struct {
	PDUSessionID uint8
	DRBID        uint8
	QFI          uint8
	FiveQI       uint8
	// Optional GBR (kbit/s); zero leaves GBR absent (non-GBR flow).
	GBRDLKbps int64
	GBRULKbps int64
}

// SendBearerContextModificationWithQoS originates the §8.3.2
// modification carrying the updated per-flow QoS parameters.
func (m *Manager) SendBearerContextModificationWithQoS(cucp UEID, upd QoSFlowUpdate) error {
	c := m.bearers.Get(cucp)
	if c == nil {
		return fmt.Errorf("e1ap: unknown CUCP UE %d", cucp)
	}
	req := BuildBearerContextModificationWithQoS(c.CUCPUEID, c.CUUPUEID, upd)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcBearerContextModification, CriticalityReject, req)
	if err != nil {
		return err
	}
	if err := m.sendTo(c.CUUP, 0, enc); err != nil {
		return err
	}
	m.bearerFSM(cucp).Send(fsm.Event{Type: EvBearerModSend})
	m.log.Infof("[e1ap] BearerContextModification (QoS) cucp=%d drb=%d qfi=%d 5qi=%d",
		cucp, upd.DRBID, upd.QFI, upd.FiveQI)
	return nil
}

// BuildBearerContextModificationWithQoS assembles the request PDU.
// Split from Send for testability.
func BuildBearerContextModificationWithQoS(cucp, cuup UEID, upd QoSFlowUpdate) *e1apgen.BearerContextModificationRequest {
	req := &e1apgen.BearerContextModificationRequest{}
	cucpV := e1apgen.GNBCUCPUEE1APID(int64(cucp))
	cuupV := e1apgen.GNBCUUPUEE1APID(int64(cuup))
	req.ProtocolIEs = append(req.ProtocolIEs,
		e1apgen.BearerContextModificationRequestIEsEntry{
			Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPUEE1APID),
			Criticality: e1apgen.Criticality(CriticalityReject),
			Value: e1apgen.BearerContextModificationRequestIEsValue{
				Present:         e1apgen.BearerContextModificationRequestIEsValuePresentGNBCUCPUEE1APID,
				GNBCUCPUEE1APID: &cucpV,
			},
		},
		e1apgen.BearerContextModificationRequestIEsEntry{
			Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUUPUEE1APID),
			Criticality: e1apgen.Criticality(CriticalityReject),
			Value: e1apgen.BearerContextModificationRequestIEsValue{
				Present:         e1apgen.BearerContextModificationRequestIEsValuePresentGNBCUUPUEE1APID,
				GNBCUUPUEE1APID: &cuupV,
			},
		},
	)

	params := e1apgen.QoSFlowLevelQoSParameters{
		QoSCharacteristics: e1apgen.QoSCharacteristics{
			Present: e1apgen.QoSCharacteristicsPresentNonDynamic5QI,
			NonDynamic5QI: &e1apgen.NonDynamic5QIDescriptor{
				FiveQI: int64(upd.FiveQI),
			},
		},
		NGRANallocationRetentionPriority: e1apgen.NGRANAllocationAndRetentionPriority{
			PriorityLevel:           e1apgen.PriorityLevel(8),
			PreEmptionCapability:    e1apgen.PreEmptionCapability(0),
			PreEmptionVulnerability: e1apgen.PreEmptionVulnerability(0),
		},
	}
	if upd.GBRDLKbps > 0 || upd.GBRULKbps > 0 {
		params.GBRQoSFlowInformation = &e1apgen.GBRQoSFlowInformation{
			MaxFlowBitRateDownlink:        e1apgen.BitRate(upd.GBRDLKbps * 1000),
			MaxFlowBitRateUplink:          e1apgen.BitRate(upd.GBRULKbps * 1000),
			GuaranteedFlowBitRateDownlink: e1apgen.BitRate(upd.GBRDLKbps * 1000),
			GuaranteedFlowBitRateUplink:   e1apgen.BitRate(upd.GBRULKbps * 1000),
		}
	}

	drbMod := e1apgen.DRBToModifyListNGRAN{{
		DRBID: e1apgen.DRBID(upd.DRBID),
		FlowMappingInformation: &e1apgen.QoSFlowQoSParameterList{{
			QoSFlowIdentifier:         e1apgen.QoSFlowIdentifier(upd.QFI),
			QoSFlowLevelQoSParameters: params,
		}},
	}}
	modList := e1apgen.PDUSessionResourceToModifyList{{
		PDUSessionID:         e1apgen.PDUSessionID(upd.PDUSessionID),
		DRBToModifyListNGRAN: &drbMod,
	}}
	req.ProtocolIEs = append(req.ProtocolIEs, e1apgen.BearerContextModificationRequestIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdSystemBearerContextModificationRequest),
		Criticality: e1apgen.Criticality(CriticalityIgnore),
		Value: e1apgen.BearerContextModificationRequestIEsValue{
			Present: e1apgen.BearerContextModificationRequestIEsValuePresentSystemBearerContextModificationRequest,
			SystemBearerContextModificationRequest: &e1apgen.SystemBearerContextModificationRequest{
				Present: e1apgen.SystemBearerContextModificationRequestPresentNGRANBearerContextModificationRequest,
				NGRANBearerContextModificationRequest: &[]e1apgen.NGRANBearerContextModificationRequestEntry{{
					Id:          e1apgen.ProtocolIEID(e1apgen.IdPDUSessionResourceToModifyList),
					Criticality: e1apgen.Criticality(CriticalityIgnore),
					Value: e1apgen.NGRANBearerContextModificationRequestValue{
						Present:                        e1apgen.NGRANBearerContextModificationRequestValuePresentPDUSessionResourceToModifyList,
						PDUSessionResourceToModifyList: &modList,
					},
				}},
			},
		},
	})
	return req
}
