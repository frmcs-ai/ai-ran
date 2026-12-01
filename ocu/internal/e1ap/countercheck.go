// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// gNB-CU-UP Counter Check (TS 37.483 §8.3.9): the CU-UP reports the
// live PDCP COUNT pairs it observes on the data path so the CU-CP
// can verify them — locally and, for DC bearers, against the peer
// node via the XnAP S-NG-RAN node Counter Check (TS 38.423 §8.3.8).
// This file is the CP↔UP leg of the live PDCP COUNT bridge.
package e1ap

import (
	"fmt"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
)

// DRBCount is one DRB's COUNT pair. UL/DL are full 32-bit COUNT
// values (HFN<<SN | SN); the E1 IE splits them on the 18-bit SN
// boundary (PDCP-SN UB 262143, §9.3.1.x PDCP Count).
type DRBCount struct {
	PDUSessionID uint8
	DRBID        uint8
	UL           uint32 // RX side at the CU-UP (UL COUNT)
	DL           uint32 // TX side at the CU-UP (DL COUNT)
}

func pdcpCountFromU32(c uint32) e1apgen.PDCPCount {
	return e1apgen.PDCPCount{
		PDCPSN: e1apgen.PDCPSN(c & 0x3FFFF),
		HFN:    e1apgen.HFN(c >> 18),
	}
}

func u32FromPDCPCount(c e1apgen.PDCPCount) uint32 {
	return uint32(c.HFN)<<18 | uint32(c.PDCPSN)&0x3FFFF
}

// SendGNBCUUPCounterCheckRequestWithCounts is the CU-UP originator
// (§8.3.9): report the given DRB COUNT pairs for one bearer context
// to the CU-CP.
func (m *Manager) SendGNBCUUPCounterCheckRequestWithCounts(cucp, cuup UEID, drbs []DRBCount) error {
	pdu := BuildGNBCUUPCounterCheckRequest(cucp, cuup, drbs)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcGNBCUUPCounterCheck, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return fmt.Errorf("e1ap: counter check: no CU-CP association")
	}
	return m.send(0, enc)
}

// BuildGNBCUUPCounterCheckRequest assembles the request PDU. Split
// from Send for testability.
func BuildGNBCUUPCounterCheckRequest(cucp, cuup UEID, drbs []DRBCount) *e1apgen.GNBCUUPCounterCheckRequest {
	pdu := &e1apgen.GNBCUUPCounterCheckRequest{}
	cucpV := e1apgen.GNBCUCPUEE1APID(int64(cucp))
	cuupV := e1apgen.GNBCUUPUEE1APID(int64(cuup))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs,
		e1apgen.GNBCUUPCounterCheckRequestIEsEntry{
			Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPUEE1APID),
			Criticality: e1apgen.Criticality(CriticalityReject),
			Value: e1apgen.GNBCUUPCounterCheckRequestIEsValue{
				Present:         e1apgen.GNBCUUPCounterCheckRequestIEsValuePresentGNBCUCPUEE1APID,
				GNBCUCPUEE1APID: &cucpV,
			},
		},
		e1apgen.GNBCUUPCounterCheckRequestIEsEntry{
			Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUUPUEE1APID),
			Criticality: e1apgen.Criticality(CriticalityReject),
			Value: e1apgen.GNBCUUPCounterCheckRequestIEsValue{
				Present:         e1apgen.GNBCUUPCounterCheckRequestIEsValuePresentGNBCUUPUEE1APID,
				GNBCUUPUEE1APID: &cuupV,
			},
		},
	)
	if len(drbs) == 0 {
		return pdu
	}
	list := make(e1apgen.DRBsSubjectToCounterCheckListNGRAN, 0, len(drbs))
	for _, d := range drbs {
		list = append(list, e1apgen.DRBsSubjectToCounterCheckItemNGRAN{
			PDUSessionID: e1apgen.PDUSessionID(d.PDUSessionID),
			DRBID:        e1apgen.DRBID(d.DRBID),
			PDCPULCount:  pdcpCountFromU32(d.UL),
			PDCPDLCount:  pdcpCountFromU32(d.DL),
		})
	}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e1apgen.GNBCUUPCounterCheckRequestIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdSystemGNBCUUPCounterCheckRequest),
		Criticality: e1apgen.Criticality(CriticalityIgnore),
		Value: e1apgen.GNBCUUPCounterCheckRequestIEsValue{
			Present: e1apgen.GNBCUUPCounterCheckRequestIEsValuePresentSystemGNBCUUPCounterCheckRequest,
			SystemGNBCUUPCounterCheckRequest: &e1apgen.SystemGNBCUUPCounterCheckRequest{
				Present: e1apgen.SystemGNBCUUPCounterCheckRequestPresentNGRANGNBCUUPCounterCheckRequest,
				NGRANGNBCUUPCounterCheckRequest: &[]e1apgen.NGRANGNBCUUPCounterCheckRequestEntry{{
					Id:          e1apgen.ProtocolIEID(e1apgen.IdDRBsSubjectToCounterCheckListNGRAN),
					Criticality: e1apgen.Criticality(CriticalityIgnore),
					Value: e1apgen.NGRANGNBCUUPCounterCheckRequestValue{
						Present:                            e1apgen.NGRANGNBCUUPCounterCheckRequestValuePresentDRBsSubjectToCounterCheckListNGRAN,
						DRBsSubjectToCounterCheckListNGRAN: &list,
					},
				}},
			},
		},
	})
	return pdu
}

