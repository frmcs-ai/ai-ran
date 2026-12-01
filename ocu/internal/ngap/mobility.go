// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// NGAP UE Mobility Management procedures, per 3GPP TS 38.413
// §9.2.3 Mobility Management messages.
//
// Verified against checked-in local TS 38.413 v19.3.0 at
// specs/3gpp/ran/ts_138413v190300p__NGAP.pdf (procedures in clause 8.4,
// message definitions in clause 9.2.3).
// These complete the 5G SA handover + cell-change flow.
//
//   - 9.2.3.1 Handover Preparation
//     source-CU originates HandoverRequired; AMF responds with
//     HandoverCommand (success) or HandoverPreparationFailure.
//   - 9.2.3.2 Handover Resource Allocation
//     target-CU receives HandoverRequest; responds with
//     HandoverRequestAcknowledge or HandoverFailure. The
//     "handle" side already existed in handlers.go; the
//     Acknowledge originator lives in uecontext.go's
//     SendPDUSessionResourceSetupResponse / equivalent path.
//   - 9.2.3.3 Path Switch Request
//     target-CU originates PathSwitchRequest after the UE
//     attaches; AMF responds with Ack or Failure.
//   - 9.2.3.4 Handover Cancellation
//     source-CU originates HandoverCancel; AMF responds with
//     HandoverCancelAcknowledge.
//   - 9.2.3.5 Handover Notify
//     target-CU originates HandoverNotify (Class-2, no response)
//     after the UE has been successfully handed over and source
//     resources can be released.
//   - 9.2.2.4 UE Context Modification
//     AMF originates UEContextModificationRequest (slice / 5QI
//     reconfig); RAN responds with Response or Failure.
package ngap

import (
	"fmt"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

// ───── Handover Preparation (§8.4.1 / §9.2.3.1) ───────────────────

// HOSession is one PDU session the source CU asks the AMF to move
// (PDUSessionResourceListHORqd, §9.3.1.98). Transfer is the opaque
// HandoverRequiredTransfer (§9.3.4.9) octet string.
type HOSession struct {
	ID       uint8
	Transfer []byte
}

// HandoverRequiredParams carries every mandatory IE of
// HANDOVER REQUIRED (TS 38.413 §9.2.3.1).
type HandoverRequiredParams struct {
	AMFUE uint64
	RANUE uint64
	// Target NG-RAN node + the TAI the UE is heading for.
	TargetGNB GlobalGNBIdentity
	TargetTAC [3]byte
	// Cause is mandatory in HANDOVER REQUIRED (local TS 38.413 v19.3.0
	// clause 9.2.3.1) and must be supplied by the mobility decision.
	Cause *ngapgen.Cause
	// Sessions to relocate; at least one per §9.2.3.1.
	Sessions []HOSession
	// SourceToTarget is the Source NG-RAN Node to Target NG-RAN Node
	// Transparent Container (§9.3.1.29) — the RRC HandoverPreparation
	// Information the target decodes.
	SourceToTarget []byte
}

// SendHandoverRequired is the source-side Class-1 originator
// (TS 38.413 §9.2.3.1). The CU triggers HO toward the AMF; the
// AMF returns HandoverCommand or HandoverPreparationFailure.
func (m *Manager) SendHandoverRequired(p HandoverRequiredParams) error {
	req, err := BuildHandoverRequired(p)
	if err != nil {
		return err
	}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdHandoverPreparation), CriticalityReject, req)
	if err != nil {
		return err
	}
	return m.sendUEForRAN(p.RANUE, enc)
}

