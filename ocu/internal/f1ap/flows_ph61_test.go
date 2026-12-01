// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"bytes"
	"testing"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

// TestBuildDRBsToBeSetupWithTunnels_CarriesULTNL asserts the DRB
// item carries the CU-UP's UL F1-U tunnel (TS 38.473 §9.3.1.32) and
// round-trips through the UE Context Modification Request.
func TestBuildDRBsToBeSetupWithTunnels_CarriesULTNL(t *testing.T) {
	flows := []FlowConfig{{PDUSessionID: 1, QFI: 1, FiveQI: 9, RLCMode: "AM"}}
	tunnels := []DRBTunnel{{DRBID: 1, Addr: []byte{10, 1, 2, 3}, TEID: 0xDEADBEEF}}
	entry, ok := BuildDRBsToBeSetupWithTunnels(flows, tunnels)
	if !ok {
		t.Fatal("no IE entry built")
	}
	req := &f1apgen.UEContextModificationRequest{}
	req.ProtocolIEs = append(req.ProtocolIEs, entry)
	raw, err := req.MarshalAPER()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back f1apgen.UEContextModificationRequest
	if err := back.UnmarshalAPER(raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var checked bool
	for _, ie := range back.ProtocolIEs {
		if ie.Value.Present != f1apgen.UEContextModificationRequestIEsValuePresentDRBsToBeSetupModList {
			continue
		}
		list := *ie.Value.DRBsToBeSetupModList
		if len(list) != 1 {
			t.Fatalf("DRB list: got %d, want 1", len(list))
		}
		item := list[0].Value.DRBsToBeSetupModItem
		if item == nil || len(item.ULUPTNLInformationToBeSetupList) != 1 {
			t.Fatal("UL TNL list missing")
		}
		gt := item.ULUPTNLInformationToBeSetupList[0].ULUPTNLInformation.GTPTunnel
		if gt == nil {
			t.Fatal("GTP tunnel missing")
		}
		if !bytes.Equal(gt.GTPTEID, []byte{0xDE, 0xAD, 0xBE, 0xEF}) {
			t.Errorf("TEID: got %x", gt.GTPTEID)
		}
		if !bytes.Equal(gt.TransportLayerAddress.Bytes, []byte{10, 1, 2, 3}) {
			t.Errorf("addr: got %x", gt.TransportLayerAddress.Bytes)
		}
		checked = true
	}
	if !checked {
		t.Fatal("DRBsToBeSetupModList IE absent after round-trip")
	}
}
