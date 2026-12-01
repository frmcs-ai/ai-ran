// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"fmt"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// ───── E2 Reset ───────────────────────────────────────────────────

// handleResetRequest emits Reset Response after sweeping all pending
// subscriptions / controls bound to the resetting association.
func (s *Server) handleResetRequest(assoc sctp.AssocID, streamID uint16, body []byte) {
	req := &e2apgen.ResetRequest{}
	if err := req.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode ResetRequest: %v", err)
		return
	}
	var txID int64
	for _, ie := range req.ProtocolIEs {
		if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	s.log.Infof("[e2ap] Reset Request assoc=%d txID=%d", assoc, txID)
	// Sweep any pending state bound to this assoc.
	s.subs.dropAssoc(assoc)
	s.controls.dropAssoc(assoc)

	resp := &e2apgen.ResetResponse{}
	tx := e2apgen.TransactionID(txID)
	resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.ResetResponseIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.ResetResponseIEsValue{
			Present:       e2apgen.ResetResponseIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcReset, CriticalityReject, resp)
	if err != nil {
		s.log.Warnf("[e2ap] encode Reset Response: %v", err)
		return
	}
	if err := s.sendLogged(assoc, streamID, enc); err != nil {
		s.log.Warnf("[e2ap] send Reset Response: %v", err)
	}
}

// ───── RIC Service Update ─────────────────────────────────────────

// handleRICServiceUpdate refreshes the NodeTable's RAN function list
// with the added/modified/removed entries from the E2 Node and emits
// the Acknowledge.
func (s *Server) handleRICServiceUpdate(assoc sctp.AssocID, streamID uint16, body []byte) {
	pdu := &e2apgen.RICserviceUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode RICserviceUpdate: %v", err)
		return
	}
	var (
		txID       int64
		addedIDs   []uint16
		removedIDs []uint16
	)
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdTransactionID):
			if ie.Value.TransactionID != nil {
				txID = int64(*ie.Value.TransactionID)
			}
		case int64(e2apgen.IdRANfunctionsAdded), int64(e2apgen.IdRANfunctionsModified):
			if ie.Value.RANfunctionsList != nil {
				for _, fn := range *ie.Value.RANfunctionsList {
					if fn.Value.RANfunctionItem != nil {
						addedIDs = append(addedIDs, uint16(int64(fn.Value.RANfunctionItem.RanFunctionID)))
					}
				}
			}
		case int64(e2apgen.IdRANfunctionsDeleted):
			if ie.Value.RANfunctionsIDList != nil {
				for _, fn := range *ie.Value.RANfunctionsIDList {
					if fn.Value.RANfunctionIDItem != nil {
						removedIDs = append(removedIDs, uint16(int64(fn.Value.RANfunctionIDItem.RanFunctionID)))
					}
				}
			}
		}
	}
	// Update node's accepted-functions list.
	s.nodes.UpdateFunctions(assoc, addedIDs, removedIDs)
	s.log.Infof("[e2ap] RICServiceUpdate assoc=%d txID=%d added=%v removed=%v",
		assoc, txID, addedIDs, removedIDs)

	// Acknowledge — echo the accepted-functions list back.
	ack := &e2apgen.RICserviceUpdateAcknowledge{}
	tx := e2apgen.TransactionID(txID)
	ack.ProtocolIEs = append(ack.ProtocolIEs, e2apgen.RICserviceUpdateAcknowledgeIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICserviceUpdateAcknowledgeIEsValue{
			Present:       e2apgen.RICserviceUpdateAcknowledgeIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcRICServiceUpdate, CriticalityReject, ack)
	if err != nil {
		s.log.Warnf("[e2ap] encode RICserviceUpdateAcknowledge: %v", err)
		return
	}
	if err := s.sendLogged(assoc, streamID, enc); err != nil {
		s.log.Warnf("[e2ap] send RICserviceUpdateAcknowledge: %v", err)
	}
}

// ───── RIC Subscription Modification ─────────────────────────────

