// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"fmt"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

// HandlePDUSessionResourceModify decodes the AMF's PDU session
// modify request; CU-CP application is responsible for sending the
// matching Response after talking to CU-UP (E1AP).
func (m *Manager) HandlePDUSessionResourceModify(streamID uint16, body []byte) error {
	pdu := &ngapgen.PDUSessionResourceModifyRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode PDUSessionResourceModifyRequest: %w", err)
	}
	var ran, amf uint64
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(ngapgen.IdRANUENGAPID):
			if ie.Value.RANUENGAPID != nil {
				ran = uint64(int64(*ie.Value.RANUENGAPID))
			}
		case int64(ngapgen.IdAMFUENGAPID):
			if ie.Value.AMFUENGAPID != nil {
				amf = uint64(int64(*ie.Value.AMFUENGAPID))
			}
		}
	}
	m.log.Infof("[ngap] PDUSessionResourceModifyRequest ran=%d amf=%d stream=%d", ran, amf, streamID)
	return m.sendPDUSessionResourceModifyResponse(streamID, ran, amf)
}

// sendPDUSessionResourceModifyResponse acknowledges a modify request
// (TS 38.413 §8.2.3). Echoes the UE NGAP ID pair; per-session modify
// results are populated by the orchestrator once CU-UP (E1AP) confirms.
func buildPDUSessionResourceModifyResponse(ran, amf uint64) *ngapgen.PDUSessionResourceModifyResponse {
	ranV := ngapgen.RANUENGAPID(int64(ran))
	amfV := ngapgen.AMFUENGAPID(int64(amf))
	return &ngapgen.PDUSessionResourceModifyResponse{
		ProtocolIEs: []ngapgen.PDUSessionResourceModifyResponseIEsEntry{
			{
				Id:          ngapgen.ProtocolIEID(ngapgen.IdAMFUENGAPID),
				Criticality: ngapgen.Criticality(CriticalityIgnore),
				Value: ngapgen.PDUSessionResourceModifyResponseIEsValue{
					Present:     ngapgen.PDUSessionResourceModifyResponseIEsValuePresentAMFUENGAPID,
					AMFUENGAPID: &amfV,
				},
			},
			{
				Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
				Criticality: ngapgen.Criticality(CriticalityIgnore),
				Value: ngapgen.PDUSessionResourceModifyResponseIEsValue{
					Present:     ngapgen.PDUSessionResourceModifyResponseIEsValuePresentRANUENGAPID,
					RANUENGAPID: &ranV,
				},
			},
		},
	}
}

func (m *Manager) sendPDUSessionResourceModifyResponse(streamID uint16, ran, amf uint64) error {
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcPDUSessionResourceModify,
		CriticalityReject, buildPDUSessionResourceModifyResponse(ran, amf))
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

// HandlePDUSessionResourceRelease decodes Release Command; CU-CP
// tears down session via E1 and ACKs.
func (m *Manager) HandlePDUSessionResourceRelease(streamID uint16, body []byte) error {
	pdu := &ngapgen.PDUSessionResourceReleaseCommand{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode PDUSessionResourceReleaseCommand: %w", err)
	}
	var ran, amf uint64
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(ngapgen.IdRANUENGAPID):
			if ie.Value.RANUENGAPID != nil {
				ran = uint64(int64(*ie.Value.RANUENGAPID))
			}
		case int64(ngapgen.IdAMFUENGAPID):
			if ie.Value.AMFUENGAPID != nil {
				amf = uint64(int64(*ie.Value.AMFUENGAPID))
			}
		}
	}
	m.log.Infof("[ngap] PDUSessionResourceReleaseCommand ran=%d amf=%d stream=%d", ran, amf, streamID)
	return m.sendPDUSessionResourceReleaseResponse(streamID, ran, amf)
}

