// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// E1 → F1 DRB-setup handoff: when the CU-UP's
// BearerContextSetupResponse (TS 37.483 §9.3.3.2) delivers the
// per-DRB F1-U UL tunnels, the orchestrator forwards them to the DU
// in an F1AP UE Context Modification (TS 38.473 §9.3.1.32
// ULUPTNLInformation-ToBeSetup-List), closing the
// NGAP → E1AP → F1AP chain with real user-plane endpoints.
package orchestrator

import (
	"fmt"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"
	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/ngap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/rrc"
)

// OnBearerSetupComplete is registered on the E1AP manager
// (OnBearerSetupComplete) by main. It runs once per successful
// BearerContextSetup and drives the F1 DRB setup toward the DU with
// the CU-UP's UL tunnels.
func (o *Orchestrator) OnBearerSetupComplete(cucp e1ap.UEID, tunnels []e1ap.F1UTunnel) {
	rec := o.findByE1(cucp)
	if rec == nil {
		o.log.Warnf("[orch] BearerSetupComplete cucp=%d: no UE record", cucp)
		return
	}
	o.mu.RLock()
	cuue := rec.CUUEF1ID
	o.mu.RUnlock()
	if cuue == 0 {
		o.log.Warnf("[orch] BearerSetupComplete cucp=%d: no F1 UE context yet", cucp)
		return
	}
	flows := o.f1FlowsFor(rec)
	if len(flows) == 0 {
		o.log.Warnf("[orch] BearerSetupComplete cucp=%d: no decoded QoS flow policy", cucp)
		return
	}
	ft := make([]f1ap.DRBTunnel, 0, len(tunnels))
	for _, t := range tunnels {
		ft = append(ft, f1ap.DRBTunnel{DRBID: t.DRBID, Addr: t.Addr, TEID: t.TEID})
	}
	if err := o.f1m.SendUEContextModificationWithTunnels(cuue, flows, ft); err != nil {
		o.log.Warnf("[orch] E1→F1 DRB handoff cucp=%d cuue=%d: %v", cucp, cuue, err)
		return
	}
	o.mu.Lock()
	if r := o.byRAN[rec.RANUENGAPID]; r != nil && r.PendingPDUSession != nil {
		r.PendingPDUSession.Tunnels = append([]e1ap.F1UTunnel(nil), tunnels...)
	}
	o.mu.Unlock()
	o.log.Infof("[orch] E1→F1 DRB handoff cucp=%d cuue=%d drbs=%d flows=%d",
		cucp, cuue, len(ft), len(flows))
}

// OnF1BearerSetupComplete advances the transaction to the UE radio-bearer
// stage after the DU confirms its UE Context Modification.
func (o *Orchestrator) OnF1BearerSetupComplete(cuue f1ap.UEID, dlTunnels []f1ap.DLTunnel) {
	o.mu.RLock()
	var confirmed *UERecord
	for _, candidate := range o.byRAN {
		if candidate.CUUEF1ID == cuue && candidate.PendingPDUSession != nil {
			confirmed = candidate
			break
		}
	}
	o.mu.RUnlock()
	if confirmed == nil {
		return
	}
	if len(dlTunnels) == 0 {
		o.ueLog(confirmed.RANUENGAPID, cuue).Errorf("[orch] F1 bearer confirmation omitted the DU downlink F1-U tunnel")
		return
	}
	updates := make([]e1ap.F1DLTunnel, 0, len(dlTunnels))
	for _, tunnel := range dlTunnels {
		var session uint8
		for _, admitted := range confirmed.PendingPDUSession.Tunnels {
			if admitted.DRBID == tunnel.DRBID {
				session = admitted.PDUSessionID
				break
			}
		}
		if session == 0 {
			o.ueLog(confirmed.RANUENGAPID, cuue).Errorf("[orch] DU returned unknown DRB downlink tunnel drb_id=%d", tunnel.DRBID)
			return
		}
		updates = append(updates, e1ap.F1DLTunnel{PDUSessionID: session, DRBID: tunnel.DRBID, Addr: tunnel.Addr, TEID: tunnel.TEID})
	}
	if err := o.e1m.SendBearerContextModificationWithF1DLTunnels(confirmed.CUCPUEE1ID, updates); err != nil {
		o.ueLog(confirmed.RANUENGAPID, cuue).Errorf("[orch] E1 F1-U downlink tunnel binding failed: %v", err)
		return
	}
	o.ueLog(confirmed.RANUENGAPID, cuue).Infof("[orch] DU downlink F1-U tunnels forwarded to CU-UP drbs=%d", len(updates))
}