// SubscriptionModification — caller-friendly description of the
// action mutations to apply.
type SubscriptionModification struct {
	Add    []SubscriptionAction      // brand-new actions
	Modify []SubscriptionActionPatch // existing actions with new definition/order
	Remove []uint16                  // action IDs to delete
}

// SubscriptionActionPatch is a partial action update.
type SubscriptionActionPatch struct {
	ActionID       uint16
	NewDefinition  []byte // optional
	ExecutionOrder uint8  // optional
}

// SubscriptionModificationOutcome surfaces what the E2 Node decided.
type SubscriptionModificationOutcome struct {
	ID               SubID
	RANFunctionID    uint16
	AddedConfirmed   []uint16
	RemovedConfirmed []uint16
	Failure          string
}

// pendingMod tracks an outstanding Modification Request.
type pendingMod struct {
	id     SubID
	fnID   uint16
	doneCh chan SubscriptionModificationOutcome
}

// ModifySubscriptionWith is the typed front for SubscriptionModification.
// Returns an outcome channel.
func (s *Server) ModifySubscriptionWith(assoc sctp.AssocID, id SubID, m SubscriptionModification) (<-chan SubscriptionModificationOutcome, error) {
	s.subs.mu.RLock()
	live, hasLive := s.subs.live[id]
	s.subs.mu.RUnlock()
	if !hasLive {
		return nil, fmt.Errorf("e2ap: no live subscription for sub=%+v", id)
	}
	extra, err := buildModificationIEs(m)
	if err != nil {
		return nil, err
	}
	if err := s.ModifySubscription(assoc, id, extra); err != nil {
		return nil, err
	}
	doneCh := make(chan SubscriptionModificationOutcome, 1)
	p := &pendingMod{id: id, fnID: live.RANFunctionID, doneCh: doneCh}
	s.subs.mu.Lock()
	if s.subs.pendingMods == nil {
		s.subs.pendingMods = make(map[SubID]*pendingMod)
	}
	s.subs.pendingMods[id] = p
	s.subs.mu.Unlock()
	return doneCh, nil
}

