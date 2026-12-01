// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	runtime "github.com/makemytechnology/asn1go/pkg/runtime"
	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// handleF1SetupRequest decodes an inbound F1 Setup Request, registers
// the DU, and emits F1 Setup Response. The CU echoes the TransactionID
// per TS 38.473 §8.2.3.
func (m *Manager) handleF1SetupRequest(assoc sctp.AssocID, streamID uint16, body []byte) {
	req := &f1apgen.F1SetupRequest{}
	if err := req.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[f1ap] decode F1SetupRequest from assoc %d: %v", assoc, err)
		return
	}
	var (
		txID   int64
		duID   uint64
		duName string
		nCells int
	)
	for _, ie := range req.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(f1apgen.IdTransactionID):
			if ie.Value.TransactionID != nil {
				txID = int64(*ie.Value.TransactionID)
			}
		case int64(f1apgen.IdGNBDUID):
			if ie.Value.GNBDUID != nil {
				duID = uint64(int64(*ie.Value.GNBDUID))
			}
		case int64(f1apgen.IdGNBDUName):
			if ie.Value.GNBDUName != nil {
				duName = string(*ie.Value.GNBDUName)
			}
		case int64(f1apgen.IdGNBDUServedCellsList):
			if ie.Value.GNBDUServedCellsList != nil {
				nCells = len(*ie.Value.GNBDUServedCellsList)
			}
		}
	}
	m.dus.Track(assoc)
	m.dus.Bind(assoc, duID, duName, nCells)
	m.connected.Store(true)
	m.log.Infof("[f1ap] F1SetupRequest RX from=DU to=CU-CP %s association_id=%d gnb_du_id=%d du_name=%q served_cells=%d transaction_id=%d cu_name=%q stream=%d next=build-F1SetupResponse",
		m.srv.Endpoints(assoc), assoc, duID, duName, nCells, txID, m.cfg.GNBCUName, streamID)

	resp := buildF1SetupResponse(txID, m.cfg.GNBCUName, m.rrcVersionEnhanced)
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcF1Setup, CriticalityReject, resp)
	if err != nil {
		m.log.Warnf("[f1ap] encode F1SetupResponse: %v", err)
		return
	}
	if err := m.sendLogged(assoc, streamID, enc); err != nil {
		m.log.Warnf("[f1ap] send F1SetupResponse to assoc %d: %v", assoc, err)
		return
	}
	if du := m.dus.Get(assoc); du != nil {
		m.log.Infof("[f1ap] F1SetupResponse TX queued from=CU-CP to=DU %s association_id=%d gnb_du_id=%d transaction_id=%d cu_name=%q stream=%d wire_bytes=%d", m.srv.Endpoints(assoc), assoc, duID, txID, m.cfg.GNBCUName, streamID, len(enc))
		m.fireDUConnected(assoc, du)
	}
}

// buildF1SetupResponse assembles the mandatory IEs per TS 38.473
// §9.2.1.5:
//
//   - TransactionID         (mandatory)
//   - GNBCUName             (optional, recommended)
//   - CellsToBeActivatedList (optional — empty in dev bring-up)
//   - GNBCURRCVersion       (mandatory)
func buildF1SetupResponse(txID int64, cuName string, rrcVersionEnhanced []uint8) *f1apgen.F1SetupResponse {
	resp := &f1apgen.F1SetupResponse{}

	{
		v := f1apgen.TransactionID(txID)
		resp.ProtocolIEs = append(resp.ProtocolIEs, f1apgen.F1SetupResponseIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.F1SetupResponseIEsValue{
				Present:       f1apgen.F1SetupResponseIEsValuePresentTransactionID,
				TransactionID: &v,
			},
		})
	}

	if cuName != "" {
		v := f1apgen.GNBCUName(cuName)
		resp.ProtocolIEs = append(resp.ProtocolIEs, f1apgen.F1SetupResponseIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUName),
			Criticality: f1apgen.Criticality(CriticalityIgnore),
			Value: f1apgen.F1SetupResponseIEsValue{
				Present:   f1apgen.F1SetupResponseIEsValuePresentGNBCUName,
				GNBCUName: &v,
			},
		})
	}

	// Local TS 38.473 v19.3.0 clause 9.3.1.70 says the mandatory basic
	// 3-bit field is not used in this release, while Latest RRC Version
	// Enhanced carries x.y.z in three octets and shall be included in F1 Setup
	// Request/Response. The enhanced value is validated local configuration;
	// only the unused basic field is the specification-mandated zero constant.
	{
		basicUnused := runtime.BitString{Bytes: []byte{0}, BitLength: 3}
		enhanced := f1apgen.LatestRRCVersionEnhanced(append([]byte(nil), rrcVersionEnhanced...))
		extensions := []f1apgen.RRCVersionExtIEsEntry{{
			Id:          f1apgen.ProtocolExtensionID(f1apgen.IdLatestRRCVersionEnhanced),
			Criticality: f1apgen.Criticality(CriticalityIgnore),
			Value: f1apgen.RRCVersionExtIEsValue{
				Present:                  f1apgen.RRCVersionExtIEsValuePresentLatestRRCVersionEnhanced,
				LatestRRCVersionEnhanced: &enhanced,
			},
		}}
		v := &f1apgen.RRCVersion{LatestRRCVersion: basicUnused, IEExtensions: &extensions}
		resp.ProtocolIEs = append(resp.ProtocolIEs, f1apgen.F1SetupResponseIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCURRCVersion),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.F1SetupResponseIEsValue{
				Present:    f1apgen.F1SetupResponseIEsValuePresentRRCVersion,
				RRCVersion: v,
			},
		})
	}

	return resp
}
