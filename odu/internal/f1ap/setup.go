// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"fmt"
	"sync/atomic"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

// buildF1SetupRequest assembles a F1SetupRequest with the mandatory
// IEs per TS 38.473 §9.2.1.4. The IE builders live in ies.go.
//
// Served cells and the enhanced RRC version are sourced from resolved
// local/SMO configuration. Both are mandatory and missing data fails before
// any setup request is encoded or sent.
func (m *Manager) buildF1SetupRequest() (*f1apgen.F1SetupRequest, int64, error) {
	if m.cfg.GNBDUID == 0 && m.cfg.GNBDUName == "" {
		return nil, 0, fmt.Errorf("f1ap: GNBDUID or GNBDUName must be configured")
	}
	txID := int64(atomic.AddUint32(&m.txCounter, 1) % 256)
	cells := m.servedCells
	if cells == nil || len(*cells) == 0 {
		return nil, 0, fmt.Errorf("f1ap: configured gNB-DU served-cells list is required")
	}
	if len(m.cfg.RRCVersionEnhanced) != 3 {
		return nil, 0, fmt.Errorf("f1ap: configured enhanced RRC version is required")
	}
	return newF1SetupRequest(txID, m.cfg.GNBDUID, m.cfg.GNBDUName, cells,
		m.cfg.RRCVersionEnhanced), txID, nil
}

// sendF1SetupRequest builds + encodes + transmits the F1 Setup
// Request over this implementation's SCTP non-UE stream (stream 0).
// Wired to the FSM as the EvSCTPUp effect.
//
// Local retry policy makes each attempt supersede the previous pending
// transaction, then registers the new one so its response correlates by
// (procedure code, Transaction ID) as defined by TS 38.473 §8.1/§9.3.1.
// The FSM's TimerSetupResponse owns the retry policy; the store
// entry's own guard is only a leak backstop, so it runs longer and
// carries no callback.
func (m *Manager) sendF1SetupRequest() error {
	req, txID, err := m.buildF1SetupRequest()
	if err != nil {
		m.log.Errorf("[f1ap] F1 Setup request build failed: error=%v", err)
		return err
	}
	pdu, err := EncodePDU(PresentInitiatingMessage, ProcF1Setup, CriticalityReject, req)
	if err != nil {
		m.log.Errorf("[f1ap] F1 Setup request encode failed: transaction_id=%d error=%v", txID, err)
		return err
	}
	m.pending.CancelProc(ProcF1Setup)
	if err := m.pending.Track(ProcF1Setup, txID, 2*m.timers.ResponseTimeout, nil); err != nil {
		m.log.Errorf("[f1ap] F1 Setup transaction tracking failed: transaction_id=%d error=%v", txID, err)
		return err
	}
	m.log.Debugf("[f1ap] TX PDU: procedure=F1Setup outcome=initiating-message transaction_id=%d stream=0 bytes=%d gnb_du_id=%d served_cells=%d",
		txID, len(pdu), m.cfg.GNBDUID, servedCellCount(m.servedCells))
	if err := m.sendLogged(0, pdu); err != nil {
		m.log.Errorf("[f1ap] F1 Setup request send failed: transaction_id=%d stream=0 bytes=%d error=%v",
			txID, len(pdu), err)
		return err
	}
	m.log.Infof("[f1ap] F1SetupRequest TX queued from=DU to=CU-CP: transaction_id=%d gnb_du_id=%d gnb_du_name=%q served_cells=%d response_guard=%s next=await-F1-Setup-outcome",
		txID, m.cfg.GNBDUID, m.cfg.GNBDUName, servedCellCount(m.servedCells), m.timers.ResponseTimeout)
	return nil
}