// BuildHandoverRequired assembles the HANDOVER REQUIRED IE list
// (§9.2.3.1). Split from Send for testability.
func BuildHandoverRequired(p HandoverRequiredParams) (*ngapgen.HandoverRequired, error) {
	if p.Cause == nil {
		return nil, fmt.Errorf("ngap: HandoverRequired requires an explicit Cause")
	}
	req := &ngapgen.HandoverRequired{}
	amf := ngapgen.AMFUENGAPID(p.AMFUE)
	ran := ngapgen.RANUENGAPID(p.RANUE)
	hoType := ngapgen.HandoverType_Intra5gs
	cause := p.Cause

	req.ProtocolIEs = append(req.ProtocolIEs,
		ngapgen.HandoverRequiredIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdAMFUENGAPID),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.HandoverRequiredIEsValue{
				Present:     ngapgen.HandoverRequiredIEsValuePresentAMFUENGAPID,
				AMFUENGAPID: &amf,
			},
		},
		ngapgen.HandoverRequiredIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.HandoverRequiredIEsValue{
				Present:     ngapgen.HandoverRequiredIEsValuePresentRANUENGAPID,
				RANUENGAPID: &ran,
			},
		},
		ngapgen.HandoverRequiredIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdHandoverType),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.HandoverRequiredIEsValue{
				Present:      ngapgen.HandoverRequiredIEsValuePresentHandoverType,
				HandoverType: &hoType,
			},
		},
		ngapgen.HandoverRequiredIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdCause),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.HandoverRequiredIEsValue{
				Present: ngapgen.HandoverRequiredIEsValuePresentCause,
				Cause:   cause,
			},
		},
		ngapgen.HandoverRequiredIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdTargetID),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.HandoverRequiredIEsValue{
				Present:  ngapgen.HandoverRequiredIEsValuePresentTargetID,
				TargetID: buildTargetID(p.TargetGNB, p.TargetTAC),
			},
		},
	)

	if len(p.Sessions) > 0 {
		list := make(ngapgen.PDUSessionResourceListHORqd, 0, len(p.Sessions))
		for _, s := range p.Sessions {
			list = append(list, ngapgen.PDUSessionResourceItemHORqd{
				PDUSessionID:             ngapgen.PDUSessionID(s.ID),
				HandoverRequiredTransfer: s.Transfer,
			})
		}
		req.ProtocolIEs = append(req.ProtocolIEs, ngapgen.HandoverRequiredIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdPDUSessionResourceListHORqd),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.HandoverRequiredIEsValue{
				Present:                     ngapgen.HandoverRequiredIEsValuePresentPDUSessionResourceListHORqd,
				PDUSessionResourceListHORqd: &list,
			},
		})
	}

	container := ngapgen.SourceToTargetTransparentContainer(p.SourceToTarget)
	req.ProtocolIEs = append(req.ProtocolIEs, ngapgen.HandoverRequiredIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdSourceToTargetTransparentContainer),
		Criticality: ngapgen.Criticality(CriticalityReject),
		Value: ngapgen.HandoverRequiredIEsValue{
			Present:                            ngapgen.HandoverRequiredIEsValuePresentSourceToTargetTransparentContainer,
			SourceToTargetTransparentContainer: &container,
		},
	})
	return req, nil
}

// buildTargetID assembles TargetID → targetRANNodeID (§9.3.1.25)
// with the gNB flavour of GlobalRANNodeID + the selected TAI.
func buildTargetID(gnb GlobalGNBIdentity, tac [3]byte) *ngapgen.TargetID {
	bs := bitStringFromUint(gnb.GNBID, gnb.GNBIDLen)
	return &ngapgen.TargetID{
		Present: ngapgen.TargetIDPresentTargetRANNodeID,
		TargetRANNodeID: &ngapgen.TargetRANNodeID{
			GlobalRANNodeID: ngapgen.GlobalRANNodeID{
				Present: ngapgen.GlobalRANNodeIDPresentGlobalGNBID,
				GlobalGNBID: &ngapgen.GlobalGNBID{
					PLMNIdentity: ngapgen.PLMNIdentity(gnb.PLMN[:]),
					GNBID: ngapgen.GNBID{
						Present: ngapgen.GNBIDPresentGNBID,
						GNBID:   &bs,
					},
				},
			},
			SelectedTAI: ngapgen.TAI{
				PLMNIdentity: ngapgen.PLMNIdentity(gnb.PLMN[:]),
				TAC:          ngapgen.TAC(tac[:]),
			},
		},
	}
}

