// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package orchestrator

import (
	"testing"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	slicepkg "github.com/mmt/mmt-studio-gnb/libs/slice"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/ngap"
)

// TestOrch_BearerSetupComplete_DrivesF1WithTunnels covers the Ph 61
// E1→F1 handoff: the CU-UP's tunnels land in the F1 UE Context
// Modification.
func TestOrch_BearerSetupComplete_DrivesF1WithTunnels(t *testing.T) {
	o, _, f1, _ := newTestOrch(t)
	const ran, cucp = uint64(100), e1ap.UEID(9)
	o.mu.Lock()
	rec := o.byRAN[ran]
	rec.CUCPUEE1ID = cucp
	rec.CUUEF1ID = f1ap.UEID(7)
	rec.Flows = []ngap.SessionFlowProfiles{{
		PDUSessionID: 1, SliceSST: slicepkg.SSTEMBB,
		Flows: []ngap.FlowProfile{{QFI: 1, Behavior: mustQoS(t, 9)}},
	}}
	o.mu.Unlock()

	o.OnBearerSetupComplete(cucp, []e1ap.F1UTunnel{{
		PDUSessionID: 1, DRBID: 1, TEID: 0xABCD0001, Addr: []byte{10, 0, 0, 9},
	}})

	f1.mu.Lock()
	calls, tunnels := f1.modWithTunnelsCalls, f1.lastTunnels
	f1.mu.Unlock()
	if calls != 1 {
		t.Fatalf("SendUEContextModificationWithTunnels calls: got %d, want 1", calls)
	}
	if len(tunnels) != 1 || tunnels[0].TEID != 0xABCD0001 || tunnels[0].DRBID != 1 {
		t.Errorf("tunnels not forwarded: %+v", tunnels)
	}
}

// TestOrch_BearerSetupComplete_NoFlowsFailsClosed proves the handoff does
// not fabricate QFI, 5QI, RLC mode, or session policy.
func TestOrch_BearerSetupComplete_NoFlowsFailsClosed(t *testing.T) {
	o, _, f1, _ := newTestOrch(t)
	const ran, cucp = uint64(100), e1ap.UEID(9)
	o.mu.Lock()
	rec := o.byRAN[ran]
	rec.CUCPUEE1ID = cucp
	rec.CUUEF1ID = f1ap.UEID(7)
	o.mu.Unlock()

	o.OnBearerSetupComplete(cucp, []e1ap.F1UTunnel{{
		PDUSessionID: 3, DRBID: 1, TEID: 1, Addr: []byte{10, 0, 0, 9},
	}})

	f1.mu.Lock()
	calls := f1.modWithTunnelsCalls
	f1.mu.Unlock()
	if calls != 0 {
		t.Fatalf("handoff calls: got %d, want 0 without decoded flow policy", calls)
	}
}

func TestOrch_RRCConfirmationBuildsNGAPResultFromE1Tunnel(t *testing.T) {
	o, _, f1, ng := newTestOrch(t)
	const ran, cucp, cuue = uint64(100), e1ap.UEID(9), f1ap.UEID(7)
	o.mu.Lock()
	rec := o.byRAN[ran]
	rec.CUCPUEE1ID = cucp
	rec.CUUEF1ID = cuue
	rec.Flows = []ngap.SessionFlowProfiles{{
		PDUSessionID: 1, SliceSST: slicepkg.SSTEMBB,
		Flows: []ngap.FlowProfile{{QFI: 9, Behavior: mustQoS(t, 9)}},
	}}
	rec.PendingPDUSession = &PendingPDUSessionSetup{}
	o.mu.Unlock()

	o.OnBearerSetupComplete(cucp, []e1ap.F1UTunnel{{
		PDUSessionID: 1, DRBID: 1,
		TEID: 0xABCD0001, Addr: []byte{10, 0, 0, 9}, QFIs: []uint8{9},
		NGDLTEID: 0x10203040, NGDLAddr: []byte{10, 42, 0, 151},
	}})
	ng.mu.Lock()
	before := len(ng.setupResponses)
	ng.mu.Unlock()
	if before != 0 {
		t.Fatalf("NGAP response sent before F1 confirmation: %d", before)
	}

	o.OnF1BearerSetupComplete(cuue, []f1ap.DLTunnel{{DRBID: 1, Addr: []byte{127, 0, 0, 5}, TEID: 0x11112222}})
	o.OnE1F1TunnelBindComplete(cucp)
	ng.mu.Lock()
	afterF1 := len(ng.setupResponses)
	ng.mu.Unlock()
	if afterF1 != 0 {
		t.Fatalf("NGAP response sent before UE RRC confirmation: %d", afterF1)
	}
	// The focused RRC package tests prove the on-air encode/callback. This
	// orchestrator unit has no live StandardLayer, so mark the staged radio
	// leg complete and exercise the final continuation directly.
	o.mu.Lock()
	o.byRAN[ran].PendingPDUSession.RRCReconfigurationSent = true
	o.mu.Unlock()
	o.OnRRCReconfigurationComplete(uint32(cuue))
	f1.mu.Lock()
	f1Calls := f1.modWithTunnelsCalls
	f1.mu.Unlock()
	ng.mu.Lock()
	responses := append([][]ngap.PDUSessionResult(nil), ng.setupResponses...)
	ng.mu.Unlock()
	if f1Calls != 1 || len(responses) != 1 || len(responses[0]) != 1 {
		t.Fatalf("completion counts f1=%d responses=%v", f1Calls, responses)
	}
	result := responses[0][0]
	if result.PDUSessionID != 1 {
		t.Fatalf("PDU session ID: got %d want 1", result.PDUSessionID)
	}
	var transfer ngapgen.PDUSessionResourceSetupResponseTransfer
	if err := transfer.UnmarshalAPER(result.Transfer); err != nil {
		t.Fatalf("decode response transfer: %v", err)
	}
	tnl := transfer.DLQosFlowPerTNLInformation
	if tnl.UPTransportLayerInformation.GTPTunnel == nil || len(tnl.AssociatedQosFlowList) != 1 ||
		int64(tnl.AssociatedQosFlowList[0].QosFlowIdentifier) != 9 {
		t.Fatalf("response transfer does not carry E1 tunnel/QFI: %+v", transfer)
	}
}

