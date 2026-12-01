// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"fmt"
	"sync/atomic"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
	"github.com/mmt/mmt-studio-gnb/internal/protocolmeta"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// buildE2SetupRequest produces the E2 Setup Request PDU body with
// every mandatory IE per O-RAN.WG3.E2AP §8.1.3. The actual IE
// construction lives in ies.go.
func (m *Manager) buildE2SetupRequest() (*e2apgen.E2setupRequest, int64, error) {
	if m.cfg.GlobalE2NodeID == "" {
		return nil, 0, fmt.Errorf("e2ap: GlobalE2NodeID must be configured")
	}
	id, err := m.cfg.Identity()
	if err != nil {
		return nil, 0, err
	}
	txID := int64(atomic.AddUint32(&m.txCounter, 1) % 256)
	return newE2SetupRequest(txID, id, m.cfg.RANFunctions, nil, nil), txID, nil
}

// sendE2SetupRequest registers the attempt with the pending-
// transaction store so the outcome correlates by (proc, txID) —
// O-RAN.WG3.E2AP §9.2.33. A new attempt supersedes any previous
// one's pending entry; the FSM's response guard owns retry policy,
// so the store entry runs longer and carries no callback.
func (m *Manager) sendE2SetupRequest() error {
	req, txID, err := m.buildE2SetupRequest()
	if err != nil {
		return err
	}
	pdu, err := EncodePDU(PresentInitiatingMessage, ProcE2Setup, CriticalityReject, req)
	if err != nil {
		return err
	}
	m.pending.CancelProc(ProcE2Setup)
	if err := m.pending.Track(ProcE2Setup, txID, m.cfg.ProcedureTimeout, nil); err != nil {
		return err
	}
	if err := m.sendLogged(0, pdu); err != nil {
		return err
	}
	logpkg.Module(m.log, "e2ap.setup").Infof("E2SetupRequest TX queued from=DU-E2-node to=RIC %s stream=0 wire_bytes=%d next=await-E2Setup-outcome", protocolmeta.E2SetupRequestSummary(req), len(pdu))
	return nil
}