func (o *Orchestrator) OnE1F1TunnelBindComplete(cucp e1ap.UEID) {
	rec := o.findByE1(cucp)
	if rec != nil {
		o.advanceToRadioBearer(rec.CUUEF1ID)
	}
}

func (o *Orchestrator) advanceToRadioBearer(cuue f1ap.UEID) {
	o.mu.Lock()
	var rec *UERecord
	for _, candidate := range o.byRAN {
		if candidate.CUUEF1ID == cuue && candidate.PendingPDUSession != nil {
			rec = candidate
			break
		}
	}
	if rec == nil {
		o.mu.Unlock()
		return
	}
	ran := rec.RANUENGAPID
	tunnels := append([]e1ap.F1UTunnel(nil), rec.PendingPDUSession.Tunnels...)
	o.mu.Unlock()

	if o.rrc == nil {
		o.ueLog(ran, cuue).Errorf("[orch] F1 bearer confirmation cannot continue: RRC layer is not bound")
		return
	}
	if rec.Sec == nil {
		o.ueLog(ran, cuue).Errorf("[orch] F1 bearer confirmation has no AS security context for DRB security selection")
		return
	}
	ciphering := rrcgen.CipheringAlgorithm_Nea0
	if o.upConfidentialityProtection != uint8(e1apgen.ConfidentialityProtectionIndication_NotNeeded) {
		ciphering = rrcgen.CipheringAlgorithm(rec.Sec.CipherAlg)
	}
	var integrity *rrcgen.IntegrityProtAlgorithm
	if o.upIntegrityProtection != uint8(e1apgen.IntegrityProtectionIndication_NotNeeded) {
		selected := rrcgen.IntegrityProtAlgorithm(rec.Sec.IntegAlg)
		integrity = &selected
	}
	rbc, err := radioBearerConfigFromTunnels(tunnels, ciphering, integrity)
	if err != nil {
		o.ueLog(ran, cuue).Errorf("[orch] F1 bearer confirmation cannot build UE RadioBearerConfig: %v", err)
		return
	}
	o.mu.Lock()
	if current := o.byRAN[ran]; current != nil && current.PendingPDUSession != nil {
		current.PendingPDUSession.RRCReconfigurationSent = true
	}
	o.mu.Unlock()
	if err := o.rrc.StartRadioBearerReconfiguration(uint32(cuue), rbc); err != nil {
		o.mu.Lock()
		if current := o.byRAN[ran]; current != nil && current.PendingPDUSession != nil {
			current.PendingPDUSession.RRCReconfigurationSent = false
		}
		o.mu.Unlock()
		o.ueLog(ran, cuue).Errorf("[orch] start UE RadioBearerConfig reconfiguration failed: %v", err)
		return
	}
	o.ueLog(ran, cuue).Infof("[orch] PDU Session setup advanced to UE RRCReconfiguration drbs=%d", len(tunnels))
}