// HandleHandoverCommand processes the AMF's positive response and
// surfaces the UE pair + target container to the observer.
func (m *Manager) HandleHandoverCommand(streamID uint16, body []byte) error {
	pdu := &ngapgen.HandoverCommand{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode HandoverCommand: %w", err)
	}
	var amfUE, ranUE uint64
	var container []byte
	for _, ie := range pdu.ProtocolIEs {
		switch ie.Value.Present {
		case ngapgen.HandoverCommandIEsValuePresentAMFUENGAPID:
			if ie.Value.AMFUENGAPID != nil {
				amfUE = uint64(*ie.Value.AMFUENGAPID)
			}
		case ngapgen.HandoverCommandIEsValuePresentRANUENGAPID:
			if ie.Value.RANUENGAPID != nil {
				ranUE = uint64(*ie.Value.RANUENGAPID)
			}
		case ngapgen.HandoverCommandIEsValuePresentTargetToSourceTransparentContainer:
			if ie.Value.TargetToSourceTransparentContainer != nil {
				container = []byte(*ie.Value.TargetToSourceTransparentContainer)
			}
		}
	}
	m.log.Infof("[ngap] HandoverCommand stream=%d amfUE=%d ranUE=%d container=%dB",
		streamID, amfUE, ranUE, len(container))
	if cb := m.snapshotHOResult(); cb != nil {
		cb(HandoverResult{Kind: HOCommand, AMFUE: amfUE, RANUE: ranUE, Container: container})
	}
	return nil
}

// HandleHandoverPreparationFailure surfaces the AMF's rejection.
func (m *Manager) HandleHandoverPreparationFailure(streamID uint16, body []byte) error {
	pdu := &ngapgen.HandoverPreparationFailure{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode HandoverPreparationFailure: %w", err)
	}
	var amfUE, ranUE uint64
	for _, ie := range pdu.ProtocolIEs {
		switch ie.Value.Present {
		case ngapgen.HandoverPreparationFailureIEsValuePresentAMFUENGAPID:
			if ie.Value.AMFUENGAPID != nil {
				amfUE = uint64(*ie.Value.AMFUENGAPID)
			}
		case ngapgen.HandoverPreparationFailureIEsValuePresentRANUENGAPID:
			if ie.Value.RANUENGAPID != nil {
				ranUE = uint64(*ie.Value.RANUENGAPID)
			}
		}
	}
	m.log.Warnf("[ngap] HandoverPreparationFailure stream=%d amfUE=%d ranUE=%d",
		streamID, amfUE, ranUE)
	if cb := m.snapshotHOResult(); cb != nil {
		cb(HandoverResult{Kind: HOPreparationFailure, AMFUE: amfUE, RANUE: ranUE})
	}
	return nil
}

// ───── Handover Notify (§8.4.3 / §9.2.3.5) ────────────────────────

// SendHandoverNotify is a Class-2 originator from the target CU
// after the UE has attached + the HO has completed (TS 38.413
// §9.2.3.7). Source AMF releases source-side resources on this
// trigger. No response PDU. Location is the serving cell the UE
// landed on and is mandatory; mobility code must not substitute the CU's
// first configured cell for the UE's observed target location.
func (m *Manager) SendHandoverNotify(amfUE, ranUE uint64, loc *ngapgen.UserLocationInformation) error {
	pdu := &ngapgen.HandoverNotify{}
	amf := ngapgen.AMFUENGAPID(amfUE)
	ran := ngapgen.RANUENGAPID(ranUE)
	if loc == nil {
		return fmt.Errorf("ngap: HandoverNotify requires the observed target UserLocationInformation")
	}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs,
		ngapgen.HandoverNotifyIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdAMFUENGAPID),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.HandoverNotifyIEsValue{
				Present:     ngapgen.HandoverNotifyIEsValuePresentAMFUENGAPID,
				AMFUENGAPID: &amf,
			},
		},
		ngapgen.HandoverNotifyIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.HandoverNotifyIEsValue{
				Present:     ngapgen.HandoverNotifyIEsValuePresentRANUENGAPID,
				RANUENGAPID: &ran,
			},
		},
		ngapgen.HandoverNotifyIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdUserLocationInformation),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.HandoverNotifyIEsValue{
				Present:                 ngapgen.HandoverNotifyIEsValuePresentUserLocationInformation,
				UserLocationInformation: loc,
			},
		},
	)
	enc, err := EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdHandoverNotification), CriticalityIgnore, pdu)
	if err != nil {
		return err
	}
	return m.sendUEForRAN(ranUE, enc)
}

