// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"sync/atomic"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// nextTxID returns the next monotonic transaction ID (0..255).
func (s *Server) nextTxID() int64 {
	return int64(atomic.AddUint32(&s.txCounter, 1) % 256)
}

// ───── RIC Service Query (originator) ────────────────────────────

// SendRICServiceQuery asks an E2 Node to re-announce its RAN function
// list. The Node replies with RIC Service Update.
func (s *Server) SendRICServiceQuery(assoc sctp.AssocID) error {
	pdu := &e2apgen.RICserviceQuery{}
	tx := e2apgen.TransactionID(s.nextTxID())
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICserviceQueryIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICserviceQueryIEsValue{
			Present:       e2apgen.RICserviceQueryIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcRICServiceQuery, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return s.sendLogged(assoc, 0, enc)
}

// ───── E2 Connection Update (originator) ─────────────────────────

// SendE2ConnectionUpdate is called when the RIC's SCTP TNL set
// changes (a new RIC node IP came online or an old one drops).
func (s *Server) SendE2ConnectionUpdate(assoc sctp.AssocID, extras []e2apgen.E2connectionUpdateIEsEntry) error {
	pdu := &e2apgen.E2connectionUpdate{}
	tx := e2apgen.TransactionID(s.nextTxID())
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.E2connectionUpdateIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.E2connectionUpdateIEsValue{
			Present:       e2apgen.E2connectionUpdateIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, extras...)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcE2ConnectionUpdate, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return s.sendLogged(assoc, 0, enc)
}

func (s *Server) handleE2ConnectionUpdateAck(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.E2connectionUpdateAcknowledge{}
	_ = pdu.UnmarshalAPER(body)
	s.log.Infof("[e2ap] E2 Connection Update Ack from assoc %d", assoc)
}

// ───── Subscription Delete Required (E2 Node-initiated) ──────────

func (s *Server) handleSubscriptionDeleteRequired(assoc sctp.AssocID, streamID uint16, body []byte) {
	pdu := &e2apgen.RICsubscriptionDeleteRequired{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode RICsubscriptionDeleteRequired: %v", err)
		return
	}
	s.log.Infof("[e2ap] RIC Subscription Delete Required from assoc %d", assoc)
	// Caller (xApp hub) is notified via SubscriptionEventConsumer.
	s.deleteRequiredMu.RLock()
	c := s.onDeleteRequired
	s.deleteRequiredMu.RUnlock()
	if c != nil {
		c(assoc, pdu)
	}
}

// SubscriptionDeleteRequiredConsumer is the contract upper layers
// implement to react to node-initiated tear-downs.
type SubscriptionDeleteRequiredConsumer func(assoc sctp.AssocID, pdu *e2apgen.RICsubscriptionDeleteRequired)

// SetSubscriptionDeleteRequiredConsumer binds a callback.
func (s *Server) SetSubscriptionDeleteRequiredConsumer(c SubscriptionDeleteRequiredConsumer) {
	s.deleteRequiredMu.Lock()
	s.onDeleteRequired = c
	s.deleteRequiredMu.Unlock()
}

// ───── E2 Removal (originator + handlers) ─────────────────────────

// SendE2RemovalRequest initiates orderly teardown of the E2 association.
func (s *Server) SendE2RemovalRequest(assoc sctp.AssocID) error {
	pdu := &e2apgen.E2RemovalRequest{}
	tx := e2apgen.TransactionID(s.nextTxID())
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.E2RemovalRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.E2RemovalRequestIEsValue{
			Present:       e2apgen.E2RemovalRequestIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcE2Removal, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return s.sendLogged(assoc, 0, enc)
}

func (s *Server) handleE2RemovalResponse(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.E2RemovalResponse{}
	_ = pdu.UnmarshalAPER(body)
	s.log.Infof("[e2ap] E2 Removal Response from assoc %d — closing", assoc)
	s.nodes.Drop(assoc)
}

func (s *Server) handleE2RemovalFailure(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.E2RemovalFailure{}
	_ = pdu.UnmarshalAPER(body)
	s.log.Warnf("[e2ap] E2 Removal Failure from assoc %d", assoc)
}

// ───── Subscription Modification Required (E2 Node-initiated) ────

func (s *Server) handleSubscriptionModificationRequired(assoc sctp.AssocID, streamID uint16, body []byte) {
	pdu := &e2apgen.RICsubscriptionModificationRequired{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode RICsubscriptionModificationRequired: %v", err)
		return
	}
	s.log.Infof("[e2ap] RIC Subscription Modification Required from assoc %d", assoc)
	// Only an explicitly registered upper-layer consumer acts on the request;
	// there is no implicit confirm or accept path.
	s.modRequiredMu.RLock()
	c := s.onModificationRequired
	s.modRequiredMu.RUnlock()
	if c != nil {
		c(assoc, pdu)
	}
}

// SubscriptionModificationRequiredConsumer callback.
type SubscriptionModificationRequiredConsumer func(assoc sctp.AssocID, pdu *e2apgen.RICsubscriptionModificationRequired)

// SetSubscriptionModificationRequiredConsumer binds a callback.
func (s *Server) SetSubscriptionModificationRequiredConsumer(c SubscriptionModificationRequiredConsumer) {
	s.modRequiredMu.Lock()
	s.onModificationRequired = c
	s.modRequiredMu.Unlock()
}

// ───── RIC Query (originator + response handlers) ───────────────

// SendRICQueryRequest emits a generic RIC Query (used per-SM for
// stateful interrogation; mostly RC).
func (s *Server) SendRICQueryRequest(assoc sctp.AssocID, id SubID, ranFnID uint16, header, def []byte) error {
	pdu := &e2apgen.RICqueryRequest{}
	rid := &e2apgen.RICrequestID{
		RicRequestorID: int64(id.RequestorID),
		RicInstanceID:  int64(id.InstanceID),
	}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICqueryRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICqueryRequestIEsValue{
			Present:      e2apgen.RICqueryRequestIEsValuePresentRICrequestID,
			RICrequestID: rid,
		},
	})
	fn := e2apgen.RANfunctionID(int64(ranFnID))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICqueryRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICqueryRequestIEsValue{
			Present:       e2apgen.RICqueryRequestIEsValuePresentRANfunctionID,
			RANfunctionID: &fn,
		},
	})
	if len(header) > 0 {
		h := e2apgen.RICqueryHeader(header)
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICqueryRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICqueryHeader),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICqueryRequestIEsValue{
				Present:        e2apgen.RICqueryRequestIEsValuePresentRICqueryHeader,
				RICqueryHeader: &h,
			},
		})
	}
	if len(def) > 0 {
		d := e2apgen.RICqueryDefinition(def)
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICqueryRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICqueryDefinition),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICqueryRequestIEsValue{
				Present:            e2apgen.RICqueryRequestIEsValuePresentRICqueryDefinition,
				RICqueryDefinition: &d,
			},
		})
	}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcRICQuery, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return s.sendLogged(assoc, 0, enc)
}

