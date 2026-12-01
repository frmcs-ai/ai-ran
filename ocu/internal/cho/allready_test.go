// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cho

import (
	"testing"
	"time"
)

// TestAllReady_FiresOnceWhenAllCandidatesReady: handler invoked
// exactly once after the final candidate's Ack arrives.
func TestAllReady_FiresOnceWhenAllCandidatesReady(t *testing.T) {
	tbl := NewTable()
	disp := &fakeDispatcher{peers: map[string]*fakePeer{
		"a": {}, "b": {}, "c": {},
	}}
	mgr := NewManager(tbl, disp, nil)
	var fires int
	var lastCtx *Context
	mgr.SetAllReadyHandler(func(ueID uint64, ctx *Context) {
		fires++
		lastCtx = ctx
	})

	mgr.Prepare(7, []Target{
		{PeerName: "a"}, {PeerName: "b"}, {PeerName: "c"},
	}, time.Second)
	ctx := tbl.Get(7)
	if ctx == nil || len(ctx.Candidates) != 3 {
		t.Fatalf("setup: %+v", ctx)
	}
	// Ack 1 + 2 first → still PENDING somewhere → no fire yet.
	mgr.OnHandoverAck(7, ctx.Candidates[0].SrcXnUEID, []byte("a"))
	if fires != 0 {
		t.Errorf("AllReady fired prematurely after 1/3 ready: fires=%d", fires)
	}
	mgr.OnHandoverAck(7, ctx.Candidates[1].SrcXnUEID, []byte("b"))
	if fires != 0 {
		t.Errorf("AllReady fired prematurely after 2/3 ready: fires=%d", fires)
	}
	// Final ack flips AllReady.
	mgr.OnHandoverAck(7, ctx.Candidates[2].SrcXnUEID, []byte("c"))
	if fires != 1 {
		t.Errorf("AllReady should fire exactly once: fires=%d", fires)
	}
	if lastCtx == nil || len(lastCtx.Candidates) != 3 {
		t.Errorf("handler ctx wrong: %+v", lastCtx)
	}
}

// TestAllReady_NoFireWhenNoHandler: counter still bumps (if wired)
// but handler nil-safe.
func TestAllReady_NoFireWhenNoHandler(t *testing.T) {
	tbl := NewTable()
	disp := &fakeDispatcher{peers: map[string]*fakePeer{"a": {}}}
	mgr := NewManager(tbl, disp, nil)
	var allReadyBumps int
	mgr.SetCounters(Counters{AllReady: func() { allReadyBumps++ }})

	mgr.Prepare(8, []Target{{PeerName: "a"}}, time.Second)
	ctx := tbl.Get(8)
	mgr.OnHandoverAck(8, ctx.Candidates[0].SrcXnUEID, []byte("cfg"))
	// Handler is nil → counter shouldn't bump either (only bumped
	// alongside handler invocation).
	if allReadyBumps != 0 {
		t.Errorf("AllReady counter bumped without handler: %d", allReadyBumps)
	}
}

// TestAllReady_CounterBumpsAlongsideHandler: when both wired,
// counter fires alongside the handler.
func TestAllReady_CounterBumpsAlongsideHandler(t *testing.T) {
	tbl := NewTable()
	disp := &fakeDispatcher{peers: map[string]*fakePeer{"a": {}}}
	mgr := NewManager(tbl, disp, nil)
	var fires, bumps int
	mgr.SetAllReadyHandler(func(uint64, *Context) { fires++ })
	mgr.SetCounters(Counters{AllReady: func() { bumps++ }})

	mgr.Prepare(9, []Target{{PeerName: "a"}}, time.Second)
	ctx := tbl.Get(9)
	mgr.OnHandoverAck(9, ctx.Candidates[0].SrcXnUEID, []byte("cfg"))
	if fires != 1 || bumps != 1 {
		t.Errorf("fires=%d bumps=%d, want 1 1", fires, bumps)
	}
}

// TestAllReady_ReFiresAfterExecuteAndNewRound: after Execute clears
// the dedup, a subsequent CHO round for the same UE re-fires.
func TestAllReady_ReFiresAfterExecuteAndNewRound(t *testing.T) {
	tbl := NewTable()
	disp := &fakeDispatcher{peers: map[string]*fakePeer{"a": {}}}
	mgr := NewManager(tbl, disp, nil)
	var fires int
	mgr.SetAllReadyHandler(func(uint64, *Context) { fires++ })

	// Round 1: prep + ack + execute.
	mgr.Prepare(10, []Target{{PeerName: "a"}}, time.Second)
	ctx := tbl.Get(10)
	srcXn := ctx.Candidates[0].SrcXnUEID
	mgr.OnHandoverAck(10, srcXn, []byte("r1"))
	if fires != 1 {
		t.Fatalf("round 1 fires: %d, want 1", fires)
	}
	_ = mgr.Execute(10, srcXn) // clears dedup

	// Round 2: clear table + re-prep + ack.
	tbl.Drop(10)
	mgr.Prepare(10, []Target{{PeerName: "a"}}, time.Second)
	ctx2 := tbl.Get(10)
	mgr.OnHandoverAck(10, ctx2.Candidates[0].SrcXnUEID, []byte("r2"))
	if fires != 2 {
		t.Errorf("round 2 fires: %d, want 2", fires)
	}
}
