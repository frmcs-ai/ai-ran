// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

import (
	"context"
	"testing"
	"time"
)

// TestDataPathStatsReadable — the consolidated C snapshot reads
// without error and reports the sane invariant that the scheduler
// holds no UE right after init.
func TestDataPathStatsReadable(t *testing.T) {
	if err := Init(testBridgeConfig(64, 256)); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(Shutdown)

	st := DataPathStats()
	if st.SchedUEs != 0 || st.SchedUERejects != 0 {
		t.Errorf("scheduler UEs %d / rejects %d right after init, want 0 / 0", st.SchedUEs, st.SchedUERejects)
	}
	// A freshly-initialised path has moved no user-plane traffic.
	if st.GTPRxBytes != 0 || st.GTPTxBytes != 0 {
		t.Errorf("unexpected GTP traffic after init: %+v", st)
	}
}

// TestFoldIntoNames — every field lands in the gauge registry under
// its local registry name, so Sample() surfaces it to PM.
func TestFoldIntoNames(t *testing.T) {
	c := NewCounters()
	DPStats{
		GTPRxBytes:      1024,
		GTPTxPackets:    7,
		SchedUEs:        256,
		SchedDrops:      3,
		NFAPITimingLate: 2,
		SchedUERejects:  1,
	}.FoldInto(c)

	sample := c.Sample()
	for name, want := range map[string]uint64{
		"drb.f1u.rxBytes":      1024,
		"drb.f1u.txPackets":    7,
		"mac.sched.ues":        256,
		"mac.sched.queueDrops": 3,
		"nfapi.p7.timingLate":  2,
		"mac.sched.ueRejects":  1,
	} {
		if got := sample[name]; got != want {
			t.Errorf("%s = %d, want %d", name, got, want)
		}
	}
	// A nil registry must be a safe no-op.
	DPStats{}.FoldInto(nil)
}

// TestStartDPStatsBridgePopulates — the poller folds counters into
// the registry immediately (before the first tick) and keeps them
// live, and stops cleanly on ctx cancel.
func TestStartDPStatsBridgePopulates(t *testing.T) {
	if err := Init(testBridgeConfig(64, 256)); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(Shutdown)

	c := NewCounters()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	StartDPStatsBridge(ctx, c, 20*time.Millisecond)

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, ok := c.Sample()["mac.sched.ues"]; ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("bridge did not populate counters")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, ok := c.Sample()["mac.sched.queueDrops"]; !ok {
		t.Error("mac.sched.queueDrops should be published")
	}
}
