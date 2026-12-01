// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rc

import (
	"sync/atomic"
	"testing"
)

// fakeMC captures TriggerHandover + TriggerCHOPrep invocations.
type fakeMC struct {
	xnUEID      int64
	targetGNBID int64
	cause       string
	calls       int32
	// TS 38.331 clause 5.3.5.13 CHO bookkeeping.
	choXnUEID int64
	choPeers  []string
	choCause  string
	choCalls  int32
}

func (f *fakeMC) TriggerHandover(xnUEID int64, targetGNBID int64, cause string) error {
	atomic.AddInt32(&f.calls, 1)
	f.xnUEID = xnUEID
	f.targetGNBID = targetGNBID
	f.cause = cause
	return nil
}
func (f *fakeMC) TriggerCHOPrep(xnUEID int64, peers []string, cause string) error {
	atomic.AddInt32(&f.choCalls, 1)
	f.choXnUEID = xnUEID
	f.choPeers = append([]string(nil), peers...)
	f.choCause = cause
	return nil
}

// fakeQC captures ModifyFlowQoS invocations.
type fakeQC struct {
	ue     int64
	qfi    uint8
	fiveQI uint8
	calls  int32
}

func (f *fakeQC) ModifyFlowQoS(ue int64, qfi uint8, fiveQI uint8) error {
	atomic.AddInt32(&f.calls, 1)
	f.ue = ue
	f.qfi = qfi
	f.fiveQI = fiveQI
	return nil
}

// These tests exercise the local E2SM-RC dispatcher logic directly with
// pre-built Header + params maps, sidestepping the codec
// round-trip (known runtime limitation on extensible structs with
// nested CHOICE fields). The OnControl wrapper's decode path is
// covered by TestDispatch_BadHeader_Rejects below for the unhappy
// path, and live integration with the RIC validates encode/decode
// at the wire boundary.

// TestDispatch_Style3_HandoverTrigger: a Style-3 dispatch invokes
// the mobility controller with the right xnUEID + targetGNBID.
func TestDispatch_Style3_HandoverTrigger(t *testing.T) {
	mc := &fakeMC{}
	h := NewHandler()
	h.SetMobilityController(mc)

	hdr := Header{StyleType: StyleConnectedMobility, ActionID: 1, XnUEID: 42}
	params := map[int64]ParamValue{
		ParamTargetGNBID:   {Integer: 5005, HasInteger: true},
		ParamHandoverCause: {OctetStr: []byte("urllc-fast-failover")},
	}
	if !h.dispatchMobility(hdr, params) {
		t.Fatal("dispatchMobility returned false")
	}
	if mc.calls != 1 {
		t.Fatalf("TriggerHandover not called (calls=%d)", mc.calls)
	}
	if mc.xnUEID != 42 {
		t.Errorf("xnUEID: got %d want 42", mc.xnUEID)
	}
	if mc.targetGNBID != 5005 {
		t.Errorf("targetGNBID: got %d want 5005", mc.targetGNBID)
	}
	if mc.cause != "urllc-fast-failover" {
		t.Errorf("cause: got %q want urllc-fast-failover", mc.cause)
	}
}

// TestDispatch_Style2_QoSModify: a Style-2 dispatch invokes the
// QoS controller.
func TestDispatch_Style2_QoSModify(t *testing.T) {
	qc := &fakeQC{}
	h := NewHandler()
	h.SetQoSController(qc)

	hdr := Header{StyleType: StyleQoSFlowMapping, ActionID: 1, XnUEID: 42}
	params := map[int64]ParamValue{
		ParamTargetCellID: {Integer: 5, HasInteger: true}, // QFI lives in this slot
		ParamTarget5QI:    {Integer: 82, HasInteger: true},
	}
	if !h.dispatchQoS(hdr, params) {
		t.Fatal("dispatchQoS returned false")
	}
	if qc.calls != 1 {
		t.Fatalf("ModifyFlowQoS not called (calls=%d)", qc.calls)
	}
	if qc.ue != 42 {
		t.Errorf("ue: got %d want 42", qc.ue)
	}
	if qc.fiveQI != 82 {
		t.Errorf("5QI: got %d want 82", qc.fiveQI)
	}
	if qc.qfi != 5 {
		t.Errorf("qfi: got %d want 5", qc.qfi)
	}
}

// TestDispatch_NoMobilityController: an unwired action is rejected.
func TestDispatch_NoMobilityController(t *testing.T) {
	h := NewHandler()
	hdr := Header{StyleType: StyleConnectedMobility, ActionID: 1, XnUEID: 42}
	if h.dispatchMobility(hdr, map[int64]ParamValue{}) {
		t.Fatal("dispatchMobility accepted an unwired controller")
	}
}

