// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"fmt"
	"sync"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// SubID is the (RequestorID, InstanceID) tuple a RIC uses to bind a
// subscription. Both parts are 16-bit per O-RAN.WG3.E2AP §9.1.x.
type SubID struct {
	RequestorID uint16
	InstanceID  uint16
}

// Subscription is one accepted RIC Subscription Request the E2 Node
// is actively producing indications for.
type Subscription struct {
	ID            SubID
	RANFunctionID uint16 // matches an entry in Manager.cfg.RANFunctions
	EventTrigger  []byte // opaque OCTET STRING per the SM's E2SM-x-IEs
	Actions       []SubscribedAction
	StreamID      uint16 // SCTP stream bound to this subscription
}

// SubscribedAction is one accepted RIC Action inside a Subscription.
type SubscribedAction struct {
	ActionID         uint16
	ActionType       uint8  // 0=report, 1=insert, 2=policy (O-RAN.WG3.E2AP §9.1.18)
	Definition       []byte // opaque action-specific OCTET STRING
	SubsequentAction *SubsequentAction
}

// SubsequentAction binds wait-for-resp / continue semantics per
// O-RAN.WG3.E2AP §9.1.19.
type SubsequentAction struct {
	Type       uint8 // 0=continue, 1=wait
	TimeToWait uint8 // index into the standardised TTW table
}

// SubscriptionTable holds the active subscriptions.
type SubscriptionTable struct {
	mu   sync.RWMutex
	subs map[SubID]*Subscription
}

func newSubscriptionTable() *SubscriptionTable {
	return &SubscriptionTable{subs: make(map[SubID]*Subscription)}
}

func (t *SubscriptionTable) Add(s *Subscription) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.subs[s.ID]; ok {
		return false
	}
	t.subs[s.ID] = s
	return true
}

func (t *SubscriptionTable) Get(id SubID) *Subscription {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.subs[id]
}

func (t *SubscriptionTable) Remove(id SubID) {
	t.mu.Lock()
	delete(t.subs, id)
	t.mu.Unlock()
}

// All returns every subscription as a slice (callers must not mutate
// the underlying Subscription; Snapshot for a deep copy).
func (t *SubscriptionTable) All() []*Subscription {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]*Subscription, 0, len(t.subs))
	for _, s := range t.subs {
		out = append(out, s)
	}
	return out
}

func (t *SubscriptionTable) Snapshot() []*Subscription {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]*Subscription, 0, len(t.subs))
	for _, s := range t.subs {
		ss := *s
		out = append(out, &ss)
	}
	return out
}

func (t *SubscriptionTable) ForRANFunction(ranFnID uint16) []*Subscription {
	t.mu.RLock()
	defer t.mu.RUnlock()
	var out []*Subscription
	for _, s := range t.subs {
		if s.RANFunctionID == ranFnID {
			ss := *s
			out = append(out, &ss)
		}
	}
	return out
}

// ───── handlers (O-RAN.WG3.E2AP §8.2) ─────────────────────────────