// sendPDUSessionResourceReleaseResponse acknowledges a release command
// (TS 38.413 §8.2.4). Echoes the UE NGAP ID pair; the CU tears the
// session down over E1 in parallel.
func buildPDUSessionResourceReleaseResponse(ran, amf uint64) *ngapgen.PDUSessionResourceReleaseResponse {
	ranV := ngapgen.RANUENGAPID(int64(ran))
	amfV := ngapgen.AMFUENGAPID(int64(amf))
	return &ngapgen.PDUSessionResourceReleaseResponse{
		ProtocolIEs: []ngapgen.PDUSessionResourceReleaseResponseIEsEntry{
			{
				Id:          ngapgen.ProtocolIEID(ngapgen.IdAMFUENGAPID),
				Criticality: ngapgen.Criticality(CriticalityIgnore),
				Value: ngapgen.PDUSessionResourceReleaseResponseIEsValue{
					Present:     ngapgen.PDUSessionResourceReleaseResponseIEsValuePresentAMFUENGAPID,
					AMFUENGAPID: &amfV,
				},
			},
			{
				Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
				Criticality: ngapgen.Criticality(CriticalityIgnore),
				Value: ngapgen.PDUSessionResourceReleaseResponseIEsValue{
					Present:     ngapgen.PDUSessionResourceReleaseResponseIEsValuePresentRANUENGAPID,
					RANUENGAPID: &ranV,
				},
			},
		},
	}
}

func (m *Manager) sendPDUSessionResourceReleaseResponse(streamID uint16, ran, amf uint64) error {
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcPDUSessionResourceRelease,
		CriticalityReject, buildPDUSessionResourceReleaseResponse(ran, amf))
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

// HandleHandoverRequest — target-side of N2 handover.
func (m *Manager) HandleHandoverRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.HandoverRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode HandoverRequest: %w", err)
	}
	var amf uint64
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(ngapgen.IdAMFUENGAPID) && ie.Value.AMFUENGAPID != nil {
			amf = uint64(int64(*ie.Value.AMFUENGAPID))
		}
	}
	m.log.Infof("[ngap] HandoverRequest amf=%d stream=%d", amf, streamID)
	return nil
}

// HandlePaging — AMF-initiated paging for an idle-mode UE.
func (m *Manager) HandlePaging(streamID uint16, body []byte) error {
	pdu := &ngapgen.Paging{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode Paging: %w", err)
	}
	// Pull the 5G-S-TMSI out of the UE Paging Identity and pack it into
	// the 6-octet identity the F1AP relay carries as a CN UE Paging
	// Identity (TS 23.003 §2.10: AMFSetID|AMFPointer|5G-TMSI).
	var tmsi48 []byte
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) != int64(ngapgen.IdUEPagingIdentity) {
			continue
		}
		if upi := ie.Value.UEPagingIdentity; upi != nil && upi.FiveGSTMSI != nil {
			fg := upi.FiveGSTMSI
			tmsi48 = make([]byte, 6)
			if len(fg.AMFSetID.Bytes) > 0 {
				tmsi48[0] = fg.AMFSetID.Bytes[0]
			}
			if len(fg.AMFPointer.Bytes) > 0 {
				tmsi48[1] = fg.AMFPointer.Bytes[0]
			}
			copy(tmsi48[2:], fg.FiveGTMSI)
		}
	}
	m.log.Infof("[ngap] Paging RX received from=AMF to=CU-CP stream=%d ie_count=%d paging_identity_present=%t relay_available=%t next=DU-paging-relay subscriber_identity=withheld", streamID,
		len(pdu.ProtocolIEs), tmsi48 != nil, m.orch != nil)
	if m.orch != nil && tmsi48 != nil {
		m.orch.OnPaging(tmsi48)
	}
	return nil
}

// HandleAMFConfigurationUpdate — AMF announces config change; we
// acknowledge with empty AMFConfigurationUpdateAcknowledge.
func (m *Manager) HandleAMFConfigurationUpdate(streamID uint16, body []byte) error {
	pdu := &ngapgen.AMFConfigurationUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode AMFConfigurationUpdate: %w", err)
	}
	m.log.Infof("[ngap] AMFConfigurationUpdate stream=%d", streamID)
	ack := &ngapgen.AMFConfigurationUpdateAcknowledge{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcAMFConfigurationUpdate, CriticalityReject, ack)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

// HandleNGReset — AMF requests reset; sweep UE state, emit
// NGResetAcknowledge.
func (m *Manager) HandleNGReset(streamID uint16, body []byte) error {
	pdu := &ngapgen.NGReset{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode NGReset: %w", err)
	}
	m.log.Infof("[ngap] NGReset stream=%d", streamID)
	// Clear every UE bound to this association (NG association is
	// 1:1 with this Manager, so all UEs).
	for _, c := range m.ues.Snapshot() {
		m.ues.Remove(c.ID.RAN)
	}
	ack := &ngapgen.NGResetAcknowledge{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcNGReset, CriticalityReject, ack)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}
