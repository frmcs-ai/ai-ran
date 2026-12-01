// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"sync/atomic"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

// IndicationSource produces RIC Indication payloads on demand.
// Implementations live per Service Model:
//
//   - service_models/kpm  → wraps cell/UE counters into KPM IndicationMessage Format 1/3 etc.
//   - service_models/rc   → produces RIC Indication for RC report style
//
// The Manager calls Produce() when an indication is due. For KPM the
// "due" trigger is the Reporting Period timer in the subscription's
// event trigger; for RC it's an asynchronous event from the C data
// path bridge.
type IndicationSource interface {
	// Produce builds the Indication Header + Message for a given
	// subscription + accepted action. Returns the two opaque OCTET
	// STRINGs and a sequence number to embed in the PDU.
	Produce(sub *Subscription, action SubscribedAction) (header, message []byte, sn uint32, err error)
}

// sources is keyed by RANFunctionID. Registered at Manager build time.
type sourceRegistry struct {
	byFn map[uint16]IndicationSource
}

func newSourceRegistry() *sourceRegistry {
	return &sourceRegistry{byFn: make(map[uint16]IndicationSource)}
}

// RegisterIndicationSource binds an IndicationSource to a RAN-function
// ID. The KPM SM and the RC SM each register here at startup.
func (m *Manager) RegisterIndicationSource(ranFnID uint16, src IndicationSource) {
	m.mu.Lock()
	m.indSources.byFn[ranFnID] = src
	m.mu.Unlock()
}

// nextIndicationSN returns a monotonic per-Manager sequence number.
// Wire SN field is 32-bit per O-RAN.WG3.E2AP §9.1.16.
func (m *Manager) nextIndicationSN() uint32 {
	return atomic.AddUint32(&m.indSN, 1)
}

// produceIndication is called by the periodic indication driver when
// a subscription's reporting period elapses. It produces and sends
// one RIC Indication PDU per accepted action — wrapping each
// IndicationSource's header+message in the RICindication envelope
// (O-RAN.WG3.E2AP §9.2.7) and transmitting on the subscription's
// bound SCTP stream.
func (m *Manager) produceIndication(sub *Subscription) {
	m.mu.Lock()
	src := m.indSources.byFn[sub.RANFunctionID]
	m.mu.Unlock()
	if src == nil {
		return
	}
	for _, action := range sub.Actions {
		hdr, msg, sn, err := src.Produce(sub, action)
		if err != nil {
			m.log.Warnf("[e2ap] indication produce failed (fn=%d action=%d): %v",
				sub.RANFunctionID, action.ActionID, err)
			continue
		}
		if err := m.sendRICIndication(sub, action, hdr, msg, sn); err != nil {
			m.log.Warnf("[e2ap] indication send failed (fn=%d action=%d): %v",
				sub.RANFunctionID, action.ActionID, err)
		}
	}
}

// sendRICIndication builds the RICindication PDU and transmits it on
// sub.StreamID. IndicationType is derived from action.ActionType
// (0=report → 0=report, 1=insert → 1=insert; policy actions don't
// produce indications). The wire IEs:
//
//	RICrequestID         (mandatory)
//	RANfunctionID        (mandatory)
//	RICactionID          (mandatory)
//	RICindicationSN      (optional but supplied for traceability)
//	RICindicationType    (mandatory)
//	RICindicationHeader  (mandatory)
//	RICindicationMessage (mandatory)
func (m *Manager) sendRICIndication(sub *Subscription, action SubscribedAction,
	hdr, msg []byte, sn uint32) error {

	if action.ActionType > 1 {
		// Policy actions are unidirectional — they don't generate
		// indications from the E2 Node side.
		return nil
	}

	reqID := &e2apgen.RICrequestID{
		RicRequestorID: int64(sub.ID.RequestorID),
		RicInstanceID:  int64(sub.ID.InstanceID),
	}
	fn := e2apgen.RANfunctionID(int64(sub.RANFunctionID))
	actID := e2apgen.RICactionID(int64(action.ActionID))
	indSN := e2apgen.RICindicationSN(int64(sn & 0xffff))
	indType := e2apgen.RICindicationType(int64(action.ActionType))
	indHdr := e2apgen.RICindicationHeader(hdr)
	indMsg := e2apgen.RICindicationMessage(msg)

	pdu := &e2apgen.RICindication{}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICindicationIEsValue{
			Present:      e2apgen.RICindicationIEsValuePresentRICrequestID,
			RICrequestID: reqID,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICindicationIEsValue{
			Present:       e2apgen.RICindicationIEsValuePresentRANfunctionID,
			RANfunctionID: &fn,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICindicationIEsValue{
			Present:     e2apgen.RICindicationIEsValuePresentRICactionID,
			RICactionID: &actID,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICindicationSN),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICindicationIEsValue{
			Present:         e2apgen.RICindicationIEsValuePresentRICindicationSN,
			RICindicationSN: &indSN,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICindicationType),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICindicationIEsValue{
			Present:           e2apgen.RICindicationIEsValuePresentRICindicationType,
			RICindicationType: &indType,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICindicationHeader),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICindicationIEsValue{
			Present:             e2apgen.RICindicationIEsValuePresentRICindicationHeader,
			RICindicationHeader: &indHdr,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICindicationMessage),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICindicationIEsValue{
			Present:              e2apgen.RICindicationIEsValuePresentRICindicationMessage,
			RICindicationMessage: &indMsg,
		},
	})

	enc, err := EncodePDU(PresentInitiatingMessage, ProcRICIndication, CriticalityIgnore, pdu)
	if err != nil {
		return err
	}
	return m.sendLogged(sub.StreamID, enc)
}

// EmitIndications walks the active subscriptions for a given RAN
// function ID and runs produceIndication on each. The caller (e.g.
// a KPM reporting-period ticker) drives the cadence; we keep the
// producer fan-out here so subscription bookkeeping stays in one
// place. Returns the count of subscriptions visited.
func (m *Manager) EmitIndications(ranFnID uint16) int {
	subs := m.subs.ForRANFunction(ranFnID)
	for _, s := range subs {
		m.produceIndication(s)
	}
	return len(subs)
}