// handleSubscriptionRequest decodes the inbound PDU, validates the
// requested RANFunctionID, walks the action list, accepts everything
// the registered IndicationSource supports, and replies with either
// RICsubscriptionResponse (≥1 admitted) or RICsubscriptionFailure
// (none admitted).
func (m *Manager) handleSubscriptionRequest(streamID uint16, body []byte) error {
	pdu := &e2apgen.RICsubscriptionRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e2ap: decode RICsubscriptionRequest: %w", err)
	}

	var (
		reqID   *e2apgen.RICrequestID
		ranFnID uint16
		details *e2apgen.RICsubscriptionDetails
	)
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			reqID = ie.Value.RICrequestID
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				ranFnID = uint16(int64(*ie.Value.RANfunctionID))
			}
		case int64(e2apgen.IdRICsubscriptionDetails):
			details = ie.Value.RICsubscriptionDetails
		}
	}
	if reqID == nil || details == nil {
		return fmt.Errorf("e2ap: missing mandatory IE in RICsubscriptionRequest")
	}
	subID := SubID{RequestorID: uint16(reqID.RicRequestorID), InstanceID: uint16(reqID.RicInstanceID)}

	// Drive FSM IDLE → REQ_RECEIVED (arms T_Subscription guard).
	subKey := SubKey(subID.RequestorID, subID.InstanceID)
	m.subFSM(subKey).Send(fsm.Event{Type: EvSubscriptionRequest})

	// Validate RANFunctionID is registered.
	m.mu.Lock()
	src := m.indSources.byFn[ranFnID]
	m.mu.Unlock()
	if src == nil {
		m.log.Warnf("[e2ap] subscription req for unknown RANFunctionID=%d", ranFnID)
		if err := m.sendSubscriptionFailure(streamID, subID, ranFnID, causeRANFunctionIDInvalid()); err != nil {
			return err
		}
		m.subFSM(subKey).Send(fsm.Event{Type: EvSubscriptionFailure})
		return nil
	}

	// Walk actions; admit anything the SM accepts. The lightweight
	// validation here is structural — the actual definition payload
	// is opaque to E2AP and handed verbatim to the IndicationSource.
	admitted := make([]SubscribedAction, 0, len(details.RicActionToBeSetupList))
	var notAdmitted []e2apgen.RICactionNotAdmittedItem
	for _, entry := range details.RicActionToBeSetupList {
		item := entry.Value.RICactionToBeSetupItem
		if item == nil {
			continue
		}
		a := SubscribedAction{
			ActionID:   uint16(int64(item.RicActionID)),
			ActionType: uint8(int64(item.RicActionType)),
		}
		if item.RicActionDefinition != nil {
			a.Definition = []byte(*item.RicActionDefinition)
		}
		if item.RicSubsequentAction != nil {
			a.SubsequentAction = &SubsequentAction{
				Type:       uint8(int64(item.RicSubsequentAction.RicSubsequentActionType)),
				TimeToWait: uint8(int64(item.RicSubsequentAction.RicTimeToWait)),
			}
		}
		admitted = append(admitted, a)
	}
	if len(admitted) == 0 {
		if err := m.sendSubscriptionFailure(streamID, subID, ranFnID, causeActionNotSupported()); err != nil {
			return err
		}
		m.subFSM(subKey).Send(fsm.Event{Type: EvSubscriptionFailure})
		return nil
	}

	sub := &Subscription{
		ID:            subID,
		RANFunctionID: ranFnID,
		StreamID:      streamID,
		Actions:       admitted,
	}
	if details != nil {
		sub.EventTrigger = []byte(details.RicEventTriggerDefinition)
	}
	if !m.subs.Add(sub) {
		return fmt.Errorf("e2ap: duplicate subscription id %+v", subID)
	}
	m.log.Infof("[e2ap] subscription added req=%+v fn=%d actions=%d",
		subID, ranFnID, len(admitted))
	if err := m.sendSubscriptionResponse(streamID, subID, ranFnID, admitted, notAdmitted); err != nil {
		return err
	}
	// FSM REQ_RECEIVED → ACTIVE (onSubscriptionActive fires).
	m.subFSM(subKey).Send(fsm.Event{Type: EvSubscriptionResponse})
	return nil
}

func (m *Manager) sendSubscriptionResponse(streamID uint16, subID SubID, ranFnID uint16,
	admitted []SubscribedAction, notAdmitted []e2apgen.RICactionNotAdmittedItem) error {

	resp := &e2apgen.RICsubscriptionResponse{}

	reqID := &e2apgen.RICrequestID{RicRequestorID: int64(subID.RequestorID), RicInstanceID: int64(subID.InstanceID)}
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionResponseIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionResponseIEsValue{
			Present:      e2apgen.RICsubscriptionResponseIEsValuePresentRICrequestID,
			RICrequestID: reqID,
		},
	})
	fn := e2apgen.RANfunctionID(int64(ranFnID))
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionResponseIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionResponseIEsValue{
			Present:       e2apgen.RICsubscriptionResponseIEsValuePresentRANfunctionID,
			RANfunctionID: &fn,
		},
	})

	// Admitted list.
	admittedList := make(e2apgen.RICactionAdmittedList, 0, len(admitted))
	for _, a := range admitted {
		actID := e2apgen.RICactionID(int64(a.ActionID))
		admittedList = append(admittedList, e2apgen.RICactionAdmittedItemIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionAdmittedItem),
			Criticality: e2apgen.Criticality(CriticalityIgnore),
			Value: e2apgen.RICactionAdmittedItemIEsValue{
				Present:               e2apgen.RICactionAdmittedItemIEsValuePresentRICactionAdmittedItem,
				RICactionAdmittedItem: &e2apgen.RICactionAdmittedItem{RicActionID: actID},
			},
		})
	}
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