func (s *Server) handleRICQueryResponse(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.RICqueryResponse{}
	_ = pdu.UnmarshalAPER(body)
	s.log.Infof("[e2ap] RIC Query Response from assoc %d", assoc)
}

func (s *Server) handleRICQueryFailure(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.RICqueryFailure{}
	_ = pdu.UnmarshalAPER(body)
	s.log.Warnf("[e2ap] RIC Query Failure from assoc %d", assoc)
}

// ───── Subscription Audit (originator) ───────────────────────────

// SendSubscriptionAuditRequest asks the E2 Node to confirm a set of
// subscription IDs are still active. Used for periodic reconciliation.
func (s *Server) SendSubscriptionAuditRequest(assoc sctp.AssocID, id SubID) error {
	pdu := &e2apgen.RICsubscriptionAuditRequest{}
	rid := &e2apgen.RICrequestID{
		RicRequestorID: int64(id.RequestorID),
		RicInstanceID:  int64(id.InstanceID),
	}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICsubscriptionAuditRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionAuditRequestIEsValue{
			Present:      e2apgen.RICsubscriptionAuditRequestIEsValuePresentRICrequestID,
			RICrequestID: rid,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcRICSubscriptionAudit, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return s.sendLogged(assoc, 0, enc)
}

func (s *Server) handleRICSubscriptionAuditResponse(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.RICsubscriptionAuditResponse{}
	_ = pdu.UnmarshalAPER(body)
	s.log.Infof("[e2ap] RIC Subscription Audit Response from assoc %d", assoc)
}

// ───── Service Load (originator + handler) ───────────────────────

// SendRICServiceLoadStatusRequest queries E2 Node load.
func (s *Server) SendRICServiceLoadStatusRequest(assoc sctp.AssocID, measurementID int64) error {
	pdu := &e2apgen.RICserviceLoadStatusRequest{}
	mid := e2apgen.LoadMeasurementID(measurementID)
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICserviceLoadStatusRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdE2nodeLoadMeasurementID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICserviceLoadStatusRequestIEsValue{
			Present:           e2apgen.RICserviceLoadStatusRequestIEsValuePresentLoadMeasurementID,
			LoadMeasurementID: &mid,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcRICServiceLoadStatus, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return s.sendLogged(assoc, 0, enc)
}

func (s *Server) handleRICServiceLoadStatusResponse(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.RICserviceLoadStatusResponse{}
	_ = pdu.UnmarshalAPER(body)
	s.log.Infof("[e2ap] RIC Service Load Status Response from assoc %d", assoc)
}

func (s *Server) handleRICServiceLoadUpdate(assoc sctp.AssocID, streamID uint16, body []byte) {
	pdu := &e2apgen.RICserviceLoadUpdate{}
	_ = pdu.UnmarshalAPER(body)
	s.log.Infof("[e2ap] RIC Service Load Update from assoc %d stream=%d", assoc, streamID)
}

// ───── Subscription State Control (originator) ───────────────────

// SendSubscriptionStateControl emits the generated
// RICsubscriptionStateControlRequest PDU.
func (s *Server) SendSubscriptionStateControl(assoc sctp.AssocID, id SubID) error {
	pdu := &e2apgen.RICsubscriptionStateControlRequest{}
	rid := &e2apgen.RICrequestID{
		RicRequestorID: int64(id.RequestorID),
		RicInstanceID:  int64(id.InstanceID),
	}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICsubscriptionStateControlRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionStateControlRequestIEsValue{
			Present:      e2apgen.RICsubscriptionStateControlRequestIEsValuePresentRICrequestID,
			RICrequestID: rid,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcRICSubscriptionStateControl, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return s.sendLogged(assoc, 0, enc)
}

func (s *Server) handleRICSubscriptionStateControlResponse(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.RICsubscriptionStateControlResponse{}
	_ = pdu.UnmarshalAPER(body)
	s.log.Infof("[e2ap] RIC Subscription State Control Response from assoc %d", assoc)
}

// ───── RIC Assistance family ─────────────────────────────────────

// SendRICAssistanceRequest invites the E2 Node to start producing
// RICAssistance events for a function.
func (s *Server) SendRICAssistanceRequest(assoc sctp.AssocID, id SubID, header, message []byte) error {
	pdu := &e2apgen.RICassistanceRequest{}
	rid := &e2apgen.RICrequestID{
		RicRequestorID: int64(id.RequestorID),
		RicInstanceID:  int64(id.InstanceID),
	}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICassistanceRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICassistanceRequestIEsValue{
			Present:      e2apgen.RICassistanceRequestIEsValuePresentRICrequestID,
			RICrequestID: rid,
		},
	})
	if len(header) > 0 {
		h := e2apgen.RICassistanceHeader(header)
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICassistanceRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICassistanceHeader),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICassistanceRequestIEsValue{
				Present:             e2apgen.RICassistanceRequestIEsValuePresentRICassistanceHeader,
				RICassistanceHeader: &h,
			},
		})
	}
	if len(message) > 0 {
		m := e2apgen.RICassistanceMessage(message)
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICassistanceRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICassistanceMessage),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICassistanceRequestIEsValue{
				Present:              e2apgen.RICassistanceRequestIEsValuePresentRICassistanceMessage,
				RICassistanceMessage: &m,
			},
		})
	}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcRICAssistance, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return s.sendLogged(assoc, 0, enc)
}