// servingLocation builds UserLocationInformation → NR (§9.3.1.16)
// from the configured global gNB identity + first supported TA: the
// NR-CGI cell identity is the gNB ID left-aligned in the 36-bit
// NR Cell Identity (gNB ID prefix + all-zero local cell part).
func (m *Manager) servingLocation() (*ngapgen.UserLocationInformation, error) {
	id, err := parseGlobalGNBID(m.cfg.GlobalGNBID)
	if err != nil {
		return nil, fmt.Errorf("ngap: servingLocation: %w", err)
	}
	var tac [3]byte
	if len(m.cfg.TALs) > 0 {
		tac = m.cfg.TALs[0].TAC
	}
	// 36-bit NR Cell Identity: gNB ID occupies the most significant
	// GNBIDLen bits (TS 38.413 §9.3.1.7).
	cell := id.GNBID << (36 - uint(id.GNBIDLen))
	cellBits := bitStringFromUint(cell, 36)
	return &ngapgen.UserLocationInformation{
		Present: ngapgen.UserLocationInformationPresentUserLocationInformationNR,
		UserLocationInformationNR: &ngapgen.UserLocationInformationNR{
			NRCGI: ngapgen.NRCGI{
				PLMNIdentity:   ngapgen.PLMNIdentity(id.PLMN[:]),
				NRCellIdentity: ngapgen.NRCellIdentity(cellBits),
			},
			TAI: ngapgen.TAI{
				PLMNIdentity: ngapgen.PLMNIdentity(id.PLMN[:]),
				TAC:          ngapgen.TAC(tac[:]),
			},
		},
	}, nil
}

// HandleHandoverNotify is fired when the target CU emits to the
// AMF (we're acting as AMF / observing). For the typical RAN-side
// node this is mostly diagnostic — the SourceAMF receives this
// from the target AMF, not directly from the RAN.
func (m *Manager) HandleHandoverNotify(streamID uint16, body []byte) error {
	pdu := &ngapgen.HandoverNotify{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode HandoverNotify: %w", err)
	}
	m.log.Infof("[ngap] HandoverNotify stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// ───── Path Switch Request (§8.4.4 / §9.2.3.3) ────────────────────

// PathSwitchSession is one PDU session whose DL path the target CU
// asks the AMF/UPF to switch (PDUSessionResourceToBeSwitchedDLList).
type PathSwitchSession struct {
	ID     uint8
	DLAddr []byte // NG-U DL transport address (4B IPv4 / 16B IPv6)
	DLTEID uint32 // NG-U DL GTP TEID at the target CU-UP
	QFIs   []int64
}

// PathSwitchParams carries the PATH SWITCH REQUEST IEs (§9.2.3.3).
type PathSwitchParams struct {
	RANUE       uint64 // target-CU allocated RAN UE NGAP ID
	SourceAMFUE uint64 // AMF UE NGAP ID known at the source
	Sessions    []PathSwitchSession
	// SecCap is the capability bitmap previously received for this UE.
	// It is UE state, not deployment policy, and must never be invented.
	SecCap *ngapgen.UESecurityCapabilities
}

// BuildPathSwitchRequestTransfer encodes the per-session
// PathSwitchRequestTransfer (§9.3.4.8): the target's DL NG-U tunnel
// plus the accepted QoS flows.
func BuildPathSwitchRequestTransfer(dlAddr []byte, dlTEID uint32, qfis []int64) ([]byte, error) {
	teid := []byte{byte(dlTEID >> 24), byte(dlTEID >> 16), byte(dlTEID >> 8), byte(dlTEID)}
	accepted := make(ngapgen.QosFlowAcceptedList, 0, len(qfis))
	for _, q := range qfis {
		accepted = append(accepted, ngapgen.QosFlowAcceptedItem{
			QosFlowIdentifier: ngapgen.QosFlowIdentifier(q),
		})
	}
	tr := &ngapgen.PathSwitchRequestTransfer{
		DLNGUUPTNLInformation: ngapgen.UPTransportLayerInformation{
			Present: ngapgen.UPTransportLayerInformationPresentGTPTunnel,
			GTPTunnel: &ngapgen.GTPTunnel{
				TransportLayerAddress: bitStringFromBytes(dlAddr),
				GTPTEID:               ngapgen.GTPTEID(teid),
			},
		},
		QosFlowAcceptedList: accepted,
	}
	return tr.MarshalAPER()
}

// bitStringFromBytes wraps a whole byte slice as a BIT STRING.
func bitStringFromBytes(b []byte) ngapgen.TransportLayerAddress {
	return ngapgen.TransportLayerAddress(runtime.BitString{
		Bytes:     append([]byte(nil), b...),
		BitLength: uint64(len(b) * 8),
	})
}

// SendPathSwitchRequest is the target-CU Class-1 originator
// (TS 38.413 §9.2.3.3). The CU emits this after the UE has attached
// on the target side to move the DL NG-U path; the AMF returns
// Acknowledge or Failure.
func (m *Manager) SendPathSwitchRequest(p PathSwitchParams) error {
	req, err := m.BuildPathSwitchRequest(p)
	if err != nil {
		return err
	}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdPathSwitchRequest), CriticalityReject, req)
	if err != nil {
		return err
	}
	return m.sendUEForRAN(p.RANUE, enc)
}