func buildModificationIEs(m SubscriptionModification) ([]e2apgen.RICsubscriptionModificationRequestIEsEntry, error) {
	var out []e2apgen.RICsubscriptionModificationRequestIEsEntry
	if len(m.Add) > 0 {
		list := make(e2apgen.RICactionsToBeAddedForModificationList, 0, len(m.Add))
		for _, a := range m.Add {
			if a.ExecutionOrder == nil {
				return nil, fmt.Errorf("e2ap: modification add action %d requires explicit execution order", a.ActionID)
			}
			item := &e2apgen.RICactionToBeAddedForModificationItem{
				RicActionID:             e2apgen.RICactionID(int64(a.ActionID)),
				RicActionType:           e2apgen.RICactionType(int64(a.ActionType)),
				RicActionDefinition:     e2apgen.RICactionDefinition(a.Definition),
				RicActionExecutionOrder: e2apgen.RICactionExecutionOrder(*a.ExecutionOrder),
			}
			list = append(list, e2apgen.RICactionToBeAddedForModificationItemIEsEntry{
				Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionToBeAddedForModificationItem),
				Criticality: e2apgen.Criticality(CriticalityReject),
				Value: e2apgen.RICactionToBeAddedForModificationItemIEsValue{
					Present:                               e2apgen.RICactionToBeAddedForModificationItemIEsValuePresentRICactionToBeAddedForModificationItem,
					RICactionToBeAddedForModificationItem: item,
				},
			})
		}
		out = append(out, e2apgen.RICsubscriptionModificationRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionsToBeAddedForModificationList),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICsubscriptionModificationRequestIEsValue{
				Present:                                e2apgen.RICsubscriptionModificationRequestIEsValuePresentRICactionsToBeAddedForModificationList,
				RICactionsToBeAddedForModificationList: &list,
			},
		})
	}
	if len(m.Modify) > 0 {
		list := make(e2apgen.RICactionsToBeModifiedForModificationList, 0, len(m.Modify))
		for _, p := range m.Modify {
			item := &e2apgen.RICactionToBeModifiedForModificationItem{
				RicActionID: e2apgen.RICactionID(int64(p.ActionID)),
			}
			if len(p.NewDefinition) > 0 {
				d := e2apgen.RICactionDefinition(p.NewDefinition)
				item.RicActionDefinition = &d
			}
			if p.ExecutionOrder > 0 {
				eo := e2apgen.RICactionExecutionOrder(int64(p.ExecutionOrder))
				item.RicActionExecutionOrder = &eo
			}
			list = append(list, e2apgen.RICactionToBeModifiedForModificationItemIEsEntry{
				Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionToBeModifiedForModificationItem),
				Criticality: e2apgen.Criticality(CriticalityReject),
				Value: e2apgen.RICactionToBeModifiedForModificationItemIEsValue{
					Present:                                  e2apgen.RICactionToBeModifiedForModificationItemIEsValuePresentRICactionToBeModifiedForModificationItem,
					RICactionToBeModifiedForModificationItem: item,
				},
			})
		}
		out = append(out, e2apgen.RICsubscriptionModificationRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionsToBeModifiedForModificationList),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICsubscriptionModificationRequestIEsValue{
				Present: e2apgen.RICsubscriptionModificationRequestIEsValuePresentRICactionsToBeModifiedForModificationList,
				RICactionsToBeModifiedForModificationList: &list,
			},
		})
	}
	if len(m.Remove) > 0 {
		list := make(e2apgen.RICactionsToBeRemovedForModificationList, 0, len(m.Remove))
		for _, id := range m.Remove {
			item := &e2apgen.RICactionToBeRemovedForModificationItem{
				RicActionID: e2apgen.RICactionID(int64(id)),
			}
			list = append(list, e2apgen.RICactionToBeRemovedForModificationItemIEsEntry{
				Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionToBeRemovedForModificationItem),
				Criticality: e2apgen.Criticality(CriticalityReject),
				Value: e2apgen.RICactionToBeRemovedForModificationItemIEsValue{
					Present:                                 e2apgen.RICactionToBeRemovedForModificationItemIEsValuePresentRICactionToBeRemovedForModificationItem,
					RICactionToBeRemovedForModificationItem: item,
				},
			})
		}
		out = append(out, e2apgen.RICsubscriptionModificationRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionsToBeRemovedForModificationList),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICsubscriptionModificationRequestIEsValue{
				Present:                                  e2apgen.RICsubscriptionModificationRequestIEsValuePresentRICactionsToBeRemovedForModificationList,
				RICactionsToBeRemovedForModificationList: &list,
			},
		})
	}
	return out, nil
}

// ModifySubscription originates a RIC Subscription Modification
// Request for an existing subscription. Action add/remove/modify
// lists are passed through opaque; callers build them from a
// per-SM helper.
func (s *Server) ModifySubscription(assoc sctp.AssocID, id SubID, extra []e2apgen.RICsubscriptionModificationRequestIEsEntry) error {
	s.subs.mu.RLock()
	live, hasLive := s.subs.live[id]
	s.subs.mu.RUnlock()
	if !hasLive {
		return fmt.Errorf("e2ap: no live subscription for sub=%+v", id)
	}
	pdu := &e2apgen.RICsubscriptionModificationRequest{}
	rid := &e2apgen.RICrequestID{
		RicRequestorID: int64(id.RequestorID),
		RicInstanceID:  int64(id.InstanceID),
	}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICsubscriptionModificationRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionModificationRequestIEsValue{
			Present:      e2apgen.RICsubscriptionModificationRequestIEsValuePresentRICrequestID,
			RICrequestID: rid,
		},
	})
	fn := e2apgen.RANfunctionID(int64(live.RANFunctionID))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICsubscriptionModificationRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICsubscriptionModificationRequestIEsValue{
			Present:       e2apgen.RICsubscriptionModificationRequestIEsValuePresentRANfunctionID,
			RANfunctionID: &fn,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, extra...)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcRICSubscriptionModification, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	if err := s.sendLogged(assoc, 0, enc); err != nil {
		return err
	}
	s.subFSM(SubKey(int64(id.RequestorID), int64(id.InstanceID))).
		Send(fsm.Event{Type: EvSubscriptionModRequest})
	return nil
}

