// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sib

import (
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

func TestResolveOtherSIUsesActualRel15Rel17ListOrder(t *testing.T) {
	got, err := ResolveOtherSI([]config.SIEntry{
		// Deliberately interleaved: the encoded Rel-15 list contains the
		// next two entries, and the encoded Rel-17 list contains this one.
		{SIBs: []int64{19}, PeriodicityRF: 128},
		{SIBs: []int64{2}, PeriodicityRF: 16},
		{SIBs: []int64{4}, PeriodicityRF: 64},
	}, 2, 20) // s20, mu=1 => 20 slots/radio frame
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("resolved %d entries, want 3", len(got))
	}
	for i, want := range []struct {
		position uint16
		window   uint16
		slots    uint16
	}{
		{3, 20, 20}, // first/only Rel-17 entry follows two Rel-15 windows
		{1, 20, 20},
		{2, 20, 20},
	} {
		if got[i].WindowPosition != want.position ||
			got[i].WindowLengthSlots != want.window ||
			got[i].SlotsPerFrame != want.slots {
			t.Errorf("entry %d = %+v, want position/window/N %d/%d/%d",
				i, got[i], want.position, want.window, want.slots)
		}
	}
}

func TestResolveOtherSIRejectsOverlappingRecurringWindows(t *testing.T) {
	_, err := ResolveOtherSI([]config.SIEntry{
		{SIBs: []int64{2}, PeriodicityRF: 8},
		{SIBs: []int64{4}, PeriodicityRF: 16},
	}, 4, 10) // s80: entry 2 starts where entry 1 repeats
	if err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("ResolveOtherSI() = %v, want overlap error", err)
	}
}

func TestResolveOtherSIRejectsRel17WithoutBaseWindowLengthCarrier(t *testing.T) {
	_, err := ResolveOtherSI([]config.SIEntry{
		{SIBs: []int64{19}, PeriodicityRF: 128},
	}, 2, 20)
	if err == nil || !strings.Contains(err.Error(), "requires the base si-SchedulingInfo") {
		t.Fatalf("ResolveOtherSI() = %v, want missing base schedule error", err)
	}
}

func TestResolveOtherSIRejectsUnsupportedWindowAndCellGeometry(t *testing.T) {
	entry := []config.SIEntry{{SIBs: []int64{2}, PeriodicityRF: 16}}
	if _, err := ResolveOtherSI(entry, 9, 20); err == nil ||
		!strings.Contains(err.Error(), "480 kHz") {
		t.Fatalf("s2560 validation = %v, want active-cell applicability error", err)
	}
	if _, err := ResolveOtherSI(entry, 2, 15); err == nil ||
		!strings.Contains(err.Error(), "10,20,40,80") {
		t.Fatalf("slots/frame validation = %v, want active numerology error", err)
	}
}

func TestBuildSIB1RejectsUnresolvedSchedule(t *testing.T) {
	cfg := referenceCell(t)
	cfg.OtherSI = []SchedInfo{{
		SIBs:              []int64{2},
		PeriodicityRF:     16,
		WindowPosition:    2, // actual Rel-15 list position is one
		WindowLengthSlots: 20,
		SlotsPerFrame:     20,
	}}
	if _, err := BuildSIB1(cfg); err == nil ||
		!strings.Contains(err.Error(), "actual encoded list order") {
		t.Fatalf("BuildSIB1() = %v, want unresolved-position error", err)
	}
}
