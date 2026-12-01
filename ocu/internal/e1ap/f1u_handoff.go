// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// E1 → F1 DRB-setup handoff (TS 37.483 §8.3.1 / §9.3.3.2): the
// CU-UP reports the DRBs it set up — each with the UL F1-U GTP
// tunnel the DU must send toward — inside the
// System-BearerContextSetupResponse IE of BEARER CONTEXT SETUP
// RESPONSE. The CU-CP extracts them and drives the F1AP UE Context
// Modification carrying the same tunnels (TS 38.473 §9.3.1.32
// ULUPTNLInformation-ToBeSetup-List).
package e1ap

import (
	runtime "github.com/makemytechnology/asn1go/pkg/runtime"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
)

// F1UTunnel is one DRB's user-plane wiring as reported by the CU-UP:
// the F1-U UL tunnel (DU→CU-UP direction) plus the NG DL tunnel
// (UPF→CU-UP) for the owning PDU session.
type F1UTunnel struct {
	PDUSessionID   uint8
	DRBID          uint8
	TEID           uint32 // F1-U UL TEID at the CU-UP
	Addr           []byte // F1-U transport address (4B IPv4 / 16B IPv6)
	QFIs           []uint8
	NGDLTEID       uint32 // NG-U (N3) DL TEID at the CU-UP
	NGDLAddr       []byte
	PDCPSNSizeUL   uint8
	PDCPSNSizeDL   uint8
	DiscardTimerMS uint32
	TReorderingMS  uint32
	SDAPHeaderUL   bool
	SDAPHeaderDL   bool
}

// TunnelReporter is the optional extension a CU-UP handler
// implements to surface per-DRB tunnel info into the
// BearerContextSetupResponse. up.BearerHandler implements it.
type TunnelReporter interface {
	F1UTunnels(cucp, cuup UEID) []F1UTunnel
}

// OnBearerSetupComplete registers the CU-CP callback fired when a
// BearerContextSetupResponse arrives, carrying the CU-UP's per-DRB
// F1-U UL tunnels. The orchestrator uses it to drive the F1 DRB
// setup handoff. Safe to call before Start.
func (m *Manager) OnBearerSetupComplete(fn func(cucp UEID, tunnels []F1UTunnel)) {
	m.mu.Lock()
	m.bearerSetupCB = fn
	m.mu.Unlock()
}

func (m *Manager) snapshotBearerSetupCB() func(UEID, []F1UTunnel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.bearerSetupCB
}

func (m *Manager) OnBearerModificationComplete(fn func(UEID)) {
	m.mu.Lock()
	m.bearerModificationCB = fn
	m.mu.Unlock()
}

func (m *Manager) snapshotBearerModificationCB() func(UEID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.bearerModificationCB
}

func e1TunnelAddr(b []byte) e1apgen.TransportLayerAddress {
	return e1apgen.TransportLayerAddress(runtime.BitString{
		Bytes:     append([]byte(nil), b...),
		BitLength: uint64(len(b) * 8),
	})
}

func teidBytes(teid uint32) e1apgen.GTPTEID {
	return e1apgen.GTPTEID{byte(teid >> 24), byte(teid >> 16), byte(teid >> 8), byte(teid)}
}

