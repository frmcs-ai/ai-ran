// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"fmt"
	"sync"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

// ControlHandler decides what to do when the RIC sends a Control
// Request. One handler per Service Model. The KPM SM has no control
// actions; the RC SM maps the request to RRM admission decisions and
// MAC scheduler hints via the bridge.
type ControlHandler interface {
	// Handle is invoked with the decoded Control PDU body's Header
	// and Message OCTET STRINGs plus the call-process ID. The
	// handler returns the Control Outcome payload to send back to
	// the RIC (or an error which becomes a Control Failure outcome).
	Handle(callProcessID []byte, header, message []byte) (outcome []byte, err error)
}

// controlRegistry maps RANFunctionID → handler.
type controlRegistry struct {
	mu      sync.RWMutex
	byRanFn map[uint16]ControlHandler
}

func newControlRegistry() *controlRegistry {
	return &controlRegistry{byRanFn: make(map[uint16]ControlHandler)}
}

// RegisterControlHandler binds a handler to a RAN-function ID.
func (m *Manager) RegisterControlHandler(ranFnID uint16, h ControlHandler) {
	m.controls.mu.Lock()
	m.controls.byRanFn[ranFnID] = h
	m.controls.mu.Unlock()
}

// handleControlRequest decodes the RIC Control Request, looks up the
// per-RANFunctionID handler, invokes it, and replies with either
// RICcontrolAcknowledge or RICcontrolFailure per the ack-request bit
// and the handler outcome.
func (m *Manager) handleControlRequest(streamID uint16, body []byte) error {
	pdu := &e2apgen.RICcontrolRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e2ap: decode RICcontrolRequest: %w", err)
	}
	var (
		reqID     *e2apgen.RICrequestID
		ranFnID   uint16
		callProc  []byte
		header    []byte
		message   []byte
		ackNeeded bool
	)
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			reqID = ie.Value.RICrequestID
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				ranFnID = uint16(int64(*ie.Value.RANfunctionID))
			}
		case int64(e2apgen.IdRICcallProcessID):
			if ie.Value.RICcallProcessID != nil {
				callProc = []byte(*ie.Value.RICcallProcessID)
			}
		case int64(e2apgen.IdRICcontrolHeader):
			if ie.Value.RICcontrolHeader != nil {
				header = []byte(*ie.Value.RICcontrolHeader)
			}
		case int64(e2apgen.IdRICcontrolMessage):
			if ie.Value.RICcontrolMessage != nil {
				message = []byte(*ie.Value.RICcontrolMessage)
			}
		case int64(e2apgen.IdRICcontrolAckRequest):
			if ie.Value.RICcontrolAckRequest != nil {
				ackNeeded = int64(*ie.Value.RICcontrolAckRequest) == 0 // 0=ack, 1=noAck
			}
		}
	}
	if reqID == nil {
		return fmt.Errorf("e2ap: missing RICrequestID in RICcontrolRequest")
	}

	m.controls.mu.RLock()
	h := m.controls.byRanFn[ranFnID]
	m.controls.mu.RUnlock()
	if h == nil {
		m.log.Warnf("[e2ap] control req for unknown RANFunctionID=%d", ranFnID)
		return m.sendControlFailure(streamID, reqID, ranFnID, callProc, causeRANFunctionIDInvalid())
	}

	outcome, err := h.Handle(callProc, header, message)
	if err != nil {
		m.log.Warnf("[e2ap] control handler fn=%d: %v", ranFnID, err)
		return m.sendControlFailure(streamID, reqID, ranFnID, callProc, causeControlFailed())
	}
	if !ackNeeded {
		return nil
	}
	return m.sendControlAcknowledge(streamID, reqID, ranFnID, callProc, outcome)
}

func (m *Manager) sendControlAcknowledge(streamID uint16, reqID *e2apgen.RICrequestID, ranFnID uint16,
	callProc []byte, outcome []byte) error {

	resp := &e2apgen.RICcontrolAcknowledge{}
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICcontrolAcknowledgeIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICcontrolAcknowledgeIEsValue{
			Present:      e2apgen.RICcontrolAcknowledgeIEsValuePresentRICrequestID,
			RICrequestID: reqID,
		},
	})
	fn := e2apgen.RANfunctionID(int64(ranFnID))
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICcontrolAcknowledgeIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICcontrolAcknowledgeIEsValue{
			Present:       e2apgen.RICcontrolAcknowledgeIEsValuePresentRANfunctionID,
			RANfunctionID: &fn,
		},
	})
	if len(callProc) > 0 {
		cp := e2apgen.RICcallProcessID(callProc)
		resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICcontrolAcknowledgeIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICcallProcessID),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICcontrolAcknowledgeIEsValue{
				Present:          e2apgen.RICcontrolAcknowledgeIEsValuePresentRICcallProcessID,
				RICcallProcessID: &cp,
			},
		})
	}
	if len(outcome) > 0 {
		out := e2apgen.RICcontrolOutcome(outcome)
		resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICcontrolAcknowledgeIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICcontrolOutcome),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICcontrolAcknowledgeIEsValue{
				Present:           e2apgen.RICcontrolAcknowledgeIEsValuePresentRICcontrolOutcome,
				RICcontrolOutcome: &out,
			},
		})
	}
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcRICControl, CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

func (m *Manager) sendControlFailure(streamID uint16, reqID *e2apgen.RICrequestID, ranFnID uint16,
	callProc []byte, cause *e2apgen.Cause) error {

	resp := &e2apgen.RICcontrolFailure{}
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICcontrolFailureIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICcontrolFailureIEsValue{
			Present:      e2apgen.RICcontrolFailureIEsValuePresentRICrequestID,
			RICrequestID: reqID,
		},
	})
	fn := e2apgen.RANfunctionID(int64(ranFnID))
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICcontrolFailureIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICcontrolFailureIEsValue{
			Present:       e2apgen.RICcontrolFailureIEsValuePresentRANfunctionID,
			RANfunctionID: &fn,
		},
	})
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICcontrolFailureIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdCause),
		Criticality: e2apgen.Criticality(CriticalityIgnore),
		Value: e2apgen.RICcontrolFailureIEsValue{
			Present: e2apgen.RICcontrolFailureIEsValuePresentCause,
			Cause:   cause,
		},
	})
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, ProcRICControl, CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

// causeControlFailed maps a handler-returned error into an E2AP
// Cause. We use ricRequest=control-failed-to-execute (enumerant 11).
func causeControlFailed() *e2apgen.Cause {
	v := e2apgen.CauseRICrequest(11)
	return &e2apgen.Cause{
		Present:    e2apgen.CausePresentRicRequest,
		RicRequest: &v,
	}
}
