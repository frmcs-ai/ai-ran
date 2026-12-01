// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cho

import (
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/ocu/internal/xnap"
)

func TestTable_AddCandidate(t *testing.T) {
	tbl := NewTable()
	id := tbl.AddCandidate(1, 100, "peer-a", 42, time.Second)
	if id == 0 {
		t.Fatal("zero CandidateID returned")
	}
	ctx := tbl.Get(1)
	if ctx == nil || len(ctx.Candidates) != 1 {
		t.Fatalf("expected 1 candidate, got %+v", ctx)
	}
	if ctx.Candidates[0].State != StatePending {
		t.Errorf("initial state: got %s, want PENDING", ctx.Candidates[0].State)
	}
}

func TestTable_MarkReady(t *testing.T) {
	tbl := NewTable()
	tbl.AddCandidate(1, 100, "peer-a", 0, time.Second)
	tbl.AddCandidate(1, 101, "peer-b", 0, time.Second)
	ctx := tbl.MarkReady(1, 100, []byte("rrc-config-a"))
	if ctx == nil {
		t.Fatal("MarkReady returned nil")
	}
	if ctx.PendingCount() != 1 || ctx.ReadyCount() != 1 {
		t.Errorf("counts: pending=%d ready=%d", ctx.PendingCount(), ctx.ReadyCount())
	}
	if ctx.AllReady() {
		t.Error("AllReady should be false with one Pending")
	}
	tbl.MarkReady(1, 101, []byte("rrc-config-b"))
	ctx = tbl.Get(1)
	if !ctx.AllReady() {
		t.Errorf("AllReady should be true after both candidates ready")
	}
}

func TestTable_MarkExecuted_CancelsSiblings(t *testing.T) {
	tbl := NewTable()
	tbl.AddCandidate(1, 100, "peer-a", 0, time.Second)
	tbl.AddCandidate(1, 101, "peer-b", 0, time.Second)
	tbl.AddCandidate(1, 102, "peer-c", 0, time.Second)
	tbl.MarkReady(1, 100, []byte("a"))
	tbl.MarkReady(1, 101, []byte("b"))
	tbl.MarkReady(1, 102, []byte("c"))

	siblings := tbl.MarkExecuted(1, 101)
	if len(siblings) != 2 {
		t.Fatalf("expected 2 siblings cancelled, got %d", len(siblings))
	}
	ctx := tbl.Get(1)
	executed := ctx.ExecutedCandidate()
	if executed == nil || executed.SrcXnUEID != 101 {
		t.Errorf("executed: %+v", executed)
	}
	for _, sib := range siblings {
		if sib.State != StateCancelled {
			t.Errorf("sibling not cancelled: srcXn=%d state=%s", sib.SrcXnUEID, sib.State)
		}
	}
}

func TestTable_SweepExpired(t *testing.T) {
	// Pin time so the test is deterministic.
	frozen := time.Unix(1700000000, 0).UTC()
	withClock = func(t time.Time) time.Time { return frozen }
	defer func() { withClock = func(t time.Time) time.Time { return t } }()

	tbl := NewTable()
	tbl.AddCandidate(1, 100, "peer-a", 0, 100*time.Millisecond)
	tbl.AddCandidate(1, 101, "peer-b", 0, 100*time.Millisecond)
	tbl.MarkReady(1, 100, []byte("a"))
	// Advance clock past TTL.
	now := frozen.Add(200 * time.Millisecond)
	expired := tbl.SweepExpired(now)
	if expired != 2 {
		t.Fatalf("expected 2 expired, got %d", expired)
	}
	ctx := tbl.Get(1)
	for _, cand := range ctx.Candidates {
		if cand.State != StateError {
			t.Errorf("candidate %d not Error: %s", cand.SrcXnUEID, cand.State)
		}
	}
}

// fakePeer satisfies HandoverPeer for tests.
type fakePeer struct {
	calls int
	fail  bool
}

func (f *fakePeer) SendHandoverRequest(srcXnUEID int64, snap xnap.HOFlowSnapshot) error {
	f.calls++
	if f.fail {
		return errFakePeerFailed
	}
	return nil
}

var errFakePeerFailed = fakeErr("simulated peer failure")

type fakeErr string

func (e fakeErr) Error() string { return string(e) }

// fakeDispatcher returns fakePeer by name.
type fakeDispatcher struct {
	peers map[string]*fakePeer
}

func (f *fakeDispatcher) PeerByName(name string) HandoverPeer {
	p, ok := f.peers[name]
	if !ok {
		return nil
	}
	return p
}

