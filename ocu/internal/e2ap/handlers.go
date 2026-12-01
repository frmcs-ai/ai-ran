// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

// ServiceModelHandler is what each CU service-model package
// (kpm/rc/...) registers to react to RIC-initiated procedures
// targeting its RAN function id.
type ServiceModelHandler interface {
	OnSubscription(req RICSubscriptionRequest) (admitted []uint16, notAdmitted []uint16, ok bool)
	OnSubscriptionDelete(req RICSubscriptionDelete)
	OnControl(req RICControlRequest) (header []byte, message []byte, ack bool)
}

// RICSubscriptionRequest is the parsed inbound subscription.
type RICSubscriptionRequest struct {
	RequestorID   uint16
	InstanceID    uint16
	RANFunctionID uint16
	EventTrigger  []byte
	Actions       []RICAction
}

// RICAction is one action item in a subscription.
type RICAction struct {
	ActionID         uint16
	ActionType       uint8 // report/insert/policy
	ActionDefinition []byte
}

// RICSubscriptionDelete is the parsed subscription-delete.
type RICSubscriptionDelete struct {
	RequestorID   uint16
	InstanceID    uint16
	RANFunctionID uint16
}

// RICControlRequest is the parsed control request.
type RICControlRequest struct {
	RequestorID   uint16
	InstanceID    uint16
	RANFunctionID uint16
	CallProcessID []byte
	Header        []byte
	Message       []byte
	AckRequest    bool
}

// SetServiceModelHandler binds a handler to a RAN function ID.
func (m *Manager) SetServiceModelHandler(ranFnID uint16, h ServiceModelHandler) {
	m.smMu.Lock()
	if m.smHandlers == nil {
		m.smHandlers = make(map[uint16]ServiceModelHandler)
	}
	m.smHandlers[ranFnID] = h
	m.smMu.Unlock()
}

func (m *Manager) lookupSM(id uint16) ServiceModelHandler {
	m.smMu.RLock()
	defer m.smMu.RUnlock()
	return m.smHandlers[id]
}

// ───── handlers ───────────────────────────────────────────────────

func (m *Manager) handleSubscriptionRequest(streamID uint16, body []byte) {
	pdu := &e2apgen.RICsubscriptionRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e2ap] decode RICsubscriptionRequest: %v", err)
		return
	}
	req := RICSubscriptionRequest{}
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			if ie.Value.RICrequestID != nil {
				req.RequestorID = uint16(ie.Value.RICrequestID.RicRequestorID)
				req.InstanceID = uint16(ie.Value.RICrequestID.RicInstanceID)
			}
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				req.RANFunctionID = uint16(int64(*ie.Value.RANfunctionID))
			}
		}
	}
	m.log.Infof("[e2ap] RIC Subscription Request req=%d/%d fn=%d stream=%d",
		req.RequestorID, req.InstanceID, req.RANFunctionID, streamID)
	var admitted, notAdmitted []uint16
	if h := m.lookupSM(req.RANFunctionID); h != nil {
		admitted, notAdmitted, _ = h.OnSubscription(req)
	}
	if err := m.sendSubscriptionResponse(streamID, req, admitted, notAdmitted); err != nil {
		m.log.Warnf("[e2ap] send subscription response: %v", err)
	}
}

func (m *Manager) sendSubscriptionResponse(streamID uint16, req RICSubscriptionRequest, admitted, notAdmitted []uint16) error {
	resp := &e2apgen.RICsubscriptionResponse{}
	rid := &e2apgen.RICrequestID{RicRequestorID: int64(req.RequestorID), RicInstanceID: int64(req.InstanceID)}
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionResponseIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionResponseIEsValue{
			Present:      e2apgen.RICsubscriptionResponseIEsValuePresentRICrequestID,
			RICrequestID: rid,
		},
	})
	fn := e2apgen.RANfunctionID(int64(req.RANFunctionID))
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionResponseIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionResponseIEsValue{
			Present:       e2apgen.RICsubscriptionResponseIEsValuePresentRANfunctionID,
			RANfunctionID: &fn,
		},
	})
	admittedList := buildAdmittedList(admitted)
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionResponseIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionsAdmitted),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionResponseIEsValue{
			Present:               e2apgen.RICsubscriptionResponseIEsValuePresentRICactionAdmittedList,
			RICactionAdmittedList: &admittedList,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcRICSubscription, CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

func buildAdmittedList(admitted []uint16) e2apgen.RICactionAdmittedList {
	out := make(e2apgen.RICactionAdmittedList, 0, len(admitted))
	for _, id := range admitted {
		item := &e2apgen.RICactionAdmittedItem{RicActionID: e2apgen.RICactionID(int64(id))}
		out = append(out, e2apgen.RICactionAdmittedItemIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionAdmittedItem),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICactionAdmittedItemIEsValue{
				Present:               e2apgen.RICactionAdmittedItemIEsValuePresentRICactionAdmittedItem,
				RICactionAdmittedItem: item,
			},
		})
	}
	return out
}