// OnRRCReconfigurationComplete is the final bearer-setup continuation. The
// UE has applied RadioBearerConfig and created its PDCP/SDAP mapping; only
// now are the protected N1 accept and NGAP successful outcome released.
// Local TS 38.331 v19.3.0 clause 5.3.5.3 defines UE completion; local
// TS 38.413 v19.3.0 clause 8.2.1 defines the per-session NGAP result.
func (o *Orchestrator) OnRRCReconfigurationComplete(ueID uint32) {
	cuue := f1ap.UEID(ueID)
	o.mu.Lock()
	var rec *UERecord
	for _, candidate := range o.byRAN {
		if candidate.CUUEF1ID == cuue && candidate.PendingPDUSession != nil &&
			candidate.PendingPDUSession.RRCReconfigurationSent {
			rec = candidate
			break
		}
	}
	if rec == nil {
		o.mu.Unlock()
		return
	}
	ran := rec.RANUENGAPID
	pending := *rec.PendingPDUSession
	pending.NASPDUs = make([][]byte, len(rec.PendingPDUSession.NASPDUs))
	for i, nasPDU := range rec.PendingPDUSession.NASPDUs {
		pending.NASPDUs[i] = append([]byte(nil), nasPDU...)
	}
	pending.Tunnels = append([]e1ap.F1UTunnel(nil), pending.Tunnels...)
	o.mu.Unlock()

	results, err := buildPDUSessionResults(pending.Tunnels)
	if err != nil {
		o.ueLog(ran, cuue).Errorf("[orch] UE RRC confirmation cannot complete NGAP response: %v", err)
		return
	}
	nasBytes := 0
	for _, nasPDU := range pending.NASPDUs {
		nasBytes += len(nasPDU)
		o.OnDownlinkNAS(ran, nasPDU)
	}
	if err := o.ngm.SendPDUSessionResourceSetupResponse(ran, results); err != nil {
		o.ueLog(ran, cuue).Errorf("[orch] NGAP PDU Session Resource Setup Response send failed sessions=%d: %v", len(results), err)
		return
	}
	o.mu.Lock()
	if current := o.byRAN[ran]; current != nil {
		current.PendingPDUSession = nil
	}
	o.mu.Unlock()
	o.ueLog(ran, cuue).Infof("[orch] PDU Session setup completed after E1, F1 and UE RRC confirmation admitted_sessions=%d nas_bytes=%d",
		len(results), nasBytes)
}

func radioBearerConfigFromTunnels(tunnels []e1ap.F1UTunnel, ciphering rrcgen.CipheringAlgorithm, integrity *rrcgen.IntegrityProtAlgorithm) (*rrcgen.RadioBearerConfig, error) {
	if len(tunnels) == 0 {
		return nil, fmt.Errorf("E1 returned no DRB tunnels")
	}
	// Local TS 38.331 v19.3.0, RadioBearerConfig conditional presence
	// RBTermChange1: securityAlgorithmConfig is mandatory when a data radio
	// bearer is set up. Its field description applies the algorithms to the
	// bearers present in this RadioBearerConfig. Keep this list DRB-only so
	// an explicit NEA0/NIA0 user-plane policy cannot alter protected SRB1.
	params := rrc.RadioBearerParams{
		IncludeSecurity: true,
		Ciphering:       ciphering,
		Integrity:       integrity,
	}
	seenDefault := make(map[uint8]bool)
	for _, tunnel := range tunnels {
		if tunnel.PDUSessionID == 0 || tunnel.DRBID == 0 || len(tunnel.QFIs) == 0 {
			return nil, fmt.Errorf("incomplete DRB mapping session=%d drb=%d qfis=%d",
				tunnel.PDUSessionID, tunnel.DRBID, len(tunnel.QFIs))
		}
		isDefault := !seenDefault[tunnel.PDUSessionID]
		seenDefault[tunnel.PDUSessionID] = true
		discard := discardTimerIndex(tunnel.DiscardTimerMS)
		if discard < 0 || tunnel.PDCPSNSizeUL != tunnel.PDCPSNSizeDL || (tunnel.PDCPSNSizeUL != 12 && tunnel.PDCPSNSizeUL != 18) {
			return nil, fmt.Errorf("unsupported E1 PDCP policy drb=%d sn_ul=%d sn_dl=%d discard_ms=%d", tunnel.DRBID, tunnel.PDCPSNSizeUL, tunnel.PDCPSNSizeDL, tunnel.DiscardTimerMS)
		}
		params.DRBs = append(params.DRBs, rrc.DRBParams{
			DrbID:        tunnel.DRBID,
			PduSessionID: tunnel.PDUSessionID,
			QFIs:         append([]uint8(nil), tunnel.QFIs...),
			DefaultDRB:   isDefault,
			SDAPHeaderUL: tunnel.SDAPHeaderUL,
			SDAPHeaderDL: tunnel.SDAPHeaderDL,
			DiscardTimer: discard,
			PdcpSN18:     tunnel.PDCPSNSizeUL == 18 && tunnel.PDCPSNSizeDL == 18,
			// The per-bearer flag follows the same policy that selected the
			// integrity algorithm above and established the CU-UP entity
			// with it on E1: the two ends must agree per bearer.
			IntegrityProtection: integrity != nil,
		})
	}
	return rrc.BuildRadioBearerConfig(params), nil
}

