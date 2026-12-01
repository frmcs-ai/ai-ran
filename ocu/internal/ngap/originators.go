// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"fmt"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

// EstablishmentCause maps TS 38.413 §9.3.1.111 RRC Establishment
// Cause values.
type EstablishmentCause uint8

const (
	CauseEmergency          EstablishmentCause = 0
	CauseHighPriorityAccess EstablishmentCause = 1
	CauseMTAccess           EstablishmentCause = 2
	CauseMOSignalling       EstablishmentCause = 3
	CauseMOData             EstablishmentCause = 4
	CauseMOVoiceCall        EstablishmentCause = 5
	CauseMOVideoCall        EstablishmentCause = 6
	CauseMOSMS              EstablishmentCause = 7
	CauseMPSPriorityAccess  EstablishmentCause = 8
	CauseMCSPriorityAccess  EstablishmentCause = 9
)

// SendInitialUEMessage transmits the first NAS PDU for a freshly
// attaching UE. The CU-CP must call this on the first Initial UL RRC
// from the DU before NAS responses can flow.
//
// Returns the allocated RAN UE NGAP ID (the CU's handle for this UE).
func (m *Manager) SendInitialUEMessage(nasPDU []byte, cause EstablishmentCause) (uint64, error) {
	if !m.Connected() {
		return 0, ErrNotConnected
	}
	ranID := m.ues.AllocateRANID()
	streamID := m.allocateUEStream()
	ctx := &UEContext{ID: UEID{RAN: ranID}, StreamID: streamID, State: NGUEInitial}
	m.ues.Insert(ctx)

	pdu := &ngapgen.InitialUEMessage{}
	ranIDV := ngapgen.RANUENGAPID(int64(ranID))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, ngapgen.InitialUEMessageIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
		Criticality: ngapgen.Criticality(CriticalityReject),
		Value: ngapgen.InitialUEMessageIEsValue{
			Present:     ngapgen.InitialUEMessageIEsValuePresentRANUENGAPID,
			RANUENGAPID: &ranIDV,
		},
	})
	nas := ngapgen.NASPDU(nasPDU)
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, ngapgen.InitialUEMessageIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdNASPDU),
		Criticality: ngapgen.Criticality(CriticalityReject),
		Value: ngapgen.InitialUEMessageIEsValue{
			Present: ngapgen.InitialUEMessageIEsValuePresentNASPDU,
			NASPDU:  &nas,
		},
	})
	// Local TS 38.413 V19.2.0 §9.2.5.1 INITIAL UE MESSAGE: User Location
	// Information is presence M, criticality reject. The AMF keys the
	// UE's current TAI (Allowed-NSSAI selection, registration area) off
	// this IE, so a message without it is not merely non-conformant, it
	// leaves the AMF with no TAI for the whole registration.
	loc, err := m.servingLocation()
	if err != nil {
		m.ues.Remove(ranID)
		return 0, err
	}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, ngapgen.InitialUEMessageIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdUserLocationInformation),
		Criticality: ngapgen.Criticality(CriticalityReject),
		Value: ngapgen.InitialUEMessageIEsValue{
			Present:                 ngapgen.InitialUEMessageIEsValuePresentUserLocationInformation,
			UserLocationInformation: loc,
		},
	})
	c := ngapgen.RRCEstablishmentCause(int64(cause))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, ngapgen.InitialUEMessageIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdRRCEstablishmentCause),
		Criticality: ngapgen.Criticality(CriticalityIgnore),
		Value: ngapgen.InitialUEMessageIEsValue{
			Present:               ngapgen.InitialUEMessageIEsValuePresentRRCEstablishmentCause,
			RRCEstablishmentCause: &c,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcInitialUEMessage, CriticalityReject, pdu)
	if err != nil {
		m.ues.Remove(ranID)
		m.ranUELog(ranID).Errorf("[ngap] encode InitialUEMessage nas_bytes=%d establishment_cause=%d: %v",
			len(nasPDU), cause, err)
		return 0, err
	}
	// INITIAL UE MESSAGE starts UE-associated signalling. Local TS 38.412
	// v19.0.0 clause 7 reserves a separate UE stream pair and requires the
	// selected stream to remain stable for this UE.
	if err := m.sendLogged(streamID, enc); err != nil {
		m.ues.Remove(ranID)
		m.ranUELog(ranID).Errorf("[ngap] send InitialUEMessage stream=%d nas_bytes=%d wire_bytes=%d establishment_cause=%d: %v",
			streamID, len(nasPDU), len(enc), cause, err)
		return 0, err
	}
	m.ranUELog(ranID).Infof("[ngap] InitialUEMessage TX queued from=CU-CP to=AMF stream=%d nas_bytes=%d wire_bytes=%d establishment_cause=%d",
		streamID, len(nasPDU), len(enc), cause)
	return ranID, nil
}