// TestDispatch_Style3_CHOPrepRouted: when params include
// ParamCHOPrepRequested=1, dispatcher invokes TriggerCHOPrep and
// skips TriggerHandover.
func TestDispatch_Style3_CHOPrepRouted(t *testing.T) {
	mc := &fakeMC{}
	h := NewHandler()
	h.SetMobilityController(mc)

	hdr := Header{StyleType: StyleConnectedMobility, ActionID: 2, XnUEID: 99}
	params := map[int64]ParamValue{
		ParamCHOPrepRequested: {Integer: 1, HasInteger: true},
		ParamCHOPeerNames:     {OctetStr: []byte("peer-a,peer-b,peer-c")},
		ParamHandoverCause:    {OctetStr: []byte("urllc-cho-prep")},
	}
	if !h.dispatchMobility(hdr, params) {
		t.Fatal("dispatchMobility returned false")
	}
	if mc.choCalls != 1 {
		t.Errorf("TriggerCHOPrep calls: got %d, want 1", mc.choCalls)
	}
	if mc.calls != 0 {
		t.Errorf("plain TriggerHandover should be skipped, got %d calls", mc.calls)
	}
	if mc.choXnUEID != 99 {
		t.Errorf("xnUEID: got %d, want 99", mc.choXnUEID)
	}
	wantPeers := []string{"peer-a", "peer-b", "peer-c"}
	if len(mc.choPeers) != len(wantPeers) {
		t.Errorf("peer count: got %d, want %d", len(mc.choPeers), len(wantPeers))
	}
	for i, p := range wantPeers {
		if i < len(mc.choPeers) && mc.choPeers[i] != p {
			t.Errorf("peer[%d]: got %q, want %q", i, mc.choPeers[i], p)
		}
	}
	if mc.choCause != "urllc-cho-prep" {
		t.Errorf("cause: got %q, want urllc-cho-prep", mc.choCause)
	}
}

// TestDispatch_Style3_CHOPrepFlagZero_FallsBackToHO: when the
// flag is present but 0, dispatcher routes to TriggerHandover.
func TestDispatch_Style3_CHOPrepFlagZero_FallsBackToHO(t *testing.T) {
	mc := &fakeMC{}
	h := NewHandler()
	h.SetMobilityController(mc)
	hdr := Header{StyleType: StyleConnectedMobility, ActionID: 1, XnUEID: 42}
	params := map[int64]ParamValue{
		ParamCHOPrepRequested: {Integer: 0, HasInteger: true},
		ParamTargetGNBID:      {Integer: 7777, HasInteger: true},
	}
	h.dispatchMobility(hdr, params)
	if mc.calls != 1 {
		t.Errorf("TriggerHandover should fire, got calls=%d", mc.calls)
	}
	if mc.choCalls != 0 {
		t.Errorf("TriggerCHOPrep should not fire, got calls=%d", mc.choCalls)
	}
}

// TestParsePeerNames covers the comma split + trims.
func TestParsePeerNames(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"alpha", []string{"alpha"}},
		{"a,b,c", []string{"a", "b", "c"}},
		{"a,,c", []string{"a", "c"}}, // empty stretch dropped
		{"trail,", []string{"trail"}},
	}
	for _, tc := range cases {
		got := parsePeerNames([]byte(tc.in))
		if len(got) != len(tc.want) {
			t.Errorf("%q: got %v, want %v", tc.in, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%q[%d]: got %q, want %q", tc.in, i, got[i], tc.want[i])
			}
		}
	}
}

// TestDispatch_BadHeader_Rejects: undecodable header bumps the
// reject counter but still returns ack=true (so xApp loops run).
func TestDispatch_BadHeader_Rejects(t *testing.T) {
	rejects := atomic.Int64{}
	h := NewHandler()
	h.SetCounters(Counters{
		ControlRejected: func(int64, string) { rejects.Add(1) },
	})
	// dispatch() with junk bytes — exercises the decode-error
	// branch.
	if h.dispatch([]byte{0xff, 0xff}, []byte{0xff, 0xff}) {
		t.Error("junk header should not dispatch successfully")
	}
	if rejects.Load() != 1 {
		t.Errorf("expected 1 reject, got %d", rejects.Load())
	}
}

// TestDispatch_CounterFanOut: Received + Acked + HandoverTriggered
// counters fire in lockstep for a Style-3 happy path.
func TestDispatch_CounterFanOut(t *testing.T) {
	var rx, ack, ho atomic.Int64
	h := NewHandler()
	h.SetMobilityController(&fakeMC{})
	h.SetCounters(Counters{
		ControlReceived:   func(int64) { rx.Add(1) },
		ControlAcked:      func(int64) { ack.Add(1) },
		HandoverTriggered: func() { ho.Add(1) },
	})
	hdr := Header{StyleType: StyleConnectedMobility, ActionID: 1, XnUEID: 1}
	h.bumpReceived(hdr.StyleType)
	if !h.dispatchMobility(hdr, map[int64]ParamValue{
		ParamTargetGNBID: {Integer: 100, HasInteger: true},
	}) {
		t.Fatal("dispatch returned false")
	}
	if rx.Load() != 1 || ack.Load() != 1 || ho.Load() != 1 {
		t.Errorf("counter fanout: rx=%d ack=%d ho=%d", rx.Load(), ack.Load(), ho.Load())
	}
}