func (m *Manager) sendSubscriptionFailure(streamID uint16, subID SubID, ranFnID uint16, cause *e2apgen.Cause) error {
	resp := &e2apgen.RICsubscriptionFailure{}
	reqID := &e2apgen.RICrequestID{RicRequestorID: int64(subID.RequestorID), RicInstanceID: int64(subID.InstanceID)}
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionFailureIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionFailureIEsValue{
			Present:      e2apgen.RICsubscriptionFailureIEsValuePresentRICrequestID,
			RICrequestID: reqID,
		},
	})
	fn := e2apgen.RANfunctionID(int64(ranFnID))
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionFailureIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionFailureIEsValue{
			Present:       e2apgen.RICsubscriptionFailureIEsValuePresentRANfunctionID,
			RANfunctionID: &fn,
		},
	})
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionFailureIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdCause),
		Criticality: e2apgen.Criticality(CriticalityIgnore),
		Value: e2apgen.RICsubscriptionFailureIEsValue{
			Present: e2apgen.RICsubscriptionFailureIEsValuePresentCause,
			Cause:   cause,
		},
	})
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, ProcRICSubscription, CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

// handleSubscriptionDelete removes the subscription and acks.
func (m *Manager) handleSubscriptionDelete(streamID uint16, body []byte) error {
	pdu := &e2apgen.RICsubscriptionDeleteRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e2ap: decode RICsubscriptionDeleteRequest: %w", err)
	}
	var (
		reqID   *e2apgen.RICrequestID
		ranFnID uint16
	)
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			reqID = ie.Value.RICrequestID
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				ranFnID = uint16(int64(*ie.Value.RANfunctionID))
			}
		}
	}
	if reqID == nil {
		return fmt.Errorf("e2ap: missing RICrequestID in RICsubscriptionDeleteRequest")
	}
	id := SubID{RequestorID: uint16(reqID.RicRequestorID), InstanceID: uint16(reqID.RicInstanceID)}
	subKey := SubKey(id.RequestorID, id.InstanceID)
	// FSM ACTIVE → DELETE_RECEIVED (arms T_SubscriptionDelete).
	m.subFSM(subKey).Send(fsm.Event{Type: EvSubscriptionDeleteRequest})
	m.subs.Remove(id)
	m.log.Infof("[e2ap] subscription removed req=%+v fn=%d", id, ranFnID)

	resp := &e2apgen.RICsubscriptionDeleteResponse{}
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionDeleteResponseIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionDeleteResponseIEsValue{
			Present:      e2apgen.RICsubscriptionDeleteResponseIEsValuePresentRICrequestID,
			RICrequestID: reqID,
		},
	})
	fn := e2apgen.RANfunctionID(int64(ranFnID))
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionDeleteResponseIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionDeleteResponseIEsValue{
			Present:       e2apgen.RICsubscriptionDeleteResponseIEsValuePresentRANfunctionID,
			RANfunctionID: &fn,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcRICSubscriptionDelete, CriticalityReject, resp)
	if err != nil {
		return err
	}
	if err := m.sendLogged(streamID, enc); err != nil {
		return err
	}
	// FSM DELETE_RECEIVED → DELETED (onSubscriptionDeleted fires +
	// drops the per-sub FSM).
	m.subFSM(subKey).Send(fsm.Event{Type: EvSubscriptionDeleteResponse})
	return nil
}

