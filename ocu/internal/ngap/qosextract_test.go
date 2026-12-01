// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"strings"
	"testing"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

// buildTransfer produces a minimal PDUSessionResourceSetupRequestTransfer
// OCTET STRING carrying a single QosFlowSetupRequestItem with the
// supplied 5QI.
func buildTransfer(t *testing.T, fiveQI int64) []byte {
	t.Helper()
	xfer := &ngapgen.PDUSessionResourceSetupRequestTransfer{}
	list := ngapgen.QosFlowSetupRequestList{
		ngapgen.QosFlowSetupRequestItem{
			QosFlowIdentifier: ngapgen.QosFlowIdentifier(1),
			QosFlowLevelQosParameters: ngapgen.QosFlowLevelQosParameters{
				QosCharacteristics: ngapgen.QosCharacteristics{
					Present: ngapgen.QosCharacteristicsPresentNonDynamic5QI,
					NonDynamic5QI: &ngapgen.NonDynamic5QIDescriptor{
						FiveQI: ngapgen.FiveQI(fiveQI),
					},
				},
				AllocationAndRetentionPriority: ngapgen.AllocationAndRetentionPriority{
					PriorityLevelARP: ngapgen.PriorityLevelARP(2),
					// 1 = may-trigger-pre-emption (URLLC capable)
					PreEmptionCapability: ngapgen.PreEmptionCapability(1),
					// 1 = pre-emptable
					PreEmptionVulnerability: ngapgen.PreEmptionVulnerability(1),
				},
			},
		},
	}
	xfer.ProtocolIEs = append(xfer.ProtocolIEs, ngapgen.PDUSessionResourceSetupRequestTransferIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdQosFlowSetupRequestList),
		Criticality: ngapgen.Criticality(CriticalityReject),
		Value: ngapgen.PDUSessionResourceSetupRequestTransferIEsValue{
			Present:                 ngapgen.PDUSessionResourceSetupRequestTransferIEsValuePresentQosFlowSetupRequestList,
			QosFlowSetupRequestList: &list,
		},
	})
	enc, err := xfer.MarshalAPER()
	if err != nil {
		t.Fatalf("marshal transfer: %v", err)
	}
	return enc
}

// TestQosFlowProfilesFromTransfer_URLLC: synthesize a transfer with
// 5QI 82, decode it, confirm standardized QoS behavior + ARP propagation.
func TestQosFlowProfilesFromTransfer_URLLC(t *testing.T) {
	enc := buildTransfer(t, 82)
	profiles, err := QosFlowProfilesFromTransfer(enc)
	if err != nil {
		t.Fatalf("extract QoS profiles: %v", err)
	}
	if len(profiles) != 1 {
		t.Fatalf("expected 1 flow, got %d", len(profiles))
	}
	p := profiles[0]
	if !p.IsDelayCriticalGBR() {
		t.Fatalf("5QI 82 should be delay-critical GBR, got %s", p.Behavior.Resource)
	}
	if p.ARPPriority != 2 {
		t.Fatalf("ARP priority not propagated: got %d, want 2", p.ARPPriority)
	}
	if !p.PreemptCapability {
		t.Fatal("preempt-capability=1 (may) should map to true")
	}
	if !p.PreemptVulnerability {
		t.Fatal("preempt-vulnerability=1 should map to true")
	}
}

// TestQosFlowProfilesFromTransfer_NonGBR: standardized 5QI 9 is non-GBR.
func TestQosFlowProfilesFromTransfer_NonGBR(t *testing.T) {
	enc := buildTransfer(t, 9)
	profiles, err := QosFlowProfilesFromTransfer(enc)
	if err != nil {
		t.Fatalf("extract QoS profiles: %v", err)
	}
	if len(profiles) != 1 {
		t.Fatalf("expected 1 flow, got %d", len(profiles))
	}
	if profiles[0].IsDelayCriticalGBR() {
		t.Fatal("5QI 9 must not be delay-critical GBR")
	}
}

// TestQosFlowProfilesFromTransfer_NilInput pins fail-closed handling.
func TestQosFlowProfilesFromTransfer_NilInput(t *testing.T) {
	if _, err := QosFlowProfilesFromTransfer(nil); err == nil {
		t.Fatal("nil input was accepted")
	}
	if _, err := QosFlowProfilesFromTransfer([]byte{}); err == nil {
		t.Fatal("empty input was accepted")
	}
}

func TestQosFlowProfilesFromTransfer_UnknownStandardizedFiveQIRejected(t *testing.T) {
	if _, err := QosFlowProfilesFromTransfer(buildTransfer(t, 200)); err == nil || !strings.Contains(err.Error(), "not implemented") {
		t.Fatalf("unknown standardized 5QI was not rejected: %v", err)
	}
}

func TestQosFlowProfilesFromTransfer_DynamicFiveQIRejectedWithoutPropagation(t *testing.T) {
	xfer := &ngapgen.PDUSessionResourceSetupRequestTransfer{}
	list := ngapgen.QosFlowSetupRequestList{ngapgen.QosFlowSetupRequestItem{
		QosFlowIdentifier: ngapgen.QosFlowIdentifier(1),
		QosFlowLevelQosParameters: ngapgen.QosFlowLevelQosParameters{
			QosCharacteristics: ngapgen.QosCharacteristics{
				Present: ngapgen.QosCharacteristicsPresentDynamic5QI,
				Dynamic5QI: &ngapgen.Dynamic5QIDescriptor{
					PriorityLevelQos:  20,
					PacketDelayBudget: 50,
					PacketErrorRate: ngapgen.PacketErrorRate{
						PERScalar: 1, PERExponent: 4,
					},
				},
			},
			AllocationAndRetentionPriority: ngapgen.AllocationAndRetentionPriority{
				PriorityLevelARP: 2,
			},
		},
	}}
	xfer.ProtocolIEs = append(xfer.ProtocolIEs, ngapgen.PDUSessionResourceSetupRequestTransferIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdQosFlowSetupRequestList),
		Criticality: ngapgen.Criticality(CriticalityReject),
		Value: ngapgen.PDUSessionResourceSetupRequestTransferIEsValue{
			Present:                 ngapgen.PDUSessionResourceSetupRequestTransferIEsValuePresentQosFlowSetupRequestList,
			QosFlowSetupRequestList: &list,
		},
	})
	enc, err := xfer.MarshalAPER()
	if err != nil {
		t.Fatalf("marshal dynamic QoS transfer: %v", err)
	}
	if _, err := QosFlowProfilesFromTransfer(enc); err == nil || !strings.Contains(err.Error(), "end-to-end characteristic propagation") {
		t.Fatalf("dynamic 5QI was not rejected explicitly: %v", err)
	}
}

// TestDominantFlow_URLLCBeatsGBR: URLLC dominates non-URLLC flows.
func TestDominantFlow_URLLCBeatsGBR(t *testing.T) {
	profs := []FlowProfile{
		mustProfile(t, buildTransfer(t, 9))[0],
		mustProfile(t, buildTransfer(t, 82))[0],
		mustProfile(t, buildTransfer(t, 5))[0],
	}
	dom := DominantFlow(profs)
	if dom.Behavior.FiveQI != 82 {
		t.Fatalf("URLLC 5QI 82 should dominate, got %d", dom.Behavior.FiveQI)
	}
}

func mustProfile(t *testing.T, enc []byte) []FlowProfile {
	t.Helper()
	p, err := QosFlowProfilesFromTransfer(enc)
	if err != nil {
		t.Fatalf("extract QoS profiles: %v", err)
	}
	if len(p) == 0 {
		t.Fatal("expected at least one flow")
	}
	return p
}
