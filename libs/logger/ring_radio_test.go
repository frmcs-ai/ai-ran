// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package logger

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"
)

func TestRingStampsRadioTimeFromTheClock(t *testing.T) {
	ring, err := NewRing(4)
	if err != nil {
		t.Fatal(err)
	}
	h := ring.Handler()
	rec := slog.NewRecord(time.Now(), slog.LevelInfo, "before clock", 0)
	if err := h.Handle(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	running := false
	ring.SetRadioClock(func() (string, string, bool) { return "640", "8", running })
	rec = slog.NewRecord(time.Now(), slog.LevelInfo, "clock not running", 0)
	_ = h.Handle(context.Background(), rec)
	running = true
	rec = slog.NewRecord(time.Now(), slog.LevelInfo, "clock running", 0)
	_ = h.Handle(context.Background(), rec)
	rec = slog.NewRecord(time.Now(), slog.LevelInfo, "explicit", 0)
	rec.AddAttrs(slog.String(AttrSFN, "1"), slog.String(AttrSlot, "2"))
	_ = h.Handle(context.Background(), rec)
	got := ring.Tail(10, time.Time{})
	// Tail returns newest first.
	want := [][2]string{{"1", "2"}, {"640", "8"}, {"", ""}, {"", ""}}
	if len(got) != len(want) {
		t.Fatalf("entries = %d, want %d", len(got), len(want))
	}
	for i, e := range got {
		if e.SFN != want[i][0] || e.Slot != want[i][1] {
			t.Fatalf("entry %d (%s) radio time = %q/%q, want %q/%q", i, e.Message, e.SFN, e.Slot, want[i][0], want[i][1])
		}
	}
}

// A full ring overwrites its oldest record in place and stays in order across
// the wrap; ClearThrough drops only the records up to the watermark.
func TestRingWrapsInOrder(t *testing.T) {
	ring, err := NewRing(3)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 7; i++ {
		ring.append(Entry{Message: fmt.Sprintf("m%d", i)})
	}
	stats := ring.Stats()
	if stats.Entries != 3 || stats.Overwrites != 4 || stats.Capacity != 3 {
		t.Fatalf("stats %+v", stats)
	}
	tail := ring.Tail(0, time.Time{})
	if len(tail) != 3 || tail[0].Message != "m7" || tail[0].Sequence != 7 || tail[2].Message != "m5" || tail[2].Sequence != 5 {
		t.Fatalf("tail %+v", tail)
	}
	if dropped := ring.ClearThrough(6); dropped != 2 || ring.Stats().Entries != 1 || ring.Tail(0, time.Time{})[0].Message != "m7" {
		t.Fatalf("clear-through dropped %d, stats %+v", dropped, ring.Stats())
	}
	ring.append(Entry{Message: "m8"})
	ring.append(Entry{Message: "m9"})
	ring.append(Entry{Message: "m10"})
	tail = ring.Tail(2, time.Time{})
	if len(tail) != 2 || tail[0].Message != "m10" || tail[1].Message != "m9" || ring.Stats().Overwrites != 5 {
		t.Fatalf("after refill: tail %+v stats %+v", tail, ring.Stats())
	}
	ring.Clear()
	if ring.Stats().Entries != 0 || len(ring.Tail(0, time.Time{})) != 0 {
		t.Fatal("clear left entries")
	}
}