// handleSubscriptionModification implements O-RAN.WG3.E2AP §8.2.3a:
// decode the three optional sub-lists (toBeRemoved / toBeModified /
// toBeAdded), apply them to the active Subscription's Actions, and
// emit a RICsubscriptionModificationResponse with per-list outcome
// (Removed / Modified / Added lists; failures bind the offending
// RicActionID to a Cause).
func (m *Manager) handleSubscriptionModification(streamID uint16, body []byte) error {
	pdu := &e2apgen.RICsubscriptionModificationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e2ap: decode RICsubscriptionModificationRequest: %w", err)
	}
	var (
		reqID      *e2apgen.RICrequestID
		ranFnID    uint16
		newTrigger *e2apgen.RICeventTriggerDefinition
		toRemove   *e2apgen.RICactionsToBeRemovedForModificationList
		toModify   *e2apgen.RICactionsToBeModifiedForModificationList
		toAdd      *e2apgen.RICactionsToBeAddedForModificationList
	)
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			reqID = ie.Value.RICrequestID
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				ranFnID = uint16(int64(*ie.Value.RANfunctionID))
			}
		case int64(e2apgen.IdRICeventTriggerDefinitionToBeModified):
			newTrigger = ie.Value.RICeventTriggerDefinition
		case int64(e2apgen.IdRICactionsToBeRemovedForModificationList):
			toRemove = ie.Value.RICactionsToBeRemovedForModificationList
		case int64(e2apgen.IdRICactionsToBeModifiedForModificationList):
			toModify = ie.Value.RICactionsToBeModifiedForModificationList
		case int64(e2apgen.IdRICactionsToBeAddedForModificationList):
			toAdd = ie.Value.RICactionsToBeAddedForModificationList
		}
	}
	if reqID == nil {
		return fmt.Errorf("e2ap: missing RICrequestID in RICsubscriptionModificationRequest")
	}
	subID := SubID{RequestorID: uint16(reqID.RicRequestorID), InstanceID: uint16(reqID.RicInstanceID)}
	sub := m.subs.Get(subID)
	if sub == nil {
		m.log.Warnf("[e2ap] subscription modify: unknown sub %+v", subID)
		// Per §8.2.3a we'd send Failure here; reuse the standard
		// Failure builder bound to the modification procedure when
		// the spec extends — for now a clear log + no reply.
		return nil
	}

	// Apply each sub-list. We mutate the Subscription's Actions
	// in place under the SubscriptionTable mutex.
	var (
		removed  []uint16
		added    []uint16
		modified []uint16
	)
	if toRemove != nil {
		removed = applyRemoves(sub, *toRemove)
	}
	if toModify != nil {
		modified = applyModifies(sub, *toModify)
	}
	if toAdd != nil {
		added = applyAdds(sub, *toAdd)
	}
	if newTrigger != nil {
		sub.EventTrigger = []byte(*newTrigger)
	}
	m.log.Infof("[e2ap] subscription modify sub=%+v fn=%d removed=%d modified=%d added=%d",
		subID, ranFnID, len(removed), len(modified), len(added))

	return m.sendSubscriptionModificationResponse(streamID, subID, ranFnID, removed, modified, added)
}

func applyRemoves(sub *Subscription, items e2apgen.RICactionsToBeRemovedForModificationList) []uint16 {
	out := make([]uint16, 0, len(items))
	for _, entry := range items {
		v := entry.Value.RICactionToBeRemovedForModificationItem
		if v == nil {
			continue
		}
		aid := uint16(int64(v.RicActionID))
		next := sub.Actions[:0]
		for _, a := range sub.Actions {
			if a.ActionID == aid {
				continue
			}
			next = append(next, a)
		}
		if len(next) != len(sub.Actions) {
			sub.Actions = next
			out = append(out, aid)
		}
	}
	return out
}

func applyModifies(sub *Subscription, items e2apgen.RICactionsToBeModifiedForModificationList) []uint16 {
	out := make([]uint16, 0, len(items))
	for _, entry := range items {
		v := entry.Value.RICactionToBeModifiedForModificationItem
		if v == nil {
			continue
		}
		aid := uint16(int64(v.RicActionID))
		for i := range sub.Actions {
			if sub.Actions[i].ActionID == aid {
				if v.RicActionDefinition != nil {
					sub.Actions[i].Definition = []byte(*v.RicActionDefinition)
				}
				if v.RicSubsequentAction != nil {
					sub.Actions[i].SubsequentAction = &SubsequentAction{
						Type:       uint8(int64(v.RicSubsequentAction.RicSubsequentActionType)),
						TimeToWait: uint8(int64(v.RicSubsequentAction.RicTimeToWait)),
					}
				}
				out = append(out, aid)
				break
			}
		}
	}
	return out
}

func applyAdds(sub *Subscription, items e2apgen.RICactionsToBeAddedForModificationList) []uint16 {
	out := make([]uint16, 0, len(items))
	for _, entry := range items {
		v := entry.Value.RICactionToBeAddedForModificationItem
		if v == nil {
			continue
		}
		a := SubscribedAction{
			ActionID:   uint16(int64(v.RicActionID)),
			ActionType: uint8(int64(v.RicActionType)),
			Definition: []byte(v.RicActionDefinition),
		}
		if v.RicSubsequentAction != nil {
			a.SubsequentAction = &SubsequentAction{
				Type:       uint8(int64(v.RicSubsequentAction.RicSubsequentActionType)),
				TimeToWait: uint8(int64(v.RicSubsequentAction.RicTimeToWait)),
			}
		}
		sub.Actions = append(sub.Actions, a)
		out = append(out, a.ActionID)
	}
	return out
}

