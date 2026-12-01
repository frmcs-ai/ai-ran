// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"fmt"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// F1DLTunnel is the DU-owned F1-U endpoint learned from the successful F1
// UE Context Modification. It is conveyed to CU-UP in DRB-To-Modify
// DL-UP-Parameters (local TS 37.483 v17.4.0 clause 9.3.3.7).
type F1DLTunnel struct {
	PDUSessionID uint8
	DRBID        uint8
	Addr         []byte
	TEID         uint32
}

func (m *Manager) SendBearerContextModificationWithF1DLTunnels(cucp UEID, tunnels []F1DLTunnel) error {
	c := m.bearers.Get(cucp)
	if c == nil {
		return fmt.Errorf("e1ap: unknown CUCP UE %d", cucp)
	}
	if len(tunnels) == 0 {
		return fmt.Errorf("e1ap: no DU downlink F1-U tunnels")
	}
	req, err := buildF1DLTunnelModification(c.CUCPUEID, c.CUUPUEID, tunnels)
	if err != nil {
		return err
	}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcBearerContextModification, CriticalityReject, req)
	if err != nil {
		return err
	}
	if err := m.sendTo(c.CUUP, 0, enc); err != nil {
		return err
	}
	m.bearerFSM(cucp).Send(fsm.Event{Type: EvBearerModSend})
	return nil
}

func buildF1DLTunnelModification(cucp, cuup UEID, tunnels []F1DLTunnel) (*e1apgen.BearerContextModificationRequest, error) {
	req := &e1apgen.BearerContextModificationRequest{}
	cucpV, cuupV := e1apgen.GNBCUCPUEE1APID(cucp), e1apgen.GNBCUUPUEE1APID(cuup)
	req.ProtocolIEs = append(req.ProtocolIEs,
		e1apgen.BearerContextModificationRequestIEsEntry{Id: e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPUEE1APID), Criticality: e1apgen.Criticality(CriticalityReject), Value: e1apgen.BearerContextModificationRequestIEsValue{Present: e1apgen.BearerContextModificationRequestIEsValuePresentGNBCUCPUEE1APID, GNBCUCPUEE1APID: &cucpV}},
		e1apgen.BearerContextModificationRequestIEsEntry{Id: e1apgen.ProtocolIEID(e1apgen.IdGNBCUUPUEE1APID), Criticality: e1apgen.Criticality(CriticalityReject), Value: e1apgen.BearerContextModificationRequestIEsValue{Present: e1apgen.BearerContextModificationRequestIEsValuePresentGNBCUUPUEE1APID, GNBCUUPUEE1APID: &cuupV}},
	)
	bySession := map[uint8]*e1apgen.DRBToModifyListNGRAN{}
	order := []uint8{}
	for _, tunnel := range tunnels {
		if tunnel.PDUSessionID == 0 || tunnel.DRBID == 0 || tunnel.TEID == 0 || (len(tunnel.Addr) != 4 && len(tunnel.Addr) != 16) {
			return nil, fmt.Errorf("e1ap: incomplete DU F1-U tunnel")
		}
		list := bySession[tunnel.PDUSessionID]
		if list == nil {
			x := e1apgen.DRBToModifyListNGRAN{}
			list = &x
			bySession[tunnel.PDUSessionID] = list
			order = append(order, tunnel.PDUSessionID)
		}
		*list = append(*list, e1apgen.DRBToModifyItemNGRAN{DRBID: e1apgen.DRBID(tunnel.DRBID), DLUPParameters: &e1apgen.UPParameters{{CellGroupID: 0, UPTNLInformation: e1apgen.UPTNLInformation{Present: e1apgen.UPTNLInformationPresentGTPTunnel, GTPTunnel: &e1apgen.GTPTunnel{TransportLayerAddress: e1TunnelAddr(tunnel.Addr), GTPTEID: teidBytes(tunnel.TEID)}}}}})
	}
	mods := make(e1apgen.PDUSessionResourceToModifyList, 0, len(order))
	for _, session := range order {
		mods = append(mods, e1apgen.PDUSessionResourceToModifyItem{PDUSessionID: e1apgen.PDUSessionID(session), DRBToModifyListNGRAN: bySession[session]})
	}
	systemEntries := []e1apgen.NGRANBearerContextModificationRequestEntry{{Id: e1apgen.ProtocolIEID(e1apgen.IdPDUSessionResourceToModifyList), Criticality: e1apgen.Criticality(CriticalityIgnore), Value: e1apgen.NGRANBearerContextModificationRequestValue{Present: e1apgen.NGRANBearerContextModificationRequestValuePresentPDUSessionResourceToModifyList, PDUSessionResourceToModifyList: &mods}}}
	system := &e1apgen.SystemBearerContextModificationRequest{Present: e1apgen.SystemBearerContextModificationRequestPresentNGRANBearerContextModificationRequest, NGRANBearerContextModificationRequest: &systemEntries}
	req.ProtocolIEs = append(req.ProtocolIEs, e1apgen.BearerContextModificationRequestIEsEntry{Id: e1apgen.ProtocolIEID(e1apgen.IdSystemBearerContextModificationRequest), Criticality: e1apgen.Criticality(CriticalityReject), Value: e1apgen.BearerContextModificationRequestIEsValue{Present: e1apgen.BearerContextModificationRequestIEsValuePresentSystemBearerContextModificationRequest, SystemBearerContextModificationRequest: system}})
	return req, nil
}

func parseF1DLTunnelModification(system *e1apgen.SystemBearerContextModificationRequest) ([]F1DLTunnel, error) {
	if system == nil || system.NGRANBearerContextModificationRequest == nil {
		return nil, fmt.Errorf("missing NG-RAN bearer modification")
	}
	var out []F1DLTunnel
	for _, entry := range *system.NGRANBearerContextModificationRequest {
		if entry.Value.PDUSessionResourceToModifyList == nil {
			continue
		}
		for _, session := range *entry.Value.PDUSessionResourceToModifyList {
			if session.DRBToModifyListNGRAN == nil {
				continue
			}
			for _, drb := range *session.DRBToModifyListNGRAN {
				if drb.DLUPParameters == nil || len(*drb.DLUPParameters) != 1 {
					continue
				}
				gt := (*drb.DLUPParameters)[0].UPTNLInformation.GTPTunnel
				if gt == nil || len(gt.GTPTEID) != 4 || (len(gt.TransportLayerAddress.Bytes) != 4 && len(gt.TransportLayerAddress.Bytes) != 16) {
					return nil, fmt.Errorf("invalid DU F1-U DL-UP-Parameters")
				}
				out = append(out, F1DLTunnel{PDUSessionID: uint8(session.PDUSessionID), DRBID: uint8(drb.DRBID), Addr: append([]byte(nil), gt.TransportLayerAddress.Bytes...), TEID: teidFromBytes(gt.GTPTEID)})
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no DU F1-U DL-UP-Parameters")
	}
	return out, nil
}
