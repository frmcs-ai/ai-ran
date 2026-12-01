// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"testing"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
)

// TestBuildBearerContextModificationWithQoS_RoundTrip pushes the
// §8.3.2 QoS-retarget request through APER and asserts the flow
// mapping survives.
func TestBuildBearerContextModificationWithQoS_RoundTrip(t *testing.T) {
	req := BuildBearerContextModificationWithQoS(7, 9, QoSFlowUpdate{
		PDUSessionID: 5, DRBID: 2, QFI: 3, FiveQI: 1, GBRDLKbps: 1000, GBRULKbps: 500,
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcBearerContextModification, CriticalityReject, req)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	var back e1apgen.BearerContextModificationRequest
	if err := back.UnmarshalAPER(dec.Body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var checked bool
	for _, ie := range back.ProtocolIEs {
		if ie.Value.Present != e1apgen.BearerContextModificationRequestIEsValuePresentSystemBearerContextModificationRequest {
			continue
		}
		sys := ie.Value.SystemBearerContextModificationRequest
		if sys == nil || sys.NGRANBearerContextModificationRequest == nil {
			t.Fatal("NG-RAN modification arm missing")
		}
		for _, entry := range *sys.NGRANBearerContextModificationRequest {
			if entry.Value.PDUSessionResourceToModifyList == nil {
				continue
			}
			l := *entry.Value.PDUSessionResourceToModifyList
			if len(l) != 1 || l[0].PDUSessionID != 5 || l[0].DRBToModifyListNGRAN == nil {
				t.Fatalf("session modify list wrong: %+v", l)
			}
			drb := (*l[0].DRBToModifyListNGRAN)[0]
			if drb.DRBID != 2 || drb.FlowMappingInformation == nil {
				t.Fatalf("DRB modify item wrong: %+v", drb)
			}
			fm := (*drb.FlowMappingInformation)[0]
			if fm.QoSFlowIdentifier != 3 {
				t.Errorf("QFI: got %d, want 3", fm.QoSFlowIdentifier)
			}
			nd := fm.QoSFlowLevelQoSParameters.QoSCharacteristics.NonDynamic5QI
			if nd == nil || nd.FiveQI != 1 {
				t.Errorf("5QI not carried: %+v", nd)
			}
			gbr := fm.QoSFlowLevelQoSParameters.GBRQoSFlowInformation
			if gbr == nil || int64(gbr.GuaranteedFlowBitRateDownlink) != 1000*1000 {
				t.Errorf("GBR not carried: %+v", gbr)
			}
			checked = true
		}
	}
	if !checked {
		t.Fatal("PDUSessionResourceToModifyList absent after round-trip")
	}
}
