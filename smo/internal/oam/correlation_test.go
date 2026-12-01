// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"testing"
	"time"
)

func TestAlarmCorrelatorMerges(t *testing.T) {
	c := NewAlarmCorrelator(time.Minute)
	a := AlarmRecord{Source: "du-1", EventType: "rlf", Cause: "uplink-loss", Severity: "MAJOR"}
	r1 := c.Ingest(a)
	if r1.Count != 1 {
		t.Fatalf("first ingest Count = %d, want 1", r1.Count)
	}
	r2 := c.Ingest(a)
	if r2.Count != 2 {
		t.Errorf("second ingest Count = %d, want 2", r2.Count)
	}
}

func TestAlarmCorrelatorSeparatesByKey(t *testing.T) {
	c := NewAlarmCorrelator(time.Minute)
	c.Ingest(AlarmRecord{Source: "du-1", EventType: "rlf", Cause: "uplink-loss"})
	c.Ingest(AlarmRecord{Source: "du-2", EventType: "rlf", Cause: "uplink-loss"})
	snap := c.Snapshot()
	if len(snap) != 2 {
		t.Errorf("Snapshot len = %d, want 2", len(snap))
	}
}