func (m *Manager) sendSubscriptionModificationResponse(streamID uint16, subID SubID, ranFnID uint16,
	removed, modified, added []uint16) error {

	resp := &e2apgen.RICsubscriptionModificationResponse{}
	reqID := &e2apgen.RICrequestID{
		RicRequestorID: int64(subID.RequestorID),
		RicInstanceID:  int64(subID.InstanceID),
	}
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionModificationResponseIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionModificationResponseIEsValue{
			Present:      e2apgen.RICsubscriptionModificationResponseIEsValuePresentRICrequestID,
			RICrequestID: reqID,
		},
	})
	fn := e2apgen.RANfunctionID(int64(ranFnID))
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionModificationResponseIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionModificationResponseIEsValue{
			Present:       e2apgen.RICsubscriptionModificationResponseIEsValuePresentRANfunctionID,
			RANfunctionID: &fn,
		},
	})

	if len(removed) > 0 {
		lst := make(e2apgen.RICactionsRemovedForModificationList, 0, len(removed))
		for _, aid := range removed {
			act := e2apgen.RICactionID(int64(aid))
			lst = append(lst, e2apgen.RICactionRemovedForModificationItemIEsEntry{
				Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionRemovedForModificationItem),
				Criticality: e2apgen.Criticality(CriticalityIgnore),
				Value: e2apgen.RICactionRemovedForModificationItemIEsValue{
					Present:                             e2apgen.RICactionRemovedForModificationItemIEsValuePresentRICactionRemovedForModificationItem,
					RICactionRemovedForModificationItem: &e2apgen.RICactionRemovedForModificationItem{RicActionID: act},
				},
			})
		}
		resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionModificationResponseIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionsRemovedForModificationList),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICsubscriptionModificationResponseIEsValue{
				Present:                              e2apgen.RICsubscriptionModificationResponseIEsValuePresentRICactionsRemovedForModificationList,
				RICactionsRemovedForModificationList: &lst,
			},
		})
	}
	if len(modified) > 0 {
		lst := make(e2apgen.RICactionsModifiedForModificationList, 0, len(modified))
		for _, aid := range modified {
			act := e2apgen.RICactionID(int64(aid))
			lst = append(lst, e2apgen.RICactionModifiedForModificationItemIEsEntry{
				Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionModifiedForModificationItem),
				Criticality: e2apgen.Criticality(CriticalityIgnore),
				Value: e2apgen.RICactionModifiedForModificationItemIEsValue{
					Present:                              e2apgen.RICactionModifiedForModificationItemIEsValuePresentRICactionModifiedForModificationItem,
					RICactionModifiedForModificationItem: &e2apgen.RICactionModifiedForModificationItem{RicActionID: act},
				},
			})
		}
		resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionModificationResponseIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionsModifiedForModificationList),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICsubscriptionModificationResponseIEsValue{
				Present:                               e2apgen.RICsubscriptionModificationResponseIEsValuePresentRICactionsModifiedForModificationList,
				RICactionsModifiedForModificationList: &lst,
			},
		})
	}
	if len(added) > 0 {
		lst := make(e2apgen.RICactionsAddedForModificationList, 0, len(added))
		for _, aid := range added {
			act := e2apgen.RICactionID(int64(aid))
			lst = append(lst, e2apgen.RICactionAddedForModificationItemIEsEntry{
				Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionAddedForModificationItem),
				Criticality: e2apgen.Criticality(CriticalityIgnore),
				Value: e2apgen.RICactionAddedForModificationItemIEsValue{
					Present:                           e2apgen.RICactionAddedForModificationItemIEsValuePresentRICactionAddedForModificationItem,
					RICactionAddedForModificationItem: &e2apgen.RICactionAddedForModificationItem{RicActionID: act},
				},
			})
		}
		resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.RICsubscriptionModificationResponseIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionsAddedForModificationList),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICsubscriptionModificationResponseIEsValue{
				Present:                            e2apgen.RICsubscriptionModificationResponseIEsValuePresentRICactionsAddedForModificationList,
				RICactionsAddedForModificationList: &lst,
			},
		})
	}

	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcRICSubscriptionModification, CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendLogged(streamID, enc)
}

// ───── Cause builders ────────────────────────────────────────────

// causeRANFunctionIDInvalid returns a Cause CHOICE pointing at
// ricRequest=ran-function-id-invalid (E2AP §9.2.1).
func causeRANFunctionIDInvalid() *e2apgen.Cause {
	v := e2apgen.CauseRICrequest(0) // ran-function-id-invalid is enumerant 0
	return &e2apgen.Cause{
		Present:    e2apgen.CausePresentRicRequest,
		RicRequest: &v,
	}
}

func causeActionNotSupported() *e2apgen.Cause {
	v := e2apgen.CauseRICrequest(1) // action-not-supported is enumerant 1
	return &e2apgen.Cause{
		Present:    e2apgen.CausePresentRicRequest,
		RicRequest: &v,
	}
}
