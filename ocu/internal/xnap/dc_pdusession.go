// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// XnAP S-NG-RAN node Addition — PDU-session admission (TS 38.423
// §8.3.1 / §9.1.3.1). The MN's SNodeAdditionRequest carries a list of
// PDU sessions to be added (IdPDUSessionToBeAddedAddReq); the SN
// answers each in the SNodeAdditionRequestAcknowledge's admitted list
// (IdPDUSessionAdmittedAddedAddReqAck), echoing the PDU session ID and
// returning the user-plane resources it granted:
//
//   - SN-terminated session: the SN owns PDCP, so it returns its DL
//     NG-U tunnel endpoint (§9.2.3.x DL NG-U TNL at NG-RAN).
//   - MN-terminated session: PDCP is at the MN and the SN provides SCG
//     lower layers, so per requested DRB the SN returns its DL SCG
//     UP tunnel endpoint.
//
// Tunnel endpoints are real GTP-U references: the address is the node's
// configured transport address and the TEID comes from a monotonic
// per-peer allocator. The data path itself is owned by the C GTP-U
// layer; this is the control-plane grant that names the endpoint.
package xnap

import (
	"encoding/binary"

	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
)

// buildAdmittedPDUSessions walks the request's PDU-session-to-be-added
// list and produces the admitted list plus the admitted session IDs.
// Returns (nil, nil) when the request carries no PDU sessions (an
// SRB-only / signalling-only SN addition is valid).
func (p *Peer) buildAdmittedPDUSessions(pdu *xnapgen.SNodeAdditionRequest) (*xnapgen.PDUSessionAdmittedAddedAddReqAck, []uint8) {
	var toAdd *xnapgen.PDUSessionToBeAddedAddReq
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(xnapgen.IdPDUSessionToBeAddedAddReq) &&
			ie.Value.PDUSessionToBeAddedAddReq != nil {
			toAdd = ie.Value.PDUSessionToBeAddedAddReq
			break
		}
	}
	if toAdd == nil || len(*toAdd) == 0 {
		return nil, nil
	}

	admitted := make(xnapgen.PDUSessionAdmittedAddedAddReqAck, 0, len(*toAdd))
	ids := make([]uint8, 0, len(*toAdd))
	for i := range *toAdd {
		req := &(*toAdd)[i]
		item := xnapgen.PDUSessionAdmittedAddedAddReqAckItem{
			PduSessionId: req.PduSessionId,
		}
		switch {
		case req.SnTerminated != nil:
			// SN owns PDCP: return the SN's DL NG-U tunnel.
			item.SnTerminated = &xnapgen.PDUSessionResourceSetupResponseInfoSNterminated{
				DLNGUTNLatNGRAN: p.allocTunnel(),
			}
		case req.MnTerminated != nil:
			// MN owns PDCP: return the SN's DL SCG UP tunnel per DRB.
			item.MnTerminated = p.buildMNterminatedAdmitted(req.MnTerminated)
		}
		admitted = append(admitted, item)
		ids = append(ids, uint8(int64(req.PduSessionId)))
	}
	return &admitted, ids
}

// buildMNterminatedAdmitted echoes each requested MN-terminated DRB as
// admitted, each with a freshly-allocated SN DL SCG UP tunnel on the
// secondary cell group (§9.1.3.1 DRBs admitted list). The admitted DRB
// list is mandatory and must be non-empty; if the request carried no
// DRBs we still return an empty-safe structure the caller has already
// guarded against by only calling this when MnTerminated is present.
func (p *Peer) buildMNterminatedAdmitted(req *xnapgen.PDUSessionResourceSetupInfoMNterminated) *xnapgen.PDUSessionResourceSetupResponseInfoMNterminated {
	drbs := make(xnapgen.DRBsAdmittedListSetupResponseMNterminated, 0, len(req.DRBsToBeSetup))
	for i := range req.DRBsToBeSetup {
		drbs = append(drbs, xnapgen.DRBsAdmittedListSetupResponseMNterminatedItem{
			DrbID:            req.DRBsToBeSetup[i].DrbID,
			SNDLSCGUPTNLInfo: p.scgTunnelParams(),
		})
	}
	return &xnapgen.PDUSessionResourceSetupResponseInfoMNterminated{
		DRBsAdmittedList: drbs,
	}
}

// scgTunnelParams wraps a freshly-allocated tunnel as a single
// UPTransportParameters item on the secondary cell group (CellGroupID
// 1 = SCG; 0 is the master cell group).
func (p *Peer) scgTunnelParams() xnapgen.UPTransportParameters {
	return xnapgen.UPTransportParameters{{
		UpTNLInfo:   p.allocTunnel(),
		CellGroupID: 1,
	}}
}

// allocTunnel builds a GTP-U tunnel endpoint: the node's configured
// transport address plus a monotonic 32-bit TEID.
func (p *Peer) allocTunnel() xnapgen.UPTransportLayerInformation {
	ip := append([]byte(nil), p.upTransportAddr...)
	teid := p.nextTEID.Add(1)
	teidBytes := make([]byte, 4)
	binary.BigEndian.PutUint32(teidBytes, teid)
	return xnapgen.UPTransportLayerInformation{
		Present: xnapgen.UPTransportLayerInformationPresentGtpTunnel,
		GtpTunnel: &xnapgen.GTPtunnelTransportLayerInformation{
			TnlAddress: xnapgen.TransportLayerAddress{
				Bytes:     ip,
				BitLength: uint64(len(ip) * 8),
			},
			GtpTeid: xnapgen.GTPTEID(teidBytes),
		},
	}
}