func teidFromBytes(b []byte) uint32 {
	if len(b) != 4 {
		return 0
	}
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// buildSystemBCSetupResponse assembles the NG-RAN arm of the
// System-BearerContextSetupResponse (§9.3.3.2): tunnels grouped by
// PDU session, each DRB carrying its UL F1-U UPParameters and QoS
// flow setup list.
func buildSystemBCSetupResponse(tunnels []F1UTunnel) *e1apgen.SystemBearerContextSetupResponse {
	bySession := map[uint8][]F1UTunnel{}
	order := []uint8{}
	for _, t := range tunnels {
		if _, seen := bySession[t.PDUSessionID]; !seen {
			order = append(order, t.PDUSessionID)
		}
		bySession[t.PDUSessionID] = append(bySession[t.PDUSessionID], t)
	}
	list := make(e1apgen.PDUSessionResourceSetupList, 0, len(order))
	for _, sid := range order {
		ts := bySession[sid]
		drbs := make(e1apgen.DRBSetupListNGRAN, 0, len(ts))
		for _, t := range ts {
			flows := make(e1apgen.QoSFlowList, 0, len(t.QFIs))
			for _, q := range t.QFIs {
				flows = append(flows, e1apgen.QoSFlowItem{
					QoSFlowIdentifier: e1apgen.QoSFlowIdentifier(q),
				})
			}
			drbs = append(drbs, e1apgen.DRBSetupItemNGRAN{
				DRBID: e1apgen.DRBID(t.DRBID),
				ULUPTransportParameters: e1apgen.UPParameters{{
					UPTNLInformation: e1apgen.UPTNLInformation{
						Present: e1apgen.UPTNLInformationPresentGTPTunnel,
						GTPTunnel: &e1apgen.GTPTunnel{
							TransportLayerAddress: e1TunnelAddr(t.Addr),
							GTPTEID:               teidBytes(t.TEID),
						},
					},
				}},
				FlowSetupList: flows,
			})
		}
		list = append(list, e1apgen.PDUSessionResourceSetupItem{
			PDUSessionID: e1apgen.PDUSessionID(sid),
			NGDLUPTNLInformation: e1apgen.UPTNLInformation{
				Present: e1apgen.UPTNLInformationPresentGTPTunnel,
				GTPTunnel: &e1apgen.GTPTunnel{
					TransportLayerAddress: e1TunnelAddr(ts[0].NGDLAddr),
					GTPTEID:               teidBytes(ts[0].NGDLTEID),
				},
			},
			DRBSetupListNGRAN: drbs,
		})
	}
	return &e1apgen.SystemBearerContextSetupResponse{
		Present: e1apgen.SystemBearerContextSetupResponsePresentNGRANBearerContextSetupResponse,
		NGRANBearerContextSetupResponse: &[]e1apgen.NGRANBearerContextSetupResponseEntry{{
			Id:          e1apgen.ProtocolIEID(e1apgen.IdPDUSessionResourceSetupList),
			Criticality: e1apgen.Criticality(CriticalityIgnore),
			Value: e1apgen.NGRANBearerContextSetupResponseValue{
				Present:                     e1apgen.NGRANBearerContextSetupResponseValuePresentPDUSessionResourceSetupList,
				PDUSessionResourceSetupList: &list,
			},
		}},
	}
}

// parseSystemBCSetupResponse walks the NG-RAN arm back into the flat
// tunnel list the orchestrator consumes.
func parseSystemBCSetupResponse(sys *e1apgen.SystemBearerContextSetupResponse) []F1UTunnel {
	if sys == nil || sys.NGRANBearerContextSetupResponse == nil {
		return nil
	}
	var out []F1UTunnel
	for _, entry := range *sys.NGRANBearerContextSetupResponse {
		if entry.Value.Present != e1apgen.NGRANBearerContextSetupResponseValuePresentPDUSessionResourceSetupList ||
			entry.Value.PDUSessionResourceSetupList == nil {
			continue
		}
		for _, sess := range *entry.Value.PDUSessionResourceSetupList {
			var ngTEID uint32
			var ngAddr []byte
			if gt := sess.NGDLUPTNLInformation.GTPTunnel; gt != nil {
				ngTEID = teidFromBytes(gt.GTPTEID)
				ngAddr = append([]byte(nil), gt.TransportLayerAddress.Bytes...)
			}
			for _, drb := range sess.DRBSetupListNGRAN {
				t := F1UTunnel{
					PDUSessionID: uint8(sess.PDUSessionID),
					DRBID:        uint8(drb.DRBID),
					NGDLTEID:     ngTEID,
					NGDLAddr:     ngAddr,
				}
				if len(drb.ULUPTransportParameters) > 0 {
					if gt := drb.ULUPTransportParameters[0].UPTNLInformation.GTPTunnel; gt != nil {
						t.TEID = teidFromBytes(gt.GTPTEID)
						t.Addr = append([]byte(nil), gt.TransportLayerAddress.Bytes...)
					}
				}
				for _, f := range drb.FlowSetupList {
					t.QFIs = append(t.QFIs, uint8(f.QoSFlowIdentifier))
				}
				out = append(out, t)
			}
		}
	}
	return out
}
