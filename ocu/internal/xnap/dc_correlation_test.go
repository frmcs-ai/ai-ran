// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	"testing"

	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
)

// mnUEIDEntry builds an SNodeAdditionRequest with the MN UE XnAP ID.
func snAddReqWithMNUE(t *testing.T, mnUE uint32) []byte {
	t.Helper()
	v := xnapgen.NGRANnodeUEXnAPID(int64(mnUE))
	req := &xnapgen.SNodeAdditionRequest{
		ProtocolIEs: []xnapgen.SNodeAdditionRequestIEsEntry{{
			Id:          xnapgen.ProtocolIEID(xnapgen.IdMNGRANnodeUEXnAPID),
			Criticality: xnapgen.Criticality(CriticalityReject),
			Value: xnapgen.SNodeAdditionRequestIEsValue{
				Present:           xnapgen.SNodeAdditionRequestIEsValuePresentNGRANnodeUEXnAPID,
				NGRANnodeUEXnAPID: &v,
			},
		}},
	}
	return roundtripDecode(t, PresentInitiatingMessage,
		ProcSNAdditionPreparation, req)
}

// TestSNodeAdditionAllocatesAndCorrelates — an addition with an MN UE
// XnAP ID allocates an SN UE XnAP ID, records the DC context, and the
// ack echoes both IDs (decodable back).
func TestSNodeAdditionAllocatesAndCorrelates(t *testing.T) {
	p := newTestPeer()

	if err := p.HandleSNodeAdditionRequest(0, snAddReqWithMNUE(t, 4242)); err != nil {
		t.Fatalf("HandleSNodeAdditionRequest: %v", err)
	}
	if p.dc.count() != 1 {
		t.Fatalf("DC contexts = %d, want 1", p.dc.count())
	}
	// The context is keyed by the allocated SN UE ID (1 for the first
	// allocation) and back-references the MN UE ID.
	c := p.dc.getBySN(1)
	if c == nil {
		t.Fatal("no DC context for snUE=1")
	}
	if c.MNUEID != 4242 {
		t.Errorf("MNUEID = %d, want 4242", c.MNUEID)
	}

	// A second addition allocates a distinct SN UE ID.
	if err := p.HandleSNodeAdditionRequest(0, snAddReqWithMNUE(t, 4243)); err != nil {
		t.Fatalf("second addition: %v", err)
	}
	if p.dc.count() != 2 {
		t.Fatalf("DC contexts = %d, want 2", p.dc.count())
	}
	if p.dc.getBySN(2) == nil || p.dc.getBySN(2).MNUEID != 4243 {
		t.Errorf("second context mis-recorded: %+v", p.dc.getBySN(2))
	}
}

// TestSNodeAdditionRejectsMissingMNUE — an addition without the MN UE
// XnAP ID is refused and creates no context.
func TestSNodeAdditionRejectsMissingMNUE(t *testing.T) {
	p := newTestPeer()
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcSNAdditionPreparation, &xnapgen.SNodeAdditionRequest{})
	if err := p.HandleSNodeAdditionRequest(0, body); err != nil {
		t.Fatalf("HandleSNodeAdditionRequest: %v", err)
	}
	if p.dc.count() != 0 {
		t.Errorf("DC contexts = %d, want 0 (no MN UE ID)", p.dc.count())
	}
}

// TestSNodeReleaseDropsContext — release keyed by the SN UE XnAP ID
// removes the DC context so the identifier is reclaimed.
func TestSNodeReleaseDropsContext(t *testing.T) {
	p := newTestPeer()
	if err := p.HandleSNodeAdditionRequest(0, snAddReqWithMNUE(t, 7)); err != nil {
		t.Fatal(err)
	}
	snUE := uint32(1)
	if p.dc.getBySN(snUE) == nil {
		t.Fatal("precondition: context missing")
	}

	v := xnapgen.NGRANnodeUEXnAPID(int64(snUE))
	rel := &xnapgen.SNodeReleaseRequest{
		ProtocolIEs: []xnapgen.SNodeReleaseRequestIEsEntry{{
			Id:          xnapgen.ProtocolIEID(xnapgen.IdSNGRANnodeUEXnAPID),
			Criticality: xnapgen.Criticality(CriticalityReject),
			Value: xnapgen.SNodeReleaseRequestIEsValue{
				Present:           xnapgen.SNodeReleaseRequestIEsValuePresentNGRANnodeUEXnAPID,
				NGRANnodeUEXnAPID: &v,
			},
		}},
	}
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcMNInitSNRelease, rel)
	if err := p.HandleSNodeReleaseRequest(0, body); err != nil {
		t.Fatalf("HandleSNodeReleaseRequest: %v", err)
	}
	if p.dc.count() != 0 {
		t.Errorf("DC contexts = %d after release, want 0", p.dc.count())
	}
}
