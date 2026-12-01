// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"sync/atomic"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
)

// CUUPHandler is what ocu-up registers to react to BearerContext
// requests originated by the peer CU-CP. The CU-UP allocates a
// GNBCUUPUEE1APID and is responsible for bringing PDCP/SDAP/F1-U up
// before returning admission.
type CUUPHandler interface {
	// OnBearerContextSetup runs on receipt of BearerContextSetupRequest.
	// Returns the CU-UP UE ID + true on success; false triggers a
	// BearerContextSetupFailure response.
	OnBearerContextSetup(cucp UEID, setup BearerSetupRequest) (cuup UEID, ok bool)

	// OnBearerContextModification mirrors Setup; returns false to
	// trigger a Modification Failure.
	OnBearerContextModification(cucp, cuup UEID) bool

	// OnBearerContextRelease tears the bearer down on the CU-UP side
	// before the Release Complete is emitted.
	OnBearerContextRelease(cucp, cuup UEID)
}

type F1DLTunnelHandler interface {
	OnF1DLTunnelUpdate(cucp, cuup UEID, tunnels []F1DLTunnel) bool
}

// SetCUUPHandler binds the CU-UP application handler. Only meaningful
// when Role == RoleCUUP.
func (m *Manager) SetCUUPHandler(h CUUPHandler) { m.cuup = h }

// ───── inbound dispatch (CU-UP side) ──────────────────────────────

func (m *Manager) handleBearerContextSetupRequest(streamID uint16, body []byte) {
	pdu := &e1apgen.BearerContextSetupRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e1ap] decode BearerContextSetupRequest: %v", err)
		return
	}
	var cucp UEID
	var system *e1apgen.SystemBearerContextSetupRequest
	var security *e1apgen.SecurityInformation
	var dlAMBR *e1apgen.BitRate
	var servingPLMN *e1apgen.PLMNIdentity
	var activity *e1apgen.ActivityNotificationLevel
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(e1apgen.IdGNBCUCPUEE1APID) && ie.Value.GNBCUCPUEE1APID != nil {
			cucp = UEID(int64(*ie.Value.GNBCUCPUEE1APID))
		}
		if int64(ie.Id) == int64(e1apgen.IdSystemBearerContextSetupRequest) {
			system = ie.Value.SystemBearerContextSetupRequest
		}
		switch int64(ie.Id) {
		case int64(e1apgen.IdSecurityInformation):
			security = ie.Value.SecurityInformation
		case int64(e1apgen.IdUEDLAggregateMaximumBitRate):
			dlAMBR = ie.Value.BitRate
		case int64(e1apgen.IdServingPLMN):
			servingPLMN = ie.Value.PLMNIdentity
		case int64(e1apgen.IdActivityNotificationLevel):
			activity = ie.Value.ActivityNotificationLevel
		}
	}
	if m.cuup == nil {
		m.sendBearerContextSetupFailure(streamID, cucp, nil)
		return
	}
	setup, err := parseSystemBCSetupRequest(system)
	if err != nil {
		m.e1BearerLog(cucp, 0).Warnf("[e1ap] reject BearerContextSetupRequest: %v", err)
		m.sendBearerContextSetupFailure(streamID, cucp, nil)
		return
	}
	if security == nil || dlAMBR == nil || servingPLMN == nil || activity == nil || len(*servingPLMN) != 3 || len(security.UPSecuritykey.EncryptionKey) != 16 {
		m.e1BearerLog(cucp, 0).Warnf("[e1ap] reject BearerContextSetupRequest: mandatory SecurityInformation, UE-DL-AMBR, Serving-PLMN or ActivityNotificationLevel is absent or malformed")
		m.sendBearerContextSetupFailure(streamID, cucp, nil)
		return
	}
	if int64(*dlAMBR) <= 0 || int64(*dlAMBR) > 4_000_000_000_000 || int64(*activity) < 0 || int64(*activity) > 2 {
		m.e1BearerLog(cucp, 0).Warnf("[e1ap] reject BearerContextSetupRequest: mandatory bitrate/activity value is outside the supported ASN.1 root range")
		m.sendBearerContextSetupFailure(streamID, cucp, nil)
		return
	}
	setup.UEDLAggregateMaximumBitRate = uint64(*dlAMBR)
	copy(setup.ServingPLMN[:], *servingPLMN)
	setup.ActivityNotificationLevel = uint8(*activity)
	setup.Security.CipherAlgorithm = uint8(security.SecurityAlgorithm.CipheringAlgorithm)
	copy(setup.Security.EncryptionKey[:], security.UPSecuritykey.EncryptionKey)
	if security.SecurityAlgorithm.IntegrityProtectionAlgorithm != nil {
		if security.UPSecuritykey.IntegrityProtectionKey == nil || len(*security.UPSecuritykey.IntegrityProtectionKey) != 16 {
			m.e1BearerLog(cucp, 0).Warnf("[e1ap] reject BearerContextSetupRequest: integrity algorithm requires a 16-byte UP integrity key")
			m.sendBearerContextSetupFailure(streamID, cucp, nil)
			return
		}
		setup.Security.IntegrityPresent = true
		setup.Security.IntegrityAlgorithm = uint8(*security.SecurityAlgorithm.IntegrityProtectionAlgorithm)
		copy(setup.Security.IntegrityKey[:], *security.UPSecuritykey.IntegrityProtectionKey)
	}
	cuup, ok := m.cuup.OnBearerContextSetup(cucp, setup)
	if !ok {
		m.sendBearerContextSetupFailure(streamID, cucp, nil)
		return
	}
	m.bearers.Insert(&BearerContext{CUCPUEID: cucp, CUUPUEID: cuup, State: BCActive})
	m.sendBearerContextSetupResponse(streamID, cucp, cuup)
}