// BuildPathSwitchRequest assembles the PATH SWITCH REQUEST IE list
// (§9.2.3.3). Split from Send for testability.
func (m *Manager) BuildPathSwitchRequest(p PathSwitchParams) (*ngapgen.PathSwitchRequest, error) {
	if len(p.Sessions) == 0 {
		return nil, fmt.Errorf("ngap: PathSwitchRequest needs >=1 session (§9.2.3.3)")
	}
	req := &ngapgen.PathSwitchRequest{}
	ran := ngapgen.RANUENGAPID(p.RANUE)
	amf := ngapgen.AMFUENGAPID(p.SourceAMFUE)
	loc, err := m.servingLocation()
	if err != nil {
		return nil, err
	}
	if p.SecCap == nil {
		return nil, fmt.Errorf("ngap: PathSwitchRequest requires UE security capabilities from UE context")
	}
	sec := p.SecCap

	list := make(ngapgen.PDUSessionResourceToBeSwitchedDLList, 0, len(p.Sessions))
	for _, s := range p.Sessions {
		tr, err := BuildPathSwitchRequestTransfer(s.DLAddr, s.DLTEID, s.QFIs)
		if err != nil {
			return nil, fmt.Errorf("ngap: PathSwitchRequestTransfer session=%d: %w", s.ID, err)
		}
		list = append(list, ngapgen.PDUSessionResourceToBeSwitchedDLItem{
			PDUSessionID:              ngapgen.PDUSessionID(s.ID),
			PathSwitchRequestTransfer: tr,
		})
	}

	req.ProtocolIEs = append(req.ProtocolIEs,
		ngapgen.PathSwitchRequestIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.PathSwitchRequestIEsValue{
				Present:     ngapgen.PathSwitchRequestIEsValuePresentRANUENGAPID,
				RANUENGAPID: &ran,
			},
		},
		ngapgen.PathSwitchRequestIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdSourceAMFUENGAPID),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.PathSwitchRequestIEsValue{
				Present:     ngapgen.PathSwitchRequestIEsValuePresentAMFUENGAPID,
				AMFUENGAPID: &amf,
			},
		},
		ngapgen.PathSwitchRequestIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdUserLocationInformation),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.PathSwitchRequestIEsValue{
				Present:                 ngapgen.PathSwitchRequestIEsValuePresentUserLocationInformation,
				UserLocationInformation: loc,
			},
		},
		ngapgen.PathSwitchRequestIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdUESecurityCapabilities),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.PathSwitchRequestIEsValue{
				Present:                ngapgen.PathSwitchRequestIEsValuePresentUESecurityCapabilities,
				UESecurityCapabilities: sec,
			},
		},
		ngapgen.PathSwitchRequestIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdPDUSessionResourceToBeSwitchedDLList),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.PathSwitchRequestIEsValue{
				Present:                              ngapgen.PathSwitchRequestIEsValuePresentPDUSessionResourceToBeSwitchedDLList,
				PDUSessionResourceToBeSwitchedDLList: &list,
			},
		},
	)
	return req, nil
}