func TestRadioBearerConfigFromTunnelsCarriesSDAPMapping(t *testing.T) {
	rbc, err := radioBearerConfigFromTunnels([]e1ap.F1UTunnel{{
		PDUSessionID: 10, DRBID: 3, QFIs: []uint8{9},
		PDCPSNSizeUL: 18, PDCPSNSizeDL: 18, DiscardTimerMS: 100,
		SDAPHeaderUL: true, SDAPHeaderDL: true,
	}}, rrcgen.CipheringAlgorithm_Nea0, nil)
	if err != nil {
		t.Fatalf("radioBearerConfigFromTunnels: %v", err)
	}
	if rbc.DrbToAddModList == nil || len(*rbc.DrbToAddModList) != 1 {
		t.Fatalf("DRB list: %+v", rbc.DrbToAddModList)
	}
	drb := (*rbc.DrbToAddModList)[0]
	if int64(drb.DrbIdentity) != 3 || drb.CnAssociation == nil || drb.CnAssociation.SdapConfig == nil {
		t.Fatalf("DRB/SDAP config missing: %+v", drb)
	}
	if rbc.SrbToAddModList != nil {
		t.Fatalf("DRB-only setup unexpectedly reconfigured SRBs: %+v", rbc.SrbToAddModList)
	}
	if rbc.SecurityConfig == nil || rbc.SecurityConfig.SecurityAlgorithmConfig == nil ||
		rbc.SecurityConfig.SecurityAlgorithmConfig.CipheringAlgorithm != rrcgen.CipheringAlgorithm_Nea0 ||
		rbc.SecurityConfig.SecurityAlgorithmConfig.IntegrityProtAlgorithm != nil {
		t.Fatalf("DRB NEA0/NIA0 security policy missing: %+v", rbc.SecurityConfig)
	}
	sdap := drb.CnAssociation.SdapConfig
	if int64(sdap.PduSession) != 10 || !sdap.DefaultDRB || len(sdap.MappedQoSFlowsToAdd) != 1 ||
		int64(sdap.MappedQoSFlowsToAdd[0]) != 9 {
		t.Fatalf("SDAP mapping mismatch: %+v", sdap)
	}
}

func TestPDUSessionNASPDUsReadsPerSessionItem(t *testing.T) {
	nas := ngapgen.NASPDU{0x2e, 0x01, 0x02}
	items := ngapgen.PDUSessionResourceSetupListSUReq{{
		PDUSessionID:     10,
		PDUSessionNASPDU: &nas,
	}}
	pdu := &ngapgen.PDUSessionResourceSetupRequest{ProtocolIEs: []ngapgen.PDUSessionResourceSetupRequestIEsEntry{{
		Id: ngapgen.ProtocolIEID(ngapgen.IdPDUSessionResourceSetupListSUReq),
		Value: ngapgen.PDUSessionResourceSetupRequestIEsValue{
			Present:                          ngapgen.PDUSessionResourceSetupRequestIEsValuePresentPDUSessionResourceSetupListSUReq,
			PDUSessionResourceSetupListSUReq: &items,
		},
	}}}
	got := pduSessionNASPDUs(pdu)
	if len(got) != 1 || string(got[0]) != string(nas) {
		t.Fatalf("per-session NAS-PDU not extracted: %x", got)
	}
}
