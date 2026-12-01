// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"fmt"
	"sync"
	"sync/atomic"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// SubID is the (RequestorID, InstanceID) tuple bound to one RIC
// Subscription. The RIC allocates RequestorID per xApp + sub-instance.
type SubID struct {
	RequestorID uint16
	InstanceID  uint16
}

// SubscriptionAction is one accepted action inside a Subscription.
type SubscriptionAction struct {
	ActionID   uint16
	ActionType uint8  // 0=report, 1=insert, 2=policy
	Definition []byte // opaque per-SM
	// ExecutionOrder is required when this action is added through a
	// Subscription Modification. Nil is rejected; zero remains a valid value
	// when the caller explicitly supplies it.
	ExecutionOrder   *uint8
	SubsequentAction *SubsequentAction
}

// SubsequentAction carries the generated codec's wait/continue fields. Its
// normative authority is O-RAN.WG3.TS.E2AP-R004-v08.00; numeric values remain
// an internal API representation and are mapped through the generated codec.
type SubsequentAction struct {
	Type       uint8 // 0=continue, 1=wait
	TimeToWait uint8
}

// SubscriptionRequest captures what an xApp asked us to subscribe to
// on a specific E2 Node.
type SubscriptionRequest struct {
	Assoc         sctp.AssocID
	ID            SubID
	RANFunctionID uint16
	EventTrigger  []byte
	Actions       []SubscriptionAction
}

// pendingSub tracks a Subscription Request awaiting its outcome. The
// Server fills in Response (or Failure) on the inbound side.
type pendingSub struct {
	req    SubscriptionRequest
	doneCh chan SubscriptionOutcome
}

// SubscriptionOutcome is what the requesting xApp sees once the
// E2 Node responds (or the request times out elsewhere).
type SubscriptionOutcome struct {
	ID            SubID
	RANFunctionID uint16
	Admitted      []uint16 // RICactionIDs admitted
	NotAdmitted   []uint16 // RICactionIDs rejected
	Failure       string   // non-empty when E2 Node returned RICsubscriptionFailure
}

// subRegistry tracks pending and live subscriptions keyed by SubID.
type subRegistry struct {
	mu          sync.RWMutex
	nextReqID   atomic.Uint32
	pending     map[SubID]*pendingSub
	pendingDel  map[SubID]*pendingSubDelete
	pendingMods map[SubID]*pendingMod
	live        map[SubID]SubscriptionRequest
}

func newSubRegistry() *subRegistry {
	return &subRegistry{
		pending:     make(map[SubID]*pendingSub),
		pendingDel:  make(map[SubID]*pendingSubDelete),
		pendingMods: make(map[SubID]*pendingMod),
		live:        make(map[SubID]SubscriptionRequest),
	}
}

// dropAssoc fails every pending subscription whose Request.Assoc
// matches `assoc`, then forgets every live subscription bound to it.
// Used when the E2 Node disappears.
func (r *subRegistry) dropAssoc(assoc sctp.AssocID) {
	r.mu.Lock()
	for id, p := range r.pending {
		if p.req.Assoc != assoc {
			continue
		}
		select {
		case p.doneCh <- SubscriptionOutcome{ID: id, RANFunctionID: p.req.RANFunctionID, Failure: "assoc dropped"}:
		default:
		}
		delete(r.pending, id)
	}
	for id, req := range r.live {
		if req.Assoc == assoc {
			delete(r.live, id)
		}
	}
	for id, p := range r.pendingDel {
		if p.assoc != assoc {
			continue
		}
		select {
		case p.doneCh <- SubscriptionDeleteOutcome{ID: id, RANFunctionID: p.fnID, Failure: "assoc dropped"}:
		default:
		}
		delete(r.pendingDel, id)
	}
	r.mu.Unlock()
}

