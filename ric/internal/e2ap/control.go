// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// ControlRequest captures what an xApp asked us to push as a RIC
// Control Request on a specific E2 Node. The CallProcessID is the
// xApp's correlation handle, opaque to the RIC.
type ControlRequest struct {
	Assoc         sctp.AssocID
	ID            SubID // RICrequestID (xApp + instance)
	RANFunctionID uint16
	CallProcessID []byte // opaque; mirrored in outcome
	Header        []byte // E2SM-specific control header
	Message       []byte // E2SM-specific control message
	AckRequest    bool   // true → ackRequest=0, false → ackRequest=1
}

// ControlOutcome surfaces the result of a Control Request.
type ControlOutcome struct {
	ID            SubID
	RANFunctionID uint16
	CallProcessID []byte
	Outcome       []byte // present on Acknowledge
	Failure       string // non-empty on Failure
}

// pendingControl tracks a Control Request awaiting outcome.
type pendingControl struct {
	req    ControlRequest
	doneCh chan ControlOutcome
}

type controlRegistry struct {
	mu        sync.RWMutex
	nextReqID atomic.Uint32
	pending   map[SubID]*pendingControl
}

func newControlRegistry() *controlRegistry {
	return &controlRegistry{pending: make(map[SubID]*pendingControl)}
}

// dropAssoc fails every pending Control whose Request.Assoc matches.
func (r *controlRegistry) dropAssoc(assoc sctp.AssocID) {
	r.mu.Lock()
	for id, p := range r.pending {
		if p.req.Assoc != assoc {
			continue
		}
		select {
		case p.doneCh <- ControlOutcome{ID: id, RANFunctionID: p.req.RANFunctionID, Failure: "assoc dropped"}:
		default:
		}
		delete(r.pending, id)
	}
	r.mu.Unlock()
}

func (r *controlRegistry) allocateID() SubID {
	for {
		sequence := r.nextReqID.Add(1)
		requestor := uint16(sequence)
		if requestor == 0 {
			continue
		}
		return SubID{RequestorID: requestor, InstanceID: uint16(sequence >> 16)}
	}
}

// Control sends a RIC Control Request and returns a channel that
// delivers the outcome. The channel is closed if AckRequest=false
// (fire-and-forget); otherwise it carries one ControlOutcome.
func (s *Server) Control(req ControlRequest) (<-chan ControlOutcome, error) {
	if req.ID.RequestorID == 0 {
		req.ID = s.controls.allocateID()
	}
	if s.nodes.Get(req.Assoc) == nil {
		return nil, fmt.Errorf("e2ap: control on unknown assoc %d", req.Assoc)
	}
	enc, err := encodeControlRequest(req)
	if err != nil {
		return nil, err
	}
	doneCh := make(chan ControlOutcome, 1)
	if req.AckRequest {
		s.controls.mu.Lock()
		s.controls.pending[req.ID] = &pendingControl{req: req, doneCh: doneCh}
		s.controls.mu.Unlock()
	} else {
		close(doneCh)
	}
	if err := s.sendLogged(req.Assoc, 0, enc); err != nil {
		if req.AckRequest {
			s.controls.mu.Lock()
			delete(s.controls.pending, req.ID)
			s.controls.mu.Unlock()
			select {
			case doneCh <- ControlOutcome{ID: req.ID, RANFunctionID: req.RANFunctionID, Failure: err.Error()}:
			default:
			}
		}
		return doneCh, err
	}
	s.log.Infof("[e2ap] control request TX queued from=RIC to=E2-node assoc=%d sub=%+v fn=%d ack=%v",
		req.Assoc, req.ID, req.RANFunctionID, req.AckRequest)
	return doneCh, nil
}

