// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"fmt"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

func (m *Manager) buildNGSetupRequest() (*ngapgen.NGSetupRequest, error) {
	if m.cfg.GlobalGNBID == "" {
		return nil, fmt.Errorf("ngap: GlobalGNBID must be configured")
	}
	id, err := parseGlobalGNBID(m.cfg.GlobalGNBID)
	if err != nil {
		return nil, err
	}
	return newNGSetupRequest(id, m.cfg.NodeName, m.cfg.TALs, *m.cfg.PagingDRX), nil
}

func (m *Manager) sendNGSetupRequest() error {
	req, err := m.buildNGSetupRequest()
	if err != nil {
		m.log.Errorf("[ngap] build NGSetupRequest failed: %v", err)
		return err
	}
	pdu, err := EncodePDU(PresentInitiatingMessage, ProcNGSetup, CriticalityReject, req)
	if err != nil {
		m.log.Errorf("[ngap] encode NGSetupRequest failed: %v", err)
		return err
	}
	if err := m.sendLogged(m.nonUEStream(), pdu); err != nil {
		m.log.Errorf("[ngap] send NGSetupRequest failed: %v", err)
		return err
	}
	m.logSetupRequest(len(pdu))
	return nil
}
