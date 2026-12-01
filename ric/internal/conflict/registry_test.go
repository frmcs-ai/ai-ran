// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package conflict

import (
	"testing"
	"time"
)

type nopLog struct{}

func (nopLog) Infof(string, ...any) {}
func (nopLog) Warnf(string, ...any) {}

func testConfig() Config {
	return Config{
		IncumbencyTTL:       time.Minute,
		SweepInterval:       time.Second,
		HistoryEntries:      512,
		HistoryDefaultLimit: 100,
		HistoryMaxLimit:     500,
	}
}

func newTestRegistry(t *testing.T) *Registry {
	t.Helper()
	r, err := NewRegistry(testConfig(), nopLog{})
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func TestDecideHigherPriorityWins(t *testing.T) {
	r := newTestRegistry(t)
	w1, prev1 := r.Decide(Action{Param: "ue:1:qos", XApp: "a", Priority: 5})
	if !w1 || prev1 != nil {
		t.Fatalf("first proposal: winner=%v prev=%v", w1, prev1)
	}
	w2, prev2 := r.Decide(Action{Param: "ue:1:qos", XApp: "b", Priority: 7})
	if !w2 || prev2 == nil || prev2.XApp != "a" {
		t.Fatalf("higher pri should win, displace a: w=%v prev=%v", w2, prev2)
	}
	w3, prev3 := r.Decide(Action{Param: "ue:1:qos", XApp: "c", Priority: 4})
	if w3 || prev3 == nil || prev3.XApp != "b" {
		t.Fatalf("lower pri should yield to b: w=%v prev=%v", w3, prev3)
	}
}

func TestDecideEqualPriorityIncumbentWins(t *testing.T) {
	r := newTestRegistry(t)
	r.Decide(Action{Param: "p", XApp: "first", Priority: 5})
	w, prev := r.Decide(Action{Param: "p", XApp: "second", Priority: 5})
	if w {
		t.Errorf("equal-pri challenger should not win")
	}
	if prev == nil || prev.XApp != "first" {
		t.Errorf("incumbent should be 'first': %+v", prev)
	}
}

func TestResolveClearsParam(t *testing.T) {
	r := newTestRegistry(t)
	r.Decide(Action{Param: "p", XApp: "a", Priority: 1})
	r.Decide(Action{Param: "p", XApp: "b", Priority: 2})
	outs := r.Resolve()
	if len(outs) != 1 {
		t.Fatalf("Resolve returned %d outcomes, want 1", len(outs))
	}
	if outs[0].Winner.XApp != "b" {
		t.Errorf("winner = %s, want b", outs[0].Winner.XApp)
	}
	if pending := r.Pending(); len(pending) != 0 {
		t.Errorf("pending after Resolve should be empty, got %d", len(pending))
	}
}

func TestHistoryRecordsDecideOutcomes(t *testing.T) {
	r := newTestRegistry(t)
	r.Decide(Action{Param: "p", XApp: "a", Priority: 1})
	r.Decide(Action{Param: "p", XApp: "b", Priority: 2})
	r.Decide(Action{Param: "p", XApp: "c", Priority: 1})

	h := r.History(10)
	if len(h) != 3 {
		t.Fatalf("want 3 history entries, got %d", len(h))
	}
	// First decide: 'a' wins by default (no incumbent).
	if !h[0].Won || h[0].Winner.XApp != "a" {
		t.Errorf("h[0]: %+v", h[0])
	}
	// Second: 'b' wins by priority, displacing 'a'.
	if !h[1].Won || h[1].Winner.XApp != "b" || h[1].Displaced == nil || h[1].Displaced.XApp != "a" {
		t.Errorf("h[1]: %+v", h[1])
	}
	// Third: 'c' loses to incumbent 'b'.
	if h[2].Won || h[2].Winner.XApp != "b" || h[2].Displaced == nil || h[2].Displaced.XApp != "c" {
		t.Errorf("h[2]: %+v", h[2])
	}
}

func TestHistoryRingWraps(t *testing.T) {
	r := newTestRegistry(t)
	r.hCap = 4
	r.history = make([]HistoryEntry, 4)
	for i := 0; i < 10; i++ {
		r.Decide(Action{Param: "p", XApp: "x", Priority: uint8(i)})
	}
	h := r.History(100)
	if len(h) != 4 {
		t.Fatalf("ring should cap at 4, got %d", len(h))
	}
}

func TestDecideIncumbentNotLastProposal(t *testing.T) {
	// Regression: a low-priority action that already lost must not
	// become the comparison baseline for the next challenger.
	// pri9 wins; pri3 loses to pri9; pri5 must still lose to the pri9
	// incumbent (not "win" against the pri3 it followed).
	r := newTestRegistry(t)
	if w, _ := r.Decide(Action{Param: "p", XApp: "hi", Priority: 9}); !w {
		t.Fatal("pri9 should win as first")
	}
	if w, _ := r.Decide(Action{Param: "p", XApp: "lo", Priority: 3}); w {
		t.Fatal("pri3 should lose to pri9 incumbent")
	}
	w, disp := r.Decide(Action{Param: "p", XApp: "mid", Priority: 5})
	if w {
		t.Fatal("pri5 should lose to the pri9 incumbent, not win vs pri3")
	}
	if disp == nil || disp.XApp != "hi" {
		t.Fatalf("incumbent should still be hi(pri9): %+v", disp)
	}
}

func TestDecidePendingBounded(t *testing.T) {
	// Every Decide keeps at most one incumbent per Param — the
	// pending set does not grow with proposal count.
	r := newTestRegistry(t)
	for i := 0; i < 100; i++ {
		r.Decide(Action{Param: "p", XApp: "x", Priority: uint8(i % 8)})
	}
	pending := r.Pending()
	if len(pending["p"]) != 1 {
		t.Fatalf("pending[p] len=%d, want 1 (bounded to incumbent)", len(pending["p"]))
	}
}

func TestDecideTTLExpiry(t *testing.T) {
	cfg := testConfig()
	cfg.IncumbencyTTL = 50 * time.Millisecond
	r, err := NewRegistry(cfg, nopLog{})
	if err != nil {
		t.Fatal(err)
	}

	// High-pri incumbent set at t0.
	base := time.Now()
	if w, _ := r.Decide(Action{Param: "p", XApp: "hi", Priority: 9, SubmittedAt: base}); !w {
		t.Fatal("first should win")
	}
	// A low-pri challenger 10ms later still loses — incumbent live.
	if w, _ := r.Decide(Action{Param: "p", XApp: "lo", Priority: 2,
		SubmittedAt: base.Add(10 * time.Millisecond)}); w {
		t.Fatal("challenger within ttl should lose")
	}
	// A low-pri challenger past the ttl wins — stale incumbent gone.
	w, disp := r.Decide(Action{Param: "p", XApp: "lo2", Priority: 2,
		SubmittedAt: base.Add(60 * time.Millisecond)})
	if !w {
		t.Fatal("challenger after ttl should win (incumbent expired)")
	}
	if disp != nil {
		t.Fatalf("expired incumbent should not be reported as displaced: %+v", disp)
	}
	if r.Expired() != 1 {
		t.Errorf("Expired()=%d, want 1", r.Expired())
	}
}

func TestReleaseDropsXAppParams(t *testing.T) {
	r := newTestRegistry(t)
	r.Decide(Action{Param: "a", XApp: "x1", Priority: 5})
	r.Decide(Action{Param: "b", XApp: "x1", Priority: 5})
	r.Decide(Action{Param: "c", XApp: "x2", Priority: 5})

	if n := r.Release("x1"); n != 2 {
		t.Fatalf("Release(x1)=%d, want 2", n)
	}
	pending := r.Pending()
	if _, ok := pending["a"]; ok {
		t.Error("param a should be released")
	}
	if _, ok := pending["c"]; !ok {
		t.Error("param c (x2) must remain")
	}
	// After release, a fresh low-pri action wins the freed Param.
	if w, _ := r.Decide(Action{Param: "a", XApp: "x3", Priority: 1}); !w {
		t.Error("freed param should admit a new incumbent")
	}
}

func TestSweepDropsStaleIncumbents(t *testing.T) {
	r := newTestRegistry(t)
	old := time.Now().Add(-time.Hour)
	r.Decide(Action{Param: "stale", XApp: "x", Priority: 5, SubmittedAt: old})
	r.Decide(Action{Param: "fresh", XApp: "y", Priority: 5})

	if n := r.Sweep(); n != 1 {
		t.Fatalf("Sweep removed %d, want 1", n)
	}
	pending := r.Pending()
	if _, ok := pending["stale"]; ok {
		t.Error("stale param should be swept")
	}
	if _, ok := pending["fresh"]; !ok {
		t.Error("fresh param must survive sweep")
	}
}