func encodeControlRequest(req ControlRequest) ([]byte, error) {
	pdu := &e2apgen.RICcontrolRequest{}

	// RICrequestID
	{
		v := &e2apgen.RICrequestID{
			RicRequestorID: int64(req.ID.RequestorID),
			RicInstanceID:  int64(req.ID.InstanceID),
		}
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICcontrolRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICcontrolRequestIEsValue{
				Present:      e2apgen.RICcontrolRequestIEsValuePresentRICrequestID,
				RICrequestID: v,
			},
		})
	}

	// RANfunctionID
	{
		fn := e2apgen.RANfunctionID(int64(req.RANFunctionID))
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICcontrolRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICcontrolRequestIEsValue{
				Present:       e2apgen.RICcontrolRequestIEsValuePresentRANfunctionID,
				RANfunctionID: &fn,
			},
		})
	}

	// Optional RICcallProcessID
	if len(req.CallProcessID) > 0 {
		cp := e2apgen.RICcallProcessID(req.CallProcessID)
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICcontrolRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICcallProcessID),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICcontrolRequestIEsValue{
				Present:          e2apgen.RICcontrolRequestIEsValuePresentRICcallProcessID,
				RICcallProcessID: &cp,
			},
		})
	}

	// RICcontrolHeader
	{
		hdr := e2apgen.RICcontrolHeader(req.Header)
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICcontrolRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICcontrolHeader),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICcontrolRequestIEsValue{
				Present:          e2apgen.RICcontrolRequestIEsValuePresentRICcontrolHeader,
				RICcontrolHeader: &hdr,
			},
		})
	}

	// RICcontrolMessage
	{
		msg := e2apgen.RICcontrolMessage(req.Message)
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICcontrolRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICcontrolMessage),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICcontrolRequestIEsValue{
				Present:           e2apgen.RICcontrolRequestIEsValuePresentRICcontrolMessage,
				RICcontrolMessage: &msg,
			},
		})
	}

	// RICcontrolAckRequest
	{
		ack := e2apgen.RICcontrolAckRequest(0) // 0=ack
		if !req.AckRequest {
			ack = 1 // 1=noAck
		}
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICcontrolRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICcontrolAckRequest),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICcontrolRequestIEsValue{
				Present:              e2apgen.RICcontrolRequestIEsValuePresentRICcontrolAckRequest,
				RICcontrolAckRequest: &ack,
			},
		})
	}

	return EncodePDU(PresentInitiatingMessage, ProcRICControl, CriticalityReject, pdu)
}

func (s *Server) handleControlAcknowledge(assoc sctp.AssocID, body []byte) {
	resp := &e2apgen.RICcontrolAcknowledge{}
	if err := resp.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode RICcontrolAcknowledge from assoc %d: %v", assoc, err)
		return
	}
	var out ControlOutcome
	for _, ie := range resp.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			if ie.Value.RICrequestID != nil {
				out.ID = SubID{
					RequestorID: uint16(ie.Value.RICrequestID.RicRequestorID),
					InstanceID:  uint16(ie.Value.RICrequestID.RicInstanceID),
				}
			}
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				out.RANFunctionID = uint16(int64(*ie.Value.RANfunctionID))
			}
		case int64(e2apgen.IdRICcallProcessID):
			if ie.Value.RICcallProcessID != nil {
				out.CallProcessID = []byte(*ie.Value.RICcallProcessID)
			}
		case int64(e2apgen.IdRICcontrolOutcome):
			if ie.Value.RICcontrolOutcome != nil {
				out.Outcome = []byte(*ie.Value.RICcontrolOutcome)
			}
		}
	}
	s.completeControl(out.ID, out, assoc)
}

func (s *Server) handleControlFailure(assoc sctp.AssocID, body []byte) {
	resp := &e2apgen.RICcontrolFailure{}
	if err := resp.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode RICcontrolFailure from assoc %d: %v", assoc, err)
		return
	}
	out := ControlOutcome{Failure: "E2 Node returned RICcontrolFailure"}
	for _, ie := range resp.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			if ie.Value.RICrequestID != nil {
				out.ID = SubID{
					RequestorID: uint16(ie.Value.RICrequestID.RicRequestorID),
					InstanceID:  uint16(ie.Value.RICrequestID.RicInstanceID),
				}
			}
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				out.RANFunctionID = uint16(int64(*ie.Value.RANfunctionID))
			}
		case int64(e2apgen.IdRICcallProcessID):
			if ie.Value.RICcallProcessID != nil {
				out.CallProcessID = []byte(*ie.Value.RICcallProcessID)
			}
		}
	}
	s.completeControl(out.ID, out, assoc)
}

func (s *Server) completeControl(id SubID, outcome ControlOutcome, assoc sctp.AssocID) {
	s.controls.mu.Lock()
	pend, ok := s.controls.pending[id]
	delete(s.controls.pending, id)
	s.controls.mu.Unlock()
	if !ok {
		s.log.Warnf("[e2ap] unsolicited control outcome assoc=%d sub=%+v", assoc, id)
		return
	}
	select {
	case pend.doneCh <- outcome:
	default:
	}
}

// ErrUnknownNode surfaces when callers reference an Assoc that hasn't
// completed E2 Setup.
var ErrUnknownNode = errors.New("e2ap: unknown E2 Node association")
