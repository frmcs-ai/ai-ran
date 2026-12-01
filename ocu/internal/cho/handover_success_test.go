// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cho

import (
	"testing"
	"time"
)

// TestOnHandoverSuccess_ExecutesAndReportsUE: the XnAP-side bridge
// looks up the UE owning srcXn + invokes Execute. Returns the UE ID
// for the upper-layer log.
func TestOnHandoverSuccess_ExecutesAndReportsUE(t *testing.T) {
	tbl := NewTable()
	a, b := &fakePeer{}, &fakePeer{}
	disp := &fakeDispatcher{peers: map[string]*fakePeer{"a": a, "b": b}}
	mgr := NewManager(tbl, disp, nil)

	// Prepare 2 candidates for one UE, both ready.
	mgr.Prepare(7, []Target{{PeerName: "a"}, {PeerName: "b"}}, time.Second)
	ctx := tbl.Get(7)
	if ctx == nil || len(ctx.Candidates) != 2 {
		t.Fatalf("setup failed: %+v", ctx)
	}
	tbl.MarkReady(7, ctx.Candidates[0].SrcXnUEID, []byte("a"))
	tbl.MarkReady(7, ctx.Candidates[1].SrcXnUEID, []byte("b"))

	var execs, cancels int
	mgr.SetCounters(Counters{
		ExecutionTriggered: func() { execs++ },
		SiblingCancelled:   func() { cancels++ },
	})

	// Inbound HandoverSuccess for candidate 0 → Execute(7, srcXn-of-0)
	ueID := mgr.OnHandoverSuccess(ctx.Candidates[0].SrcXnUEID, 0)
	if ueID != 7 {
		t.Errorf("OnHandoverSuccess returned %d, want 7", ueID)
	}
	if execs != 1 {
		t.Errorf("ExecutionTriggered: got %d, want 1", execs)
	}
	// One sibling pending → one cancel attempted.
	if cancels != 1 {
		t.Errorf("SiblingCancelled: got %d, want 1", cancels)
	}
}

// TestOnHandoverSuccess_UnknownSrcXnNoOp: unknown src-xnap-id
// returns 0 without crashing.
func TestOnHandoverSuccess_UnknownSrcXnNoOp(t *testing.T) {
	tbl := NewTable()
	mgr := NewManager(tbl, emptyDispatcher{}, nil)
	if got := mgr.OnHandoverSuccess(99999, 0); got != 0 {
		t.Errorf("unknown srcXn returned %d, want 0", got)
	}
}

// TestFindUEBySrcXn_MultipleUEs: the table reverse-lookup picks the
// correct UE among many.
func TestFindUEBySrcXn_MultipleUEs(t *testing.T) {
	tbl := NewTable()
	tbl.AddCandidate(1, 10, "a", 0, time.Second)
	tbl.AddCandidate(2, 20, "a", 0, time.Second)
	tbl.AddCandidate(2, 21, "b", 0, time.Second)
	tbl.AddCandidate(3, 30, "a", 0, time.Second)

	cases := []struct {
		srcXn int64
		want  uint64
	}{
		{10, 1},
		{20, 2},
		{21, 2},
		{30, 3},
		{99, 0},
	}
	for _, tc := range cases {
		got := tbl.findUEBySrcXn(tc.srcXn)
		if got != tc.want {
			t.Errorf("srcXn=%d: got %d, want %d", tc.srcXn, got, tc.want)
		}
	}
}
