// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"fmt"
	"sync/atomic"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// Indication is the parsed Indication payload a service-model
// produces. The Manager wraps it into the RIC Indication PDU.
type Indication struct {
	RequestorID   uint16 // RICrequestID from the matching subscription
	InstanceID    uint16
	RANFunctionID uint16
	ActionID      uint16
	IndicationSN  uint32 // optional, 0 to omit
	Type          uint8  // 0=report, 1=insert
	Header        []byte // E2SM-specific encoded header
	Message       []byte // E2SM-specific encoded message
	CallProcessID []byte // optional
}

// SendIndication encodes and transmits a RIC Indication PDU.
// Service models call this from their consumer goroutines on each
// observation that matches an active subscription.
func (m *Manager) SendIndication(ind Indication) error {
	if !m.Connected() {
		return ErrNotConnected
	}
	pdu := &e2apgen.RICindication{}
	rid := &e2apgen.RICrequestID{
		RicRequestorID: int64(ind.RequestorID),
		RicInstanceID:  int64(ind.InstanceID),
	}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICrequestID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICindicationIEsValue{
			Present:      e2apgen.RICindicationIEsValuePresentRICrequestID,
			RICrequestID: rid,
		},
	})
	fn := e2apgen.RANfunctionID(int64(ind.RANFunctionID))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICindicationIEsValue{
			Present:       e2apgen.RICindicationIEsValuePresentRANfunctionID,
			RANfunctionID: &fn,
		},
	})
	act := e2apgen.RICactionID(int64(ind.ActionID))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICindicationIEsValue{
			Present:     e2apgen.RICindicationIEsValuePresentRICactionID,
			RICactionID: &act,
		},
	})
	if ind.IndicationSN > 0 {
		sn := e2apgen.RICindicationSN(int64(ind.IndicationSN))
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICindicationSN),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICindicationIEsValue{
				Present:         e2apgen.RICindicationIEsValuePresentRICindicationSN,
				RICindicationSN: &sn,
			},
		})
	}
	typ := e2apgen.RICindicationType(int64(ind.Type))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICindicationType),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICindicationIEsValue{
			Present:           e2apgen.RICindicationIEsValuePresentRICindicationType,
			RICindicationType: &typ,
		},
	})
	hdr := e2apgen.RICindicationHeader(ind.Header)
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICindicationHeader),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICindicationIEsValue{
			Present:             e2apgen.RICindicationIEsValuePresentRICindicationHeader,
			RICindicationHeader: &hdr,
		},
	})
	msg := e2apgen.RICindicationMessage(ind.Message)
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdRICindicationMessage),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICindicationIEsValue{
			Present:              e2apgen.RICindicationIEsValuePresentRICindicationMessage,
			RICindicationMessage: &msg,
		},
	})
	if len(ind.CallProcessID) > 0 {
		cp := e2apgen.RICcallProcessID(ind.CallProcessID)
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICindicationIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRICcallProcessID),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICindicationIEsValue{
				Present:          e2apgen.RICindicationIEsValuePresentRICcallProcessID,
				RICcallProcessID: &cp,
			},
		})
	}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcRICIndication, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return m.sendLogged(0, enc)
}

// SendRICServiceUpdate announces a change to the set of RAN functions
// the CU advertises. Caller supplies added/modified/deleted items.
func (m *Manager) SendRICServiceUpdate(addedFns []RANFunction, deletedIDs []uint16) error {
	if !m.Connected() {
		return ErrNotConnected
	}
	pdu := &e2apgen.RICserviceUpdate{}
	tx := e2apgen.TransactionID(int64(atomic.AddUint32(&m.txCounter, 1) % 256))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICserviceUpdateIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.RICserviceUpdateIEsValue{
			Present:       e2apgen.RICserviceUpdateIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	if len(addedFns) > 0 {
		list := make(e2apgen.RANfunctionsList, 0, len(addedFns))
		for _, fn := range addedFns {
			functionID, revision, ok := fn.Values()
			if !ok {
				return fmt.Errorf("e2ap: added RAN function id and revision are required")
			}
			item := &e2apgen.RANfunctionItem{
				RanFunctionID:         e2apgen.RANfunctionID(int64(functionID)),
				RanFunctionDefinition: e2apgen.RANfunctionDefinition(fn.Definition),
				RanFunctionRevision:   e2apgen.RANfunctionRevision(int64(revision)),
				RanFunctionOID:        e2apgen.RANfunctionOID(fn.OID),
			}
			list = append(list, e2apgen.RANfunctionItemIEsEntry{
				Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionItem),
				Criticality: e2apgen.Criticality(CriticalityReject),
				Value: e2apgen.RANfunctionItemIEsValue{
					Present:         e2apgen.RANfunctionItemIEsValuePresentRANfunctionItem,
					RANfunctionItem: item,
				},
			})
		}
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICserviceUpdateIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionsAdded),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICserviceUpdateIEsValue{
				Present:          e2apgen.RICserviceUpdateIEsValuePresentRANfunctionsList,
				RANfunctionsList: &list,
			},
		})
	}
	if len(deletedIDs) > 0 {
		list := make(e2apgen.RANfunctionsIDList, 0, len(deletedIDs))
		for _, id := range deletedIDs {
			item := &e2apgen.RANfunctionIDItem{
				RanFunctionID:       e2apgen.RANfunctionID(int64(id)),
				RanFunctionRevision: 0,
			}
			list = append(list, e2apgen.RANfunctionIDItemIEsEntry{
				Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionIDItem),
				Criticality: e2apgen.Criticality(CriticalityReject),
				Value: e2apgen.RANfunctionIDItemIEsValue{
					Present:           e2apgen.RANfunctionIDItemIEsValuePresentRANfunctionIDItem,
					RANfunctionIDItem: item,
				},
			})
		}
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.RICserviceUpdateIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionsDeleted),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.RICserviceUpdateIEsValue{
				Present:            e2apgen.RICserviceUpdateIEsValuePresentRANfunctionsIDList,
				RANfunctionsIDList: &list,
			},
		})
	}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcRICServiceUpdate, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return m.sendLogged(0, enc)
}

// SendE2NodeConfigurationUpdate announces a change to CU components.
func (m *Manager) SendE2NodeConfigurationUpdate(extras []e2apgen.E2nodeConfigurationUpdateIEsEntry) error {
	if !m.Connected() {
		return ErrNotConnected
	}
	pdu := &e2apgen.E2nodeConfigurationUpdate{}
	tx := e2apgen.TransactionID(int64(atomic.AddUint32(&m.txCounter, 1) % 256))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.E2nodeConfigurationUpdateIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.E2nodeConfigurationUpdateIEsValue{
			Present:       e2apgen.E2nodeConfigurationUpdateIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, extras...)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcE2NodeConfigurationUpdate, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return m.sendLogged(0, enc)
}

// keep fsm import alive in case it gets stripped after refactor.
var _ = fsm.New