func (m *Manager) handleBearerContextModificationRequest(streamID uint16, body []byte) {
	pdu := &e1apgen.BearerContextModificationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e1ap] decode BearerContextModificationRequest: %v", err)
		return
	}
	var cucp, cuup UEID
	var system *e1apgen.SystemBearerContextModificationRequest
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e1apgen.IdGNBCUCPUEE1APID):
			if ie.Value.GNBCUCPUEE1APID != nil {
				cucp = UEID(int64(*ie.Value.GNBCUCPUEE1APID))
			}
		case int64(e1apgen.IdGNBCUUPUEE1APID):
			if ie.Value.GNBCUUPUEE1APID != nil {
				cuup = UEID(int64(*ie.Value.GNBCUUPUEE1APID))
			}
		case int64(e1apgen.IdSystemBearerContextModificationRequest):
			system = ie.Value.SystemBearerContextModificationRequest
		}
	}
	if m.cuup == nil || !m.cuup.OnBearerContextModification(cucp, cuup) {
		m.sendBearerContextModificationFailure(streamID, cucp, cuup, nil)
		return
	}
	if system != nil {
		tunnels, err := parseF1DLTunnelModification(system)
		if err != nil {
			m.sendBearerContextModificationFailure(streamID, cucp, cuup, nil)
			return
		}
		h, ok := m.cuup.(F1DLTunnelHandler)
		if !ok || !h.OnF1DLTunnelUpdate(cucp, cuup, tunnels) {
			m.sendBearerContextModificationFailure(streamID, cucp, cuup, nil)
			return
		}
	}
	m.sendBearerContextModificationResponse(streamID, cucp, cuup)
}

func (m *Manager) handleBearerContextReleaseCommand(streamID uint16, body []byte) {
	pdu := &e1apgen.BearerContextReleaseCommand{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[e1ap] decode BearerContextReleaseCommand: %v", err)
		return
	}
	var cucp, cuup UEID
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e1apgen.IdGNBCUCPUEE1APID):
			if ie.Value.GNBCUCPUEE1APID != nil {
				cucp = UEID(int64(*ie.Value.GNBCUCPUEE1APID))
			}
		case int64(e1apgen.IdGNBCUUPUEE1APID):
			if ie.Value.GNBCUUPUEE1APID != nil {
				cuup = UEID(int64(*ie.Value.GNBCUUPUEE1APID))
			}
		}
	}
	if m.cuup != nil {
		m.cuup.OnBearerContextRelease(cucp, cuup)
	}
	m.bearers.Remove(cucp)
	m.sendBearerContextReleaseComplete(streamID, cucp, cuup)
}

// ───── outbound (CU-UP → CU-CP responses) ─────────────────────────