func TestManager_PrepareMarksError_WhenPeerUnknown(t *testing.T) {
	tbl := NewTable()
	disp := &emptyDispatcher{}
	mgr := NewManager(tbl, disp, nil)
	var errs int
	mgr.SetCounters(Counters{
		CandidateError: func() { errs++ },
	})
	ids := mgr.Prepare(1, []Target{
		{PeerName: "unknown-peer"},
	}, time.Second)
	if len(ids) != 1 {
		t.Fatalf("expected 1 id, got %d", len(ids))
	}
	if errs != 1 {
		t.Errorf("expected 1 candidate error, got %d", errs)
	}
	ctx := tbl.Get(1)
	if ctx.Candidates[0].State != StateError {
		t.Errorf("candidate not Error: %s", ctx.Candidates[0].State)
	}
}

// emptyDispatcher returns nil for every peer.
type emptyDispatcher struct{}

func (emptyDispatcher) PeerByName(name string) HandoverPeer { return nil }

// TestManager_PrepareHappyPath: 3 candidates across 3 peers, all
// HORequests succeed; counters reflect the fan-out.
func TestManager_PrepareHappyPath(t *testing.T) {
	tbl := NewTable()
	a, b, c := &fakePeer{}, &fakePeer{}, &fakePeer{}
	disp := &fakeDispatcher{peers: map[string]*fakePeer{
		"a": a, "b": b, "c": c,
	}}
	mgr := NewManager(tbl, disp, nil)
	var started, errs int
	mgr.SetCounters(Counters{
		PrepStarted:    func(n int) { started += n },
		CandidateError: func() { errs++ },
	})
	ids := mgr.Prepare(1, []Target{
		{PeerName: "a"}, {PeerName: "b"}, {PeerName: "c"},
	}, time.Second)
	if len(ids) != 3 || started != 3 || errs != 0 {
		t.Errorf("happy-path mismatch: ids=%d started=%d errs=%d", len(ids), started, errs)
	}
	if a.calls != 1 || b.calls != 1 || c.calls != 1 {
		t.Errorf("peer call counts: a=%d b=%d c=%d", a.calls, b.calls, c.calls)
	}
	ctx := tbl.Get(1)
	if len(ctx.Candidates) != 3 {
		t.Errorf("candidates: %d", len(ctx.Candidates))
	}
	for _, cand := range ctx.Candidates {
		if cand.State != StatePending {
			t.Errorf("candidate %d state: %s, want PENDING", cand.SrcXnUEID, cand.State)
		}
	}
}

func TestManager_OnHandoverAck_BumpsCounter(t *testing.T) {
	tbl := NewTable()
	tbl.AddCandidate(1, 100, "peer-a", 0, time.Second)
	mgr := NewManager(tbl, emptyDispatcher{}, nil)
	ready := 0
	mgr.SetCounters(Counters{
		CandidateReady: func() { ready++ },
	})
	ctx := mgr.OnHandoverAck(1, 100, []byte("rrc-cfg"))
	if ctx == nil {
		t.Fatal("OnHandoverAck returned nil")
	}
	if ready != 1 {
		t.Errorf("expected 1 ready, got %d", ready)
	}
	if string(ctx.Candidates[0].RRCConfig) != "rrc-cfg" {
		t.Errorf("RRC config not propagated")
	}
}

func TestManager_Execute_HappyPath(t *testing.T) {
	tbl := NewTable()
	tbl.AddCandidate(1, 100, "peer-a", 0, time.Second)
	tbl.AddCandidate(1, 101, "peer-b", 0, time.Second)
	mgr := NewManager(tbl, emptyDispatcher{}, nil)
	var execs, cancels int
	mgr.SetCounters(Counters{
		ExecutionTriggered: func() { execs++ },
		SiblingCancelled:   func() { cancels++ },
	})
	if err := mgr.Execute(1, 100); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if execs != 1 {
		t.Errorf("execs: %d", execs)
	}
	if cancels != 0 {
		// emptyDispatcher returns nil for every peer, so the
		// inner cancel-loop skips sending without incrementing the
		// counter. The siblings list still gets the StateCancelled
		// transition via MarkExecuted; that's tested separately.
		t.Errorf("expected 0 cancels via dispatcher (no peer), got %d", cancels)
	}
}

func TestManager_Execute_UnknownUE(t *testing.T) {
	tbl := NewTable()
	mgr := NewManager(tbl, emptyDispatcher{}, nil)
	if err := mgr.Execute(999, 100); err == nil {
		t.Error("expected error for unknown UE")
	}
}