// HandlePathSwitchRequestAcknowledge closes the path-switch loop:
// the AMF confirms the DL path moved and may re-key the AS security
// context (§9.2.3.4 SecurityContext IE: NCC + NH). The new AMF UE
// NGAP ID replaces the source's binding in the UE table.
func (m *Manager) HandlePathSwitchRequestAcknowledge(streamID uint16, body []byte) error {
	pdu := &ngapgen.PathSwitchRequestAcknowledge{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode PathSwitchRequestAcknowledge: %w", err)
	}
	res := PathSwitchResult{OK: true, NCC: -1}
	for _, ie := range pdu.ProtocolIEs {
		switch ie.Value.Present {
		case ngapgen.PathSwitchRequestAcknowledgeIEsValuePresentAMFUENGAPID:
			if ie.Value.AMFUENGAPID != nil {
				res.AMFUE = uint64(*ie.Value.AMFUENGAPID)
			}
		case ngapgen.PathSwitchRequestAcknowledgeIEsValuePresentRANUENGAPID:
			if ie.Value.RANUENGAPID != nil {
				res.RANUE = uint64(*ie.Value.RANUENGAPID)
			}
		case ngapgen.PathSwitchRequestAcknowledgeIEsValuePresentSecurityContext:
			if sc := ie.Value.SecurityContext; sc != nil {
				res.NCC = int(sc.NextHopChainingCount)
				res.NH = append([]byte(nil), sc.NextHopNH.Bytes...)
			}
		case ngapgen.PathSwitchRequestAcknowledgeIEsValuePresentPDUSessionResourceSwitchedList:
			if ie.Value.PDUSessionResourceSwitchedList != nil {
				res.SwitchedSessions = len(*ie.Value.PDUSessionResourceSwitchedList)
			}
		}
	}
	// Re-bind the (possibly new) AMF UE NGAP ID (§8.4.4.2: "the
	// NG-RAN node shall ... store the received AMF UE NGAP ID").
	if res.RANUE != 0 && res.AMFUE != 0 {
		m.ues.BindAMF(res.RANUE, res.AMFUE)
	}
	m.log.Infof("[ngap] PathSwitchRequestAcknowledge stream=%d amfUE=%d ranUE=%d ncc=%d switched=%d",
		streamID, res.AMFUE, res.RANUE, res.NCC, res.SwitchedSessions)
	if cb := m.snapshotPathSwitchResult(); cb != nil {
		cb(res)
	}
	return nil
}

// HandlePathSwitchRequestFailure surfaces the AMF's rejection —
// the target CU must back out the HO (§8.4.4.3).
func (m *Manager) HandlePathSwitchRequestFailure(streamID uint16, body []byte) error {
	pdu := &ngapgen.PathSwitchRequestFailure{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode PathSwitchRequestFailure: %w", err)
	}
	res := PathSwitchResult{OK: false, NCC: -1}
	for _, ie := range pdu.ProtocolIEs {
		switch ie.Value.Present {
		case ngapgen.PathSwitchRequestFailureIEsValuePresentAMFUENGAPID:
			if ie.Value.AMFUENGAPID != nil {
				res.AMFUE = uint64(*ie.Value.AMFUENGAPID)
			}
		case ngapgen.PathSwitchRequestFailureIEsValuePresentRANUENGAPID:
			if ie.Value.RANUENGAPID != nil {
				res.RANUE = uint64(*ie.Value.RANUENGAPID)
			}
		}
	}
	m.log.Warnf("[ngap] PathSwitchRequestFailure stream=%d amfUE=%d ranUE=%d",
		streamID, res.AMFUE, res.RANUE)
	if cb := m.snapshotPathSwitchResult(); cb != nil {
		cb(res)
	}
	return nil
}

// ───── Handover Cancellation (§8.4.5 / §9.2.3.11) ─────────────────

// SendHandoverCancel is the source-CU Class-1 originator that
// aborts an in-progress HO (TS 38.413 §9.2.3.11). Cause is mandatory and
// must describe the actual cancellation decision.
func (m *Manager) SendHandoverCancel(amfUE, ranUE uint64, cause *ngapgen.Cause) error {
	cancel, err := BuildHandoverCancel(amfUE, ranUE, cause)
	if err != nil {
		return err
	}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdHandoverCancel), CriticalityReject, cancel)
	if err != nil {
		return err
	}
	return m.sendUEForRAN(ranUE, enc)
}