// handleSubscriptionModificationResponse decodes the Response and
// signals the pendingMod outcome channel.
func (s *Server) handleSubscriptionModificationResponse(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.RICsubscriptionModificationResponse{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode RICsubscriptionModificationResponse: %v", err)
		return
	}
	var (
		subID SubID
		fnID  uint16
	)
	for _, ie := range pdu.ProtocolIEs {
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
	s.log.Infof("[e2ap] RICsubscriptionModificationResponse from assoc %d sub=%+v", assoc, subID)
	// This implementation treats modification as a point-in-time observation;
	// it does not alter subscription state.
	s.subFSM(SubKey(int64(subID.RequestorID), int64(subID.InstanceID))).
		Send(fsm.Event{Type: EvSubscriptionModResponse})
	s.subs.mu.Lock()
	p := s.subs.pendingMods[subID]
	delete(s.subs.pendingMods, subID)
	s.subs.mu.Unlock()
	if p == nil {
		return
	}
	select {
	case p.doneCh <- SubscriptionModificationOutcome{ID: subID, RANFunctionID: fnID}:
	default:
	}
}

func (s *Server) handleSubscriptionModificationFailure(assoc sctp.AssocID, body []byte) {
	pdu := &e2apgen.RICsubscriptionModificationFailure{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode RICsubscriptionModificationFailure: %v", err)
		return
	}
	var subID SubID
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(e2apgen.IdRICrequestID) && ie.Value.RICrequestID != nil {
			subID = SubID{
				RequestorID: uint16(ie.Value.RICrequestID.RicRequestorID),
				InstanceID:  uint16(ie.Value.RICrequestID.RicInstanceID),
			}
		}
	}
	s.subFSM(SubKey(int64(subID.RequestorID), int64(subID.InstanceID))).
		Send(fsm.Event{Type: EvSubscriptionModFailure})
	s.subs.mu.Lock()
	p := s.subs.pendingMods[subID]
	delete(s.subs.pendingMods, subID)
	s.subs.mu.Unlock()
	if p != nil {
		select {
		case p.doneCh <- SubscriptionModificationOutcome{ID: subID, Failure: "E2 Node returned RICsubscriptionModificationFailure"}:
		default:
		}
	}
	s.log.Warnf("[e2ap] RICsubscriptionModificationFailure from assoc %d", assoc)
}

// ───── E2 Node Configuration Update ───────────────────────────────

func (s *Server) handleE2NodeConfigurationUpdate(assoc sctp.AssocID, streamID uint16, body []byte) {
	pdu := &e2apgen.E2nodeConfigurationUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode E2nodeConfigurationUpdate: %v", err)
		return
	}
	var txID int64
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	s.log.Infof("[e2ap] E2nodeConfigurationUpdate assoc=%d txID=%d", assoc, txID)

	ack := &e2apgen.E2nodeConfigurationUpdateAcknowledge{}
	tx := e2apgen.TransactionID(txID)
	ack.ProtocolIEs = append(ack.ProtocolIEs, e2apgen.E2nodeConfigurationUpdateAcknowledgeIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.E2nodeConfigurationUpdateAcknowledgeIEsValue{
			Present:       e2apgen.E2nodeConfigurationUpdateAcknowledgeIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcE2NodeConfigurationUpdate, CriticalityReject, ack)
	if err != nil {
		s.log.Warnf("[e2ap] encode E2nodeConfigurationUpdateAcknowledge: %v", err)
		return
	}
	if err := s.sendLogged(assoc, streamID, enc); err != nil {
		s.log.Warnf("[e2ap] send E2nodeConfigurationUpdateAcknowledge: %v", err)
	}
}