func (m *Manager) sendBearerContextSetupResponse(streamID uint16, cucp, cuup UEID) {
	resp := &e1apgen.BearerContextSetupResponse{}
	cucpV := e1apgen.GNBCUCPUEE1APID(int64(cucp))
	cuupV := e1apgen.GNBCUUPUEE1APID(int64(cuup))
	resp.ProtocolIEs = append(resp.ProtocolIEs, e1apgen.BearerContextSetupResponseIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPUEE1APID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextSetupResponseIEsValue{
			Present:         e1apgen.BearerContextSetupResponseIEsValuePresentGNBCUCPUEE1APID,
			GNBCUCPUEE1APID: &cucpV,
		},
	})
	resp.ProtocolIEs = append(resp.ProtocolIEs, e1apgen.BearerContextSetupResponseIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUUPUEE1APID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextSetupResponseIEsValue{
			Present:         e1apgen.BearerContextSetupResponseIEsValuePresentGNBCUUPUEE1APID,
			GNBCUUPUEE1APID: &cuupV,
		},
	})
	// §9.3.3.2 System-BearerContextSetupResponse: when the CU-UP
	// handler reports its per-DRB F1-U UL tunnels, carry them so the
	// CU-CP can hand them to the DU (E1→F1 DRB-setup handoff).
	if rep, ok := m.cuup.(TunnelReporter); ok {
		if tunnels := rep.F1UTunnels(cucp, cuup); len(tunnels) > 0 {
			resp.ProtocolIEs = append(resp.ProtocolIEs, e1apgen.BearerContextSetupResponseIEsEntry{
				Id:          e1apgen.ProtocolIEID(e1apgen.IdSystemBearerContextSetupResponse),
				Criticality: e1apgen.Criticality(CriticalityIgnore),
				Value: e1apgen.BearerContextSetupResponseIEsValue{
					Present:                          e1apgen.BearerContextSetupResponseIEsValuePresentSystemBearerContextSetupResponse,
					SystemBearerContextSetupResponse: buildSystemBCSetupResponse(tunnels),
				},
			})
		}
	}
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcBearerContextSetup, CriticalityReject, resp)
	if err != nil {
		m.log.Warnf("[e1ap] encode BearerContextSetupResponse: %v", err)
		return
	}
	_ = m.send(streamID, enc)
}

// sendBearerContextSetupFailure emits the Unsuccessful Outcome of
// TS 37.483 §8.3.1. §9.2.2.3 BEARER CONTEXT SETUP FAILURE lists
// "Cause  M  9.3.1.2  YES  ignore" — the IE is mandatory, and this
// builder used to omit it entirely.
func (m *Manager) sendBearerContextSetupFailure(streamID uint16, cucp UEID, cause *e1apgen.Cause) {
	fail := &e1apgen.BearerContextSetupFailure{}
	cucpV := e1apgen.GNBCUCPUEE1APID(int64(cucp))
	fail.ProtocolIEs = append(fail.ProtocolIEs, e1apgen.BearerContextSetupFailureIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPUEE1APID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextSetupFailureIEsValue{
			Present:         e1apgen.BearerContextSetupFailureIEsValuePresentGNBCUCPUEE1APID,
			GNBCUCPUEE1APID: &cucpV,
		},
	})
	if cause == nil {
		cause = NoResourcesCause()
	}
	fail.ProtocolIEs = append(fail.ProtocolIEs, e1apgen.BearerContextSetupFailureIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdCause),
		Criticality: e1apgen.Criticality(CriticalityIgnore),
		Value: e1apgen.BearerContextSetupFailureIEsValue{
			Present: e1apgen.BearerContextSetupFailureIEsValuePresentCause,
			Cause:   cause,
		},
	})
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, ProcBearerContextSetup, CriticalityReject, fail)
	if err != nil {
		m.log.Warnf("[e1ap] encode BearerContextSetupFailure: %v", err)
		return
	}
	_ = m.send(streamID, enc)
}