// SendUplinkNASTransport relays a subsequent NAS PDU from a UE
// already known to both gNB and AMF.
func (m *Manager) SendUplinkNASTransport(ranUE uint64, nasPDU []byte) error {
	if !m.Connected() {
		return ErrNotConnected
	}
	ctx := m.ues.GetByRAN(ranUE)
	if ctx == nil {
		return fmt.Errorf("ngap: unknown RAN UE NGAP ID %d", ranUE)
	}
	pdu := &ngapgen.UplinkNASTransport{}
	amfID := ngapgen.AMFUENGAPID(int64(ctx.ID.AMF))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, ngapgen.UplinkNASTransportIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdAMFUENGAPID),
		Criticality: ngapgen.Criticality(CriticalityReject),
		Value: ngapgen.UplinkNASTransportIEsValue{
			Present:     ngapgen.UplinkNASTransportIEsValuePresentAMFUENGAPID,
			AMFUENGAPID: &amfID,
		},
	})
	ranID := ngapgen.RANUENGAPID(int64(ranUE))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, ngapgen.UplinkNASTransportIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
		Criticality: ngapgen.Criticality(CriticalityReject),
		Value: ngapgen.UplinkNASTransportIEsValue{
			Present:     ngapgen.UplinkNASTransportIEsValuePresentRANUENGAPID,
			RANUENGAPID: &ranID,
		},
	})
	nas := ngapgen.NASPDU(nasPDU)
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, ngapgen.UplinkNASTransportIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdNASPDU),
		Criticality: ngapgen.Criticality(CriticalityReject),
		Value: ngapgen.UplinkNASTransportIEsValue{
			Present: ngapgen.UplinkNASTransportIEsValuePresentNASPDU,
			NASPDU:  &nas,
		},
	})
	// Local TS 38.413 V19.2.0 §9.2.5.3 UPLINK NAS TRANSPORT: User Location
	// Information is presence M (criticality ignore).
	loc, err := m.servingLocation()
	if err != nil {
		return err
	}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, ngapgen.UplinkNASTransportIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdUserLocationInformation),
		Criticality: ngapgen.Criticality(CriticalityIgnore),
		Value: ngapgen.UplinkNASTransportIEsValue{
			Present:                 ngapgen.UplinkNASTransportIEsValuePresentUserLocationInformation,
			UserLocationInformation: loc,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcUplinkNASTransport, CriticalityReject, pdu)
	if err != nil {
		m.ranUELog(ranUE).Errorf("[ngap] encode UplinkNASTransport amf_ue_ngap_id=%d nas_bytes=%d: %v",
			ctx.ID.AMF, len(nasPDU), err)
		return err
	}
	if err := m.sendLogged(ctx.StreamID, enc); err != nil {
		m.ranUELog(ranUE).Errorf("[ngap] send UplinkNASTransport amf_ue_ngap_id=%d stream=%d nas_bytes=%d wire_bytes=%d: %v",
			ctx.ID.AMF, ctx.StreamID, len(nasPDU), len(enc), err)
		return err
	}
	m.ranUELog(ranUE).Debugf("[ngap] UplinkNASTransport TX queued from=CU-CP to=AMF amf_ue_ngap_id=%d stream=%d nas_bytes=%d wire_bytes=%d",
		ctx.ID.AMF, ctx.StreamID, len(nasPDU), len(enc))
	return nil
}

// SendUEContextReleaseRequest asks the AMF to release the UE,
// usually after an RLF or DU-driven release.
func (m *Manager) SendUEContextReleaseRequest(ranUE uint64, cause *ngapgen.Cause) error {
	if !m.Connected() {
		return ErrNotConnected
	}
	ctx := m.ues.GetByRAN(ranUE)
	if ctx == nil {
		return fmt.Errorf("ngap: unknown RAN UE NGAP ID %d", ranUE)
	}
	pdu := &ngapgen.UEContextReleaseRequest{}
	amfID := ngapgen.AMFUENGAPID(int64(ctx.ID.AMF))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, ngapgen.UEContextReleaseRequestIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdAMFUENGAPID),
		Criticality: ngapgen.Criticality(CriticalityReject),
		Value: ngapgen.UEContextReleaseRequestIEsValue{
			Present:     ngapgen.UEContextReleaseRequestIEsValuePresentAMFUENGAPID,
			AMFUENGAPID: &amfID,
		},
	})
	ranID := ngapgen.RANUENGAPID(int64(ranUE))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, ngapgen.UEContextReleaseRequestIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
		Criticality: ngapgen.Criticality(CriticalityReject),
		Value: ngapgen.UEContextReleaseRequestIEsValue{
			Present:     ngapgen.UEContextReleaseRequestIEsValuePresentRANUENGAPID,
			RANUENGAPID: &ranID,
		},
	})
	if cause != nil {
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, ngapgen.UEContextReleaseRequestIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdCause),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.UEContextReleaseRequestIEsValue{
				Present: ngapgen.UEContextReleaseRequestIEsValuePresentCause,
				Cause:   cause,
			},
		})
	}
	// §8.3.2 is the RAN-initiated REQUEST; the actual UE-state
	// transition happens when the AMF responds with §8.3.3 UE
	// Context Release Command, at which point the FSM moves
	// CONNECTED → REL_REQUESTED via EvUeCtxReleaseCommand.
	enc, err := EncodePDU(PresentInitiatingMessage, ProcUEContextReleaseRequest, CriticalityReject, pdu)
	if err != nil {
		m.ranUELog(ranUE).Errorf("[ngap] encode UEContextReleaseRequest amf_ue_ngap_id=%d cause_present=%t: %v",
			ctx.ID.AMF, cause != nil, err)
		return err
	}
	if err := m.sendLogged(ctx.StreamID, enc); err != nil {
		m.ranUELog(ranUE).Errorf("[ngap] send UEContextReleaseRequest amf_ue_ngap_id=%d stream=%d bytes=%d cause_present=%t: %v",
			ctx.ID.AMF, ctx.StreamID, len(enc), cause != nil, err)
		return err
	}
	m.ranUELog(ranUE).Debugf("[ngap] UEContextReleaseRequest TX queued from=CU-CP to=AMF amf_ue_ngap_id=%d stream=%d bytes=%d cause_present=%t",
		ctx.ID.AMF, ctx.StreamID, len(enc), cause != nil)
	return nil
}