// allocateID maps one monotonic process-local sequence onto the complete
// (RequestorID, InstanceID) tuple. RequestorID zero remains the public API's
// "allocate for me" sentinel, so that low-word value is skipped. This is a
// process-local correlation allocator, not a standards-defined default.
func (r *subRegistry) allocateID() SubID {
	for {
		sequence := r.nextReqID.Add(1)
		requestor := uint16(sequence)
		if requestor == 0 {
			continue
		}
		return SubID{RequestorID: requestor, InstanceID: uint16(sequence >> 16)}
	}
}

// Subscribe sends a RIC Subscription Request to the named E2 Node and
// returns a channel that delivers the outcome. The xApp blocks on the
// channel; the Server's dispatcher writes to it when the matching
// Response or Failure arrives. Caller must keep the channel buffered
// (the Server's writer doesn't block).
func (s *Server) Subscribe(req SubscriptionRequest) (<-chan SubscriptionOutcome, error) {
	if req.ID.RequestorID == 0 {
		req.ID = s.subs.allocateID()
	}
	if s.nodes.Get(req.Assoc) == nil {
		return nil, fmt.Errorf("e2ap: subscribe on unknown assoc %d", req.Assoc)
	}
	enc, err := encodeSubscriptionRequest(req)
	if err != nil {
		return nil, err
	}
	doneCh := make(chan SubscriptionOutcome, 1)
	s.subs.mu.Lock()
	s.subs.pending[req.ID] = &pendingSub{req: req, doneCh: doneCh}
	s.subs.mu.Unlock()
	if err := s.sendLogged(req.Assoc, 0, enc); err != nil {
		s.subs.mu.Lock()
		delete(s.subs.pending, req.ID)
		s.subs.mu.Unlock()
		select {
		case doneCh <- SubscriptionOutcome{ID: req.ID, RANFunctionID: req.RANFunctionID, Failure: err.Error()}:
		default:
		}
		return doneCh, err
	}
	s.log.Infof("[e2ap] subscription request TX queued from=RIC to=E2-node assoc=%d sub=%+v fn=%d",
		req.Assoc, req.ID, req.RANFunctionID)
	// Drive FSM IDLE → SUBSCRIBE_SENT (arms T_RICSubscription).
	s.subFSM(SubKey(int64(req.ID.RequestorID), int64(req.ID.InstanceID))).
		Send(fsm.Event{Type: EvSubscriptionSend})
	return doneCh, nil
}

// LiveSubscriptions returns a snapshot for observability.
func (s *Server) LiveSubscriptions() []SubscriptionRequest {
	s.subs.mu.RLock()
	defer s.subs.mu.RUnlock()
	out := make([]SubscriptionRequest, 0, len(s.subs.live))
	for _, r := range s.subs.live {
		out = append(out, r)
	}
	return out
}

