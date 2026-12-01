// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

// resolveOutcomeTx correlates an outcome PDU with its pending
// request. Procedures the E2 Node originates carry the Transaction
// ID we allocated on send (O-RAN.WG3.E2AP §9.2.33); anything else —
// RIC-originated procedure outcomes never reach the node — passes
// through untouched. Returns false when the outcome matches no
// pending transaction; the caller drops the PDU.
func (m *Manager) resolveOutcomeTx(pdu *DecodedPDU) bool {
	txID, tracked := outcomeTxID(pdu)
	if !tracked {
		return true
	}
	if txID < 0 {
		m.log.Warnf("[e2ap] proc=%d present=%d: outcome missing/undecodable TransactionID — dropped",
			pdu.ProcedureCode, pdu.Present)
		return false
	}
	if !m.pending.Resolve(pdu.ProcedureCode, txID) {
		m.log.Warnf("[e2ap] proc=%d tx=%d: no pending transaction (unknown or stale) — dropped",
			pdu.ProcedureCode, txID)
		return false
	}
	return true
}

// TxStats snapshots the Class-1 correlation counters.
func (m *Manager) TxStats() TxStats { return m.pending.Stats() }

// outcomeTxID extracts the Transaction ID from a tracked outcome
// body. Returns (-1, true) when the procedure is tracked but the ID
// can't be decoded, (0, false) when the procedure isn't correlated
// by transaction ID.
func outcomeTxID(pdu *DecodedPDU) (int64, bool) {
	switch pdu.ProcedureCode {
	case ProcE2Setup:
		if pdu.Present == PresentSuccessfulOutcome {
			body := &e2apgen.E2setupResponse{}
			if err := body.UnmarshalAPER(pdu.Body); err != nil {
				return -1, true
			}
			for _, ie := range body.ProtocolIEs {
				if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
					return int64(*ie.Value.TransactionID), true
				}
			}
			return -1, true
		}
		body := &e2apgen.E2setupFailure{}
		if err := body.UnmarshalAPER(pdu.Body); err != nil {
			return -1, true
		}
		for _, ie := range body.ProtocolIEs {
			if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
				return int64(*ie.Value.TransactionID), true
			}
		}
		return -1, true
	case ProcReset:
		body := &e2apgen.ResetResponse{}
		if err := body.UnmarshalAPER(pdu.Body); err != nil {
			return -1, true
		}
		for _, ie := range body.ProtocolIEs {
			if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
				return int64(*ie.Value.TransactionID), true
			}
		}
		return -1, true
	case ProcRICServiceUpdate:
		if pdu.Present == PresentSuccessfulOutcome {
			body := &e2apgen.RICserviceUpdateAcknowledge{}
			if err := body.UnmarshalAPER(pdu.Body); err != nil {
				return -1, true
			}
			for _, ie := range body.ProtocolIEs {
				if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
					return int64(*ie.Value.TransactionID), true
				}
			}
			return -1, true
		}
		body := &e2apgen.RICserviceUpdateFailure{}
		if err := body.UnmarshalAPER(pdu.Body); err != nil {
			return -1, true
		}
		for _, ie := range body.ProtocolIEs {
			if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
				return int64(*ie.Value.TransactionID), true
			}
		}
		return -1, true
	case ProcE2NodeConfigurationUpdate:
		if pdu.Present == PresentSuccessfulOutcome {
			body := &e2apgen.E2nodeConfigurationUpdateAcknowledge{}
			if err := body.UnmarshalAPER(pdu.Body); err != nil {
				return -1, true
			}
			for _, ie := range body.ProtocolIEs {
				if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
					return int64(*ie.Value.TransactionID), true
				}
			}
			return -1, true
		}
		body := &e2apgen.E2nodeConfigurationUpdateFailure{}
		if err := body.UnmarshalAPER(pdu.Body); err != nil {
			return -1, true
		}
		for _, ie := range body.ProtocolIEs {
			if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
				return int64(*ie.Value.TransactionID), true
			}
		}
		return -1, true
	case ProcE2Removal:
		if pdu.Present == PresentSuccessfulOutcome {
			body := &e2apgen.E2RemovalResponse{}
			if err := body.UnmarshalAPER(pdu.Body); err != nil {
				return -1, true
			}
			for _, ie := range body.ProtocolIEs {
				if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
					return int64(*ie.Value.TransactionID), true
				}
			}
			return -1, true
		}
		body := &e2apgen.E2RemovalFailure{}
		if err := body.UnmarshalAPER(pdu.Body); err != nil {
			return -1, true
		}
		for _, ie := range body.ProtocolIEs {
			if int64(ie.Id) == int64(e2apgen.IdTransactionID) && ie.Value.TransactionID != nil {
				return int64(*ie.Value.TransactionID), true
			}
		}
		return -1, true
	}
	return 0, false
}