// OnCounterCheck registers the CU-CP callback fired when a CU-UP
// counter check report arrives with per-DRB COUNTs. Safe to call
// before Start.
func (m *Manager) OnCounterCheck(fn func(cucp UEID, drbs []DRBCount)) {
	m.mu.Lock()
	m.counterCheckCB = fn
	m.mu.Unlock()
}

func (m *Manager) handleGNBCUUPCounterCheckRequest(streamID uint16, body []byte) {
	pdu := &e1apgen.GNBCUUPCounterCheckRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e1ap] decode GNBCUUPCounterCheckRequest: %v", err)
		return
	}
	var cucp UEID
	var drbs []DRBCount
	for _, ie := range pdu.ProtocolIEs {
		switch ie.Value.Present {
		case e1apgen.GNBCUUPCounterCheckRequestIEsValuePresentGNBCUCPUEE1APID:
			if ie.Value.GNBCUCPUEE1APID != nil {
				cucp = UEID(int64(*ie.Value.GNBCUCPUEE1APID))
			}
		case e1apgen.GNBCUUPCounterCheckRequestIEsValuePresentSystemGNBCUUPCounterCheckRequest:
			drbs = parseCounterCheckDRBs(ie.Value.SystemGNBCUUPCounterCheckRequest)
		}
	}
	m.log.Infof("[e1ap] GNBCUUPCounterCheckRequest stream=%d cucp=%d drbs=%d",
		streamID, cucp, len(drbs))
	m.mu.Lock()
	cb := m.counterCheckCB
	m.mu.Unlock()
	if cb != nil && len(drbs) > 0 {
		cb(cucp, drbs)
	}
}

func parseCounterCheckDRBs(sys *e1apgen.SystemGNBCUUPCounterCheckRequest) []DRBCount {
	if sys == nil || sys.NGRANGNBCUUPCounterCheckRequest == nil {
		return nil
	}
	var out []DRBCount
	for _, entry := range *sys.NGRANGNBCUUPCounterCheckRequest {
		if entry.Value.DRBsSubjectToCounterCheckListNGRAN == nil {
			continue
		}
		for _, item := range *entry.Value.DRBsSubjectToCounterCheckListNGRAN {
			out = append(out, DRBCount{
				PDUSessionID: uint8(item.PDUSessionID),
				DRBID:        uint8(item.DRBID),
				UL:           u32FromPDCPCount(item.PDCPULCount),
				DL:           u32FromPDCPCount(item.PDCPDLCount),
			})
		}
	}
	return out
}