// encodeSubscriptionRequest builds the RIC Subscription Request represented
// by the checked-in generated codec.
func encodeSubscriptionRequest(req SubscriptionRequest) ([]byte, error) {
	pdu := &e2apgen.RICsubscriptionRequest{}

	// RICrequestID
	{
		v := &e2apgen.RICrequestID{
			RicRequestorID: int64(req.ID.RequestorID),
			RicInstanceID:  int64(req.ID.InstanceID),
		}
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICsubscriptionRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICsubscriptionRequestIEsValue{
				Present:      e2apgen.RICsubscriptionRequestIEsValuePresentRICrequestID,
				RICrequestID: v,
			},
		})
	}

	// RANfunctionID
	{
		fn := e2apgen.RANfunctionID(int64(req.RANFunctionID))
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICsubscriptionRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICsubscriptionRequestIEsValue{
				Present:       e2apgen.RICsubscriptionRequestIEsValuePresentRANfunctionID,
				RANfunctionID: &fn,
			},
		})
	}

	// RICsubscriptionDetails (event trigger + action list)
	{
		actionList := make(e2apgen.RICactionsToBeSetupList, 0, len(req.Actions))
		for _, a := range req.Actions {
			item := &e2apgen.RICactionToBeSetupItem{
				RicActionID:   e2apgen.RICactionID(int64(a.ActionID)),
				RicActionType: e2apgen.RICactionType(int64(a.ActionType)),
			}
			if len(a.Definition) > 0 {
				d := e2apgen.RICactionDefinition(a.Definition)
				item.RicActionDefinition = &d
			}
			if a.SubsequentAction != nil {
				item.RicSubsequentAction = &e2apgen.RICsubsequentAction{
					RicSubsequentActionType: e2apgen.RICsubsequentActionType(int64(a.SubsequentAction.Type)),
					RicTimeToWait:           e2apgen.RICtimeToWait(int64(a.SubsequentAction.TimeToWait)),
				}
			}
			actionList = append(actionList, e2apgen.RICactionToBeSetupItemIEsEntry{
				Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionToBeSetupItem),
				Criticality: e2apgen.Criticality(CriticalityReject),
				Value: e2apgen.RICactionToBeSetupItemIEsValue{
					Present:                e2apgen.RICactionToBeSetupItemIEsValuePresentRICactionToBeSetupItem,
					RICactionToBeSetupItem: item,
				},
			})
		}
		details := &e2apgen.RICsubscriptionDetails{
			RicEventTriggerDefinition: e2apgen.RICeventTriggerDefinition(req.EventTrigger),
			RicActionToBeSetupList:    actionList,
		}
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICsubscriptionRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICsubscriptionDetails),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICsubscriptionRequestIEsValue{
				Present:                e2apgen.RICsubscriptionRequestIEsValuePresentRICsubscriptionDetails,
				RICsubscriptionDetails: details,
			},
		})
	}

	return EncodePDU(PresentInitiatingMessage, ProcRICSubscription, CriticalityReject, pdu)
}

// handleSubscriptionResponse decodes a RIC Subscription Response and
// signals the requesting xApp via its outcome channel.
func (s *Server) handleSubscriptionResponse(assoc sctp.AssocID, body []byte) {
	resp := &e2apgen.RICsubscriptionResponse{}
	if err := resp.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode RICsubscriptionResponse from assoc %d: %v", assoc, err)
		return
	}
	var (
		subID    SubID
		fnID     uint16
		admitted []uint16
	)
	for _, ie := range resp.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			if ie.Value.RICrequestID != nil {
				subID = SubID{
					RequestorID: uint16(ie.Value.RICrequestID.RicRequestorID),
					InstanceID:  uint16(ie.Value.RICrequestID.RicInstanceID),
				}
			}
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				fnID = uint16(int64(*ie.Value.RANfunctionID))
			}
		case int64(e2apgen.IdRICactionsAdmitted):
			if ie.Value.RICactionAdmittedList != nil {
				for _, item := range *ie.Value.RICactionAdmittedList {
					if item.Value.RICactionAdmittedItem != nil {
						admitted = append(admitted, uint16(int64(item.Value.RICactionAdmittedItem.RicActionID)))
					}
				}
			}
		}
	}
	outcome := SubscriptionOutcome{ID: subID, RANFunctionID: fnID, Admitted: admitted}
	s.completeSubscription(subID, outcome, assoc, true)
	// Drive FSM SUBSCRIBE_SENT → ACTIVE.
	s.subFSM(SubKey(int64(subID.RequestorID), int64(subID.InstanceID))).
		Send(fsm.Event{Type: EvSubscriptionResponse})
}

// handleSubscriptionFailure decodes a RIC Subscription Failure and
// signals the requesting xApp.
func (s *Server) handleSubscriptionFailure(assoc sctp.AssocID, body []byte) {
	resp := &e2apgen.RICsubscriptionFailure{}
	if err := resp.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode RICsubscriptionFailure from assoc %d: %v", assoc, err)
		return
	}
	var (
		subID SubID
		fnID  uint16
	)
	for _, ie := range resp.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			if ie.Value.RICrequestID != nil {
				subID = SubID{
					RequestorID: uint16(ie.Value.RICrequestID.RicRequestorID),
					InstanceID:  uint16(ie.Value.RICrequestID.RicInstanceID),
				}
			}
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				fnID = uint16(int64(*ie.Value.RANfunctionID))
			}
		}
	}
	outcome := SubscriptionOutcome{
		ID: subID, RANFunctionID: fnID,
		Failure: "E2 Node returned RICsubscriptionFailure",
	}
	s.completeSubscription(subID, outcome, assoc, false)
	// FSM transitions SUBSCRIBE_SENT → ERROR + onSubscriptionError
	// drops the FSM.
	s.subFSM(SubKey(int64(subID.RequestorID), int64(subID.InstanceID))).
		Send(fsm.Event{Type: EvSubscriptionFailure})
}