// BuildHandoverCancel assembles the HANDOVER CANCEL IE list
// (§9.2.3.11). Split from Send for testability.
func BuildHandoverCancel(amfUE, ranUE uint64, cause *ngapgen.Cause) (*ngapgen.HandoverCancel, error) {
	if cause == nil {
		return nil, fmt.Errorf("ngap: HandoverCancel requires an explicit Cause")
	}
	cancel := &ngapgen.HandoverCancel{}
	amf := ngapgen.AMFUENGAPID(amfUE)
	ran := ngapgen.RANUENGAPID(ranUE)
	cancel.ProtocolIEs = append(cancel.ProtocolIEs,
		ngapgen.HandoverCancelIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdAMFUENGAPID),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.HandoverCancelIEsValue{
				Present:     ngapgen.HandoverCancelIEsValuePresentAMFUENGAPID,
				AMFUENGAPID: &amf,
			},
		},
		ngapgen.HandoverCancelIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.HandoverCancelIEsValue{
				Present:     ngapgen.HandoverCancelIEsValuePresentRANUENGAPID,
				RANUENGAPID: &ran,
			},
		},
		ngapgen.HandoverCancelIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdCause),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.HandoverCancelIEsValue{
				Present: ngapgen.HandoverCancelIEsValuePresentCause,
				Cause:   cause,
			},
		},
	)
	return cancel, nil
}

// HandleHandoverCancelAcknowledge logs the AMF's confirmation.
func (m *Manager) HandleHandoverCancelAcknowledge(streamID uint16, body []byte) error {
	pdu := &ngapgen.HandoverCancelAcknowledge{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode HandoverCancelAcknowledge: %w", err)
	}
	m.log.Infof("[ngap] HandoverCancel Acknowledge stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// ───── UE Context Modification (§8.3.4 / §9.2.2.7) ────────────────

// HandleUEContextModificationRequest receives the AMF's Class-1
// modification trigger (TS 38.413 §9.2.2.7) — slice list change,
// 5QI mapping change, AMBR update. RAN responds with Response or
// Failure. Today we ack-only with an empty Response.
func (m *Manager) HandleUEContextModificationRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.UEContextModificationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode UEContextModificationRequest: %w", err)
	}
	m.log.Infof("[ngap] UEContextModification Request stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	resp := &ngapgen.UEContextModificationResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdUEContextModification), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

// SendUEContextModificationFailure emits the failure variant if
// the RAN can't accept the modification.
func (m *Manager) SendUEContextModificationFailure(streamID uint16) error {
	fail := &ngapgen.UEContextModificationFailure{}
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, int64(ngapgen.IdUEContextModification), CriticalityReject, fail)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

// ───── mobility observers ─────────────────────────────────────────

// HandoverResultKind discriminates HO-preparation outcomes.
type HandoverResultKind int

const (
	HOCommand            HandoverResultKind = iota // §9.2.3.10 HandoverCommand
	HOPreparationFailure                           // §9.2.3.12
)

// HandoverResult is delivered to the OnHandoverResult observer.
type HandoverResult struct {
	Kind      HandoverResultKind
	AMFUE     uint64
	RANUE     uint64
	Container []byte // Target→Source transparent container (Command only)
}

// PathSwitchResult is delivered to the OnPathSwitchResult observer.
// NCC is -1 when the ack carried no SecurityContext.
type PathSwitchResult struct {
	OK               bool
	AMFUE            uint64
	RANUE            uint64
	NCC              int
	NH               []byte
	SwitchedSessions int
}

// OnHandoverResult registers the HO-preparation outcome observer.
func (m *Manager) OnHandoverResult(fn func(HandoverResult)) {
	m.mu.Lock()
	m.hoResultCB = fn
	m.mu.Unlock()
}

// OnPathSwitchResult registers the path-switch outcome observer.
func (m *Manager) OnPathSwitchResult(fn func(PathSwitchResult)) {
	m.mu.Lock()
	m.pathSwitchCB = fn
	m.mu.Unlock()
}

func (m *Manager) snapshotHOResult() func(HandoverResult) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.hoResultCB
}

func (m *Manager) snapshotPathSwitchResult() func(PathSwitchResult) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.pathSwitchCB
}
