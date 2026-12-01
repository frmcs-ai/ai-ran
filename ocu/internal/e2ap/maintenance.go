// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"sync"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

// fnList tracks the RAN functions the CU advertises. Used to answer
// RICserviceQuery and to drive RICserviceUpdate.
type fnList struct {
	mu  sync.RWMutex
	fns []RANFunction
}

func (l *fnList) set(fns []RANFunction) {
	l.mu.Lock()
	l.fns = append(l.fns[:0], fns...)
	l.mu.Unlock()
}

func (l *fnList) snapshot() []RANFunction {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]RANFunction, len(l.fns))
	copy(out, l.fns)
	return out
}

// SetRANFunctions records the canonical list. Called at boot with the
// config's RANFunctions slice; updates afterwards should trigger
// SendRICServiceUpdate.
func (m *Manager) SetRANFunctions(fns []RANFunction) {
	m.fns.set(fns)
}

func (m *Manager) handleSubscriptionModification(streamID uint16, body []byte) {
	pdu := &e2apgen.RICsubscriptionModificationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e2ap] decode RICsubscriptionModificationRequest: %v", err)
		return
	}
	var req RICSubscriptionRequest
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
	m.log.Infof("[e2ap] RIC Subscription Modification req=%d/%d fn=%d stream=%d",
		req.RequestorID, req.InstanceID, req.RANFunctionID, streamID)
}

// handleServiceQuery — emit RICserviceUpdate with current fn list as
// the answer (TS / O-RAN.WG3 §8.2.4).
func (m *Manager) handleServiceQuery(streamID uint16, body []byte) {
	pdu := &e2apgen.RICserviceQuery{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e2ap] decode RICserviceQuery: %v", err)
		return
	}
	m.log.Infof("[e2ap] RIC Service Query stream=%d", streamID)
	if err := m.SendRICServiceUpdate(m.fns.snapshot(), nil); err != nil {
		m.log.Warnf("[e2ap] auto-reply RIC Service Update: %v", err)
	}
}

func (m *Manager) handleReset(streamID uint16, body []byte) {
	pdu := &e2apgen.ResetRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e2ap] decode ResetRequest: %v", err)
		return
	}
	var txID int64
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	m.log.Infof("[e2ap] Reset Request stream=%d txID=%d", streamID, txID)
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
		m.log.Warnf("[e2ap] encode ResetResponse: %v", err)
		return
	}
	if err := m.sendLogged(streamID, enc); err != nil {
		m.log.Warnf("[e2ap] send ResetResponse: %v", err)
	}
}