func (m *Manager) sendBearerContextModificationResponse(streamID uint16, cucp, cuup UEID) {
	resp := &e1apgen.BearerContextModificationResponse{}
	cucpV := e1apgen.GNBCUCPUEE1APID(int64(cucp))
	cuupV := e1apgen.GNBCUUPUEE1APID(int64(cuup))
	resp.ProtocolIEs = append(resp.ProtocolIEs, e1apgen.BearerContextModificationResponseIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPUEE1APID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextModificationResponseIEsValue{
			Present:         e1apgen.BearerContextModificationResponseIEsValuePresentGNBCUCPUEE1APID,
			GNBCUCPUEE1APID: &cucpV,
		},
	})
	resp.ProtocolIEs = append(resp.ProtocolIEs, e1apgen.BearerContextModificationResponseIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUUPUEE1APID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextModificationResponseIEsValue{
			Present:         e1apgen.BearerContextModificationResponseIEsValuePresentGNBCUUPUEE1APID,
			GNBCUUPUEE1APID: &cuupV,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcBearerContextModification, CriticalityReject, resp)
	if err != nil {
		m.log.Warnf("[e1ap] encode BearerContextModificationResponse: %v", err)
		return
	}
	_ = m.send(streamID, enc)
}

// sendBearerContextModificationFailure emits the Unsuccessful Outcome
// of TS 37.483 §8.3.2. §9.2.2.6 BEARER CONTEXT MODIFICATION FAILURE
// lists "Cause  M  9.3.1.2  YES  ignore" — mandatory, and previously
// absent.
func (m *Manager) sendBearerContextModificationFailure(streamID uint16, cucp, cuup UEID, cause *e1apgen.Cause) {
	fail := &e1apgen.BearerContextModificationFailure{}
	cucpV := e1apgen.GNBCUCPUEE1APID(int64(cucp))
	cuupV := e1apgen.GNBCUUPUEE1APID(int64(cuup))
	fail.ProtocolIEs = append(fail.ProtocolIEs, e1apgen.BearerContextModificationFailureIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPUEE1APID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextModificationFailureIEsValue{
			Present:         e1apgen.BearerContextModificationFailureIEsValuePresentGNBCUCPUEE1APID,
			GNBCUCPUEE1APID: &cucpV,
		},
	})
	fail.ProtocolIEs = append(fail.ProtocolIEs, e1apgen.BearerContextModificationFailureIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUUPUEE1APID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextModificationFailureIEsValue{
			Present:         e1apgen.BearerContextModificationFailureIEsValuePresentGNBCUUPUEE1APID,
			GNBCUUPUEE1APID: &cuupV,
		},
	})
	if cause == nil {
		cause = NoResourcesCause()
	}
	fail.ProtocolIEs = append(fail.ProtocolIEs, e1apgen.BearerContextModificationFailureIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdCause),
		Criticality: e1apgen.Criticality(CriticalityIgnore),
		Value: e1apgen.BearerContextModificationFailureIEsValue{
			Present: e1apgen.BearerContextModificationFailureIEsValuePresentCause,
			Cause:   cause,
		},
	})
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, ProcBearerContextModification, CriticalityReject, fail)
	if err != nil {
		m.log.Warnf("[e1ap] encode BearerContextModificationFailure: %v", err)
		return
	}
	_ = m.send(streamID, enc)
}

func (m *Manager) sendBearerContextReleaseComplete(streamID uint16, cucp, cuup UEID) {
	rc := &e1apgen.BearerContextReleaseComplete{}
	cucpV := e1apgen.GNBCUCPUEE1APID(int64(cucp))
	cuupV := e1apgen.GNBCUUPUEE1APID(int64(cuup))
	rc.ProtocolIEs = append(rc.ProtocolIEs, e1apgen.BearerContextReleaseCompleteIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPUEE1APID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextReleaseCompleteIEsValue{
			Present:         e1apgen.BearerContextReleaseCompleteIEsValuePresentGNBCUCPUEE1APID,
			GNBCUCPUEE1APID: &cucpV,
		},
	})
	rc.ProtocolIEs = append(rc.ProtocolIEs, e1apgen.BearerContextReleaseCompleteIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUUPUEE1APID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextReleaseCompleteIEsValue{
			Present:         e1apgen.BearerContextReleaseCompleteIEsValuePresentGNBCUUPUEE1APID,
			GNBCUUPUEE1APID: &cuupV,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcBearerContextRelease, CriticalityReject, rc)
	if err != nil {
		m.log.Warnf("[e1ap] encode BearerContextReleaseComplete: %v", err)
		return
	}
	_ = m.send(streamID, enc)
}

// keep atomic import alive when this file changes independently.
var _ = atomic.AddUint32