func discardTimerIndex(ms uint32) int64 {
	values := []uint32{10, 20, 30, 40, 50, 60, 75, 100, 150, 200, 250, 300, 500, 750, 1500}
	for i, v := range values {
		if v == ms {
			return int64(i)
		}
	}
	return -1
}

func buildPDUSessionResults(tunnels []e1ap.F1UTunnel) ([]ngap.PDUSessionResult, error) {
	type sessionTunnel struct {
		addr []byte
		teid uint32
		qfis []uint8
	}
	order := make([]uint8, 0)
	bySession := make(map[uint8]*sessionTunnel)
	for _, tunnel := range tunnels {
		if tunnel.PDUSessionID == 0 || len(tunnel.NGDLAddr) == 0 || tunnel.NGDLTEID == 0 || len(tunnel.QFIs) == 0 {
			return nil, fmt.Errorf("incomplete E1 tunnel session=%d ng_addr_bytes=%d ng_teid=%#x qfis=%d",
				tunnel.PDUSessionID, len(tunnel.NGDLAddr), tunnel.NGDLTEID, len(tunnel.QFIs))
		}
		s, exists := bySession[tunnel.PDUSessionID]
		if !exists {
			s = &sessionTunnel{addr: append([]byte(nil), tunnel.NGDLAddr...), teid: tunnel.NGDLTEID}
			bySession[tunnel.PDUSessionID] = s
			order = append(order, tunnel.PDUSessionID)
		} else if string(s.addr) != string(tunnel.NGDLAddr) || s.teid != tunnel.NGDLTEID {
			return nil, fmt.Errorf("conflicting E1 NG-U endpoints for PDU session %d", tunnel.PDUSessionID)
		}
		for _, qfi := range tunnel.QFIs {
			seen := false
			for _, existing := range s.qfis {
				if existing == qfi {
					seen = true
					break
				}
			}
			if !seen {
				s.qfis = append(s.qfis, qfi)
			}
		}
	}
	if len(order) == 0 {
		return nil, fmt.Errorf("E1 returned no established PDU-session tunnels")
	}
	results := make([]ngap.PDUSessionResult, 0, len(order))
	for _, sid := range order {
		s := bySession[sid]
		associated := make(ngapgen.AssociatedQosFlowList, 0, len(s.qfis))
		for _, qfi := range s.qfis {
			associated = append(associated, ngapgen.AssociatedQosFlowItem{QosFlowIdentifier: ngapgen.QosFlowIdentifier(qfi)})
		}
		transfer := ngapgen.PDUSessionResourceSetupResponseTransfer{
			DLQosFlowPerTNLInformation: ngapgen.QosFlowPerTNLInformation{
				UPTransportLayerInformation: ngapgen.UPTransportLayerInformation{
					Present: ngapgen.UPTransportLayerInformationPresentGTPTunnel,
					GTPTunnel: &ngapgen.GTPTunnel{
						TransportLayerAddress: ngapgen.TransportLayerAddress(runtime.BitString{Bytes: s.addr, BitLength: uint64(len(s.addr) * 8)}),
						GTPTEID:               ngapgen.GTPTEID{byte(s.teid >> 24), byte(s.teid >> 16), byte(s.teid >> 8), byte(s.teid)},
					},
				},
				AssociatedQosFlowList: associated,
			},
		}
		encoded, err := transfer.MarshalAPER()
		if err != nil {
			return nil, fmt.Errorf("encode response transfer for PDU session %d: %w", sid, err)
		}
		results = append(results, ngap.PDUSessionResult{PDUSessionID: sid, Transfer: encoded})
	}
	return results, nil
}