// SendRICAssistanceHalt stops Assistance events.
func (s *Server) SendRICAssistanceHalt(assoc sctp.AssocID, id SubID) error {
	pdu := &e2apgen.RICassistanceHalt{}
	rid := &e2apgen.RICrequestID{
		RicRequestorID: int64(id.RequestorID),
		RicInstanceID:  int64(id.InstanceID),
	}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICassistanceHaltIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICassistanceHaltIEsValue{
			Present:      e2apgen.RICassistanceHaltIEsValuePresentRICrequestID,
			RICrequestID: rid,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcRICAssistanceHalt, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return s.sendLogged(assoc, 0, enc)
}

func (s *Server) handleRICAssistanceResponse(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.RICassistanceResponse{}
	_ = pdu.UnmarshalAPER(body)
	s.log.Infof("[e2ap] RIC Assistance Response from assoc %d", assoc)
}

func (s *Server) handleRICAssistanceIndication(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.RICassistanceIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode RICassistanceIndication: %v", err)
		return
	}
	s.log.Infof("[e2ap] RIC Assistance Indication from assoc %d", assoc)
	s.assistanceMu.RLock()
	c := s.onAssistance
	s.assistanceMu.RUnlock()
	if c != nil {
		c(assoc, pdu)
	}
}