// ───── Subscription Delete ────────────────────────────────────────

// SubscriptionDeleteOutcome surfaces the result of a Subscription
// Delete Request.
type SubscriptionDeleteOutcome struct {
	ID            SubID
	RANFunctionID uint16
	Failure       string // non-empty on Failure
}

// pendingSubDelete tracks an outstanding Subscription Delete Request.
type pendingSubDelete struct {
	assoc  sctp.AssocID
	id     SubID
	fnID   uint16
	doneCh chan SubscriptionDeleteOutcome
}

// Unsubscribe sends a RIC Subscription Delete Request to the E2 Node
// for the given (assoc, SubID). The live subscription is cleared on
// SuccessfulOutcome.
func (s *Server) Unsubscribe(assoc sctp.AssocID, id SubID) (<-chan SubscriptionDeleteOutcome, error) {
	if s.nodes.Get(assoc) == nil {
		return nil, fmt.Errorf("e2ap: unsubscribe on unknown assoc %d", assoc)
	}
	s.subs.mu.RLock()
	live, hasLive := s.subs.live[id]
	s.subs.mu.RUnlock()
	if !hasLive {
		return nil, fmt.Errorf("e2ap: no live subscription for sub=%+v", id)
	}
	enc, err := encodeSubscriptionDeleteRequest(id, live.RANFunctionID)
	if err != nil {
		return nil, err
	}
	doneCh := make(chan SubscriptionDeleteOutcome, 1)
	p := &pendingSubDelete{assoc: assoc, id: id, fnID: live.RANFunctionID, doneCh: doneCh}
	s.subs.mu.Lock()
	if s.subs.pendingDel == nil {
		s.subs.pendingDel = make(map[SubID]*pendingSubDelete)
	}
	s.subs.pendingDel[id] = p
	s.subs.mu.Unlock()
	if err := s.sendLogged(assoc, 0, enc); err != nil {
		s.subs.mu.Lock()
		delete(s.subs.pendingDel, id)
		s.subs.mu.Unlock()
		select {
		case doneCh <- SubscriptionDeleteOutcome{ID: id, RANFunctionID: live.RANFunctionID, Failure: err.Error()}:
		default:
		}
		return doneCh, err
	}
	s.log.Infof("[e2ap] subscription delete request TX queued from=RIC to=E2-node assoc=%d sub=%+v fn=%d",
		assoc, id, live.RANFunctionID)
	// Drive FSM ACTIVE → DELETE_SENT (arms T_RICSubscriptionDelete).
	s.subFSM(SubKey(int64(id.RequestorID), int64(id.InstanceID))).
		Send(fsm.Event{Type: EvSubscriptionDeleteSend})
	return doneCh, nil
}

func encodeSubscriptionDeleteRequest(id SubID, fnID uint16) ([]byte, error) {
	pdu := &e2apgen.RICsubscriptionDeleteRequest{}
	rid := &e2apgen.RICrequestID{
		RicRequestorID: int64(id.RequestorID),
		RicInstanceID:  int64(id.InstanceID),
	}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICsubscriptionDeleteRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionDeleteRequestIEsValue{
			Present:      e2apgen.RICsubscriptionDeleteRequestIEsValuePresentRICrequestID,
			RICrequestID: rid,
		},
	})
	fn := e2apgen.RANfunctionID(int64(fnID))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICsubscriptionDeleteRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionDeleteRequestIEsValue{
			Present:       e2apgen.RICsubscriptionDeleteRequestIEsValuePresentRANfunctionID,
			RANfunctionID: &fn,
		},
	})
	return EncodePDU(PresentInitiatingMessage, ProcRICSubscriptionDelete, CriticalityReject, pdu)
}