func (m *Manager) handleSubscriptionDelete(streamID uint16, body []byte) {
	pdu := &e2apgen.RICsubscriptionDeleteRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e2ap] decode RICsubscriptionDeleteRequest: %v", err)
		return
	}
	del := RICSubscriptionDelete{}
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			if ie.Value.RICrequestID != nil {
				del.RequestorID = uint16(ie.Value.RICrequestID.RicRequestorID)
				del.InstanceID = uint16(ie.Value.RICrequestID.RicInstanceID)
			}
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				del.RANFunctionID = uint16(int64(*ie.Value.RANfunctionID))
			}
		}
	}
	m.log.Infof("[e2ap] RIC Subscription Delete req=%d/%d fn=%d stream=%d",
		del.RequestorID, del.InstanceID, del.RANFunctionID, streamID)
	if h := m.lookupSM(del.RANFunctionID); h != nil {
		h.OnSubscriptionDelete(del)
	}
}

func (m *Manager) handleControlRequest(streamID uint16, body []byte) {
	pdu := &e2apgen.RICcontrolRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e2ap] decode RICcontrolRequest: %v", err)
		return
	}
	req := RICControlRequest{}
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			if ie.Value.RICrequestID != nil {
				req.RequestorID = uint16(ie.Value.RICrequestID.RicRequestorID)
				req.InstanceID = uint16(ie.Value.RICrequestID.RicInstanceID)
			}
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				req.RANFunctionID = uint16(int64(*ie.Value.RANfunctionID))
			}
		case int64(e2apgen.IdRICcallProcessID):
			if ie.Value.RICcallProcessID != nil {
				req.CallProcessID = []byte(*ie.Value.RICcallProcessID)
			}
		case int64(e2apgen.IdRICcontrolHeader):
			if ie.Value.RICcontrolHeader != nil {
				req.Header = []byte(*ie.Value.RICcontrolHeader)
			}
		case int64(e2apgen.IdRICcontrolMessage):
			if ie.Value.RICcontrolMessage != nil {
				req.Message = []byte(*ie.Value.RICcontrolMessage)
			}
		case int64(e2apgen.IdRICcontrolAckRequest):
			if ie.Value.RICcontrolAckRequest != nil {
				req.AckRequest = int64(*ie.Value.RICcontrolAckRequest) != 0
			}
		}
	}
	m.log.Infof("[e2ap] RIC Control Request req=%d/%d fn=%d ack=%v stream=%d",
		req.RequestorID, req.InstanceID, req.RANFunctionID, req.AckRequest, streamID)
	var outcome []byte
	ackOK := true
	if h := m.lookupSM(req.RANFunctionID); h != nil {
		_, outcome, ackOK = h.OnControl(req)
	}
	if !req.AckRequest {
		return
	}
	if err := m.sendControlAcknowledge(streamID, req, outcome, ackOK); err != nil {
		m.log.Warnf("[e2ap] send control ack: %v", err)
	}
}

func (m *Manager) sendControlAcknowledge(streamID uint16, req RICControlRequest, outcome []byte, ok bool) error {
	if !ok {
		return nil // failure path not emitted in this minimal cut
	}
	ack := &e2apgen.RICcontrolAcknowledge{}
	rid := &e2apgen.RICrequestID{RicRequestorID: int64(req.RequestorID), RicInstanceID: int64(req.InstanceID)}
	ack.ProtocolIEs = append(ack.ProtocolIEs, e2apgen.RICcontrolAcknowledgeIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICcontrolAcknowledgeIEsValue{
			Present:      e2apgen.RICcontrolAcknowledgeIEsValuePresentRICrequestID,
			RICrequestID: rid,
		},
	})
	fn := e2apgen.RANfunctionID(int64(req.RANFunctionID))
	ack.ProtocolIEs = append(ack.ProtocolIEs, e2apgen.RICcontrolAcknowledgeIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICcontrolAcknowledgeIEsValue{
			Present:       e2apgen.RICcontrolAcknowledgeIEsValuePresentRANfunctionID,
			RANfunctionID: &fn,
		},
	})
	if len(outcome) > 0 {
		v := e2apgen.RICcontrolOutcome(outcome)
		ack.ProtocolIEs = append(ack.ProtocolIEs, e2apgen.RICcontrolAcknowledgeIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICcontrolOutcome),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICcontrolAcknowledgeIEsValue{
				Present:           e2apgen.RICcontrolAcknowledgeIEsValuePresentRICcontrolOutcome,
				RICcontrolOutcome: &v,
			},
		})
	}
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcRICControl, CriticalityReject, ack)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}