// AssistanceConsumer callback for RIC Assistance Indication events.
type AssistanceConsumer func(assoc sctp.AssocID, pdu *e2apgen.RICassistanceIndication)

// SetAssistanceConsumer binds a callback.
func (s *Server) SetAssistanceConsumer(c AssistanceConsumer) {
	s.assistanceMu.Lock()
	s.onAssistance = c
	s.assistanceMu.Unlock()
}

// ───── E2 Resource Status Reporting (originator + handler) ───────

// SendE2ResourceStatusReportingInitiation begins periodic resource
// status updates from the E2 Node.
func (s *Server) SendE2ResourceStatusReportingInitiation(assoc sctp.AssocID, extras []e2apgen.E2ResourceStatusRequestIEsEntry) error {
	pdu := &e2apgen.E2ResourceStatusRequest{}
	tx := e2apgen.TransactionID(s.nextTxID())
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.E2ResourceStatusRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.E2ResourceStatusRequestIEsValue{
			Present:       e2apgen.E2ResourceStatusRequestIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, extras...)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcE2ResourceStatusReportingInit, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return s.sendLogged(assoc, 0, enc)
}

func (s *Server) handleE2ResourceStatusResponse(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.E2ResourceStatusResponse{}
	_ = pdu.UnmarshalAPER(body)
	s.log.Infof("[e2ap] E2 Resource Status Response from assoc %d", assoc)
}

func (s *Server) handleE2ResourceStatusUpdate(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.E2ResourceStatusUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode E2 Resource Status Update: %v", err)
		return
	}
	s.log.Infof("[e2ap] E2 Resource Status Update from assoc %d", assoc)
	s.resourceMu.RLock()
	c := s.onResourceStatus
	s.resourceMu.RUnlock()
	if c != nil {
		c(assoc, pdu)
	}
}

// ResourceStatusConsumer callback.
type ResourceStatusConsumer func(assoc sctp.AssocID, pdu *e2apgen.E2ResourceStatusUpdate)

// SetResourceStatusConsumer binds a callback.
func (s *Server) SetResourceStatusConsumer(c ResourceStatusConsumer) {
	s.resourceMu.Lock()
	s.onResourceStatus = c
	s.resourceMu.Unlock()
}