func (s *Server) handleSubscriptionDeleteResponse(assoc sctp.AssocID, body []byte) {
	resp := &e2apgen.RICsubscriptionDeleteResponse{}
	if err := resp.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode RICsubscriptionDeleteResponse from assoc %d: %v", assoc, err)
		return
	}
	var (
		subID SubID
		fnID  uint16
	)
	for _, ie := range resp.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			if ie.Value.RICrequestID != nil {
				subID = SubID{
					RequestorID: uint16(ie.Value.RICrequestID.RicRequestorID),
					InstanceID:  uint16(ie.Value.RICrequestID.RicInstanceID),
				}
			}
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				fnID = uint16(int64(*ie.Value.RANfunctionID))
			}
		}
	}
	s.completeSubscriptionDelete(subID, SubscriptionDeleteOutcome{ID: subID, RANFunctionID: fnID}, true)
	// FSM transitions DELETE_SENT → DELETED + onSubscriptionDeleted
	// tears down the per-sub FSM.
	s.subFSM(SubKey(int64(subID.RequestorID), int64(subID.InstanceID))).
		Send(fsm.Event{Type: EvSubscriptionDeleteResponse})
}

func (s *Server) handleSubscriptionDeleteFailure(assoc sctp.AssocID, body []byte) {
	resp := &e2apgen.RICsubscriptionDeleteFailure{}
	if err := resp.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode RICsubscriptionDeleteFailure from assoc %d: %v", assoc, err)
		return
	}
	var (
		subID SubID
		fnID  uint16
	)
	for _, ie := range resp.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			if ie.Value.RICrequestID != nil {
				subID = SubID{
					RequestorID: uint16(ie.Value.RICrequestID.RicRequestorID),
					InstanceID:  uint16(ie.Value.RICrequestID.RicInstanceID),
				}
			}
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				fnID = uint16(int64(*ie.Value.RANfunctionID))
			}
		}
	}
	s.completeSubscriptionDelete(subID, SubscriptionDeleteOutcome{ID: subID, RANFunctionID: fnID, Failure: "E2 Node returned RICsubscriptionDeleteFailure"}, false)
	// FSM force-transitions DELETE_SENT → DELETED on Delete Failure
	// so the RIC stops tracking the subscription either way.
	s.subFSM(SubKey(int64(subID.RequestorID), int64(subID.InstanceID))).
		Send(fsm.Event{Type: EvSubscriptionDeleteFailure})
}

func (s *Server) completeSubscriptionDelete(id SubID, outcome SubscriptionDeleteOutcome, ok bool) {
	s.subs.mu.Lock()
	pend := s.subs.pendingDel[id]
	delete(s.subs.pendingDel, id)
	if ok {
		delete(s.subs.live, id)
	}
	s.subs.mu.Unlock()
	if pend == nil {
		s.log.Warnf("[e2ap] unsolicited subscription-delete outcome sub=%+v", id)
		return
	}
	select {
	case pend.doneCh <- outcome:
	default:
	}
}

func (s *Server) completeSubscription(id SubID, outcome SubscriptionOutcome, assoc sctp.AssocID, ok bool) {
	s.subs.mu.Lock()
	pend, ok2 := s.subs.pending[id]
	delete(s.subs.pending, id)
	if ok && ok2 {
		s.subs.live[id] = pend.req
	}
	s.subs.mu.Unlock()
	if !ok2 {
		s.log.Warnf("[e2ap] unsolicited subscription outcome assoc=%d sub=%+v", assoc, id)
		return
	}
	select {
	case pend.doneCh <- outcome:
	default:
	}
}
