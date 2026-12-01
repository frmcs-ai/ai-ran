// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"testing"

	slicepkg "github.com/mmt/mmt-studio-gnb/libs/slice"
)

// stubSliceSource returns fixed snapshots for testing the
// renderer helpers without booting a full Orchestrator.
type stubSliceSource struct {
	snaps []slicepkg.Snapshot
}

func (s stubSliceSource) Snapshot() []slicepkg.Snapshot { return s.snaps }

func TestSliceRowsFor_NilSource(t *testing.T) {
	if got := sliceRowsFor(nil); got != nil {
		t.Errorf("nil source: got %v, want nil", got)
	}
}

func TestSliceRowsFor_SortedBySSTthenSD(t *testing.T) {
	src := stubSliceSource{snaps: []slicepkg.Snapshot{
		{Key: slicepkg.Key{SST: slicepkg.SSTMIoT, SD: 0x10, SDPresent: true}, UEs: 200},
		{Key: slicepkg.Key{SST: slicepkg.SSTEMBB}, UEs: 100},
		{Key: slicepkg.Key{SST: slicepkg.SSTURLLC, SD: 0x20, SDPresent: true}, UEs: 5},
		{Key: slicepkg.Key{SST: slicepkg.SSTURLLC, SD: 0x10, SDPresent: true}, UEs: 3},
	}}
	rows := sliceRowsFor(src)
	if len(rows) != 4 {
		t.Fatalf("expected 4 rows, got %d", len(rows))
	}
	want := []uint8{slicepkg.SSTEMBB, slicepkg.SSTURLLC, slicepkg.SSTURLLC, slicepkg.SSTMIoT}
	for i, r := range rows {
		if r.SST != want[i] {
			t.Errorf("row %d SST: got %d, want %d", i, r.SST, want[i])
		}
	}
	// URLLC SD ordering: 0x10 before 0x20.
	if rows[1].SD != 0x10 || rows[2].SD != 0x20 {
		t.Errorf("URLLC SD order wrong: %x %x", rows[1].SD, rows[2].SD)
	}
}

func TestSliceRowsFor_UtilisationPercentage(t *testing.T) {
	src := stubSliceSource{snaps: []slicepkg.Snapshot{
		{Key: slicepkg.Key{SST: slicepkg.SSTURLLC},
			Budget: slicepkg.Budget{MaxUEs: 100}, UEs: 47},
	}}
	rows := sliceRowsFor(src)
	if len(rows) != 1 {
		t.Fatalf("rows=%d", len(rows))
	}
	if rows[0].UEUtilPct != 47 {
		t.Errorf("util%%: got %d, want 47", rows[0].UEUtilPct)
	}
}

func TestSliceRowsFor_NoBudgetUtilisationZero(t *testing.T) {
	src := stubSliceSource{snaps: []slicepkg.Snapshot{
		{Key: slicepkg.Key{SST: slicepkg.SSTEMBB}, UEs: 5},
	}}
	rows := sliceRowsFor(src)
	if rows[0].UEUtilPct != 0 {
		t.Errorf("no-budget util should be 0, got %d", rows[0].UEUtilPct)
	}
}

func TestSliceLabel_StandardisedSSTs(t *testing.T) {
	cases := []struct {
		k    slicepkg.Key
		want string
	}{
		{slicepkg.Key{SST: slicepkg.SSTEMBB}, "eMBB"},
		{slicepkg.Key{SST: slicepkg.SSTURLLC}, "URLLC"},
		{slicepkg.Key{SST: slicepkg.SSTMIoT}, "MIoT"},
		{slicepkg.Key{SST: slicepkg.SSTV2X}, "V2X"},
		{slicepkg.Key{SST: slicepkg.SSTHMTC}, "HMTC"},
		{slicepkg.Key{SST: slicepkg.SSTHDLLC}, "HDLLC"},
		{slicepkg.Key{SST: slicepkg.SSTGBRSS}, "GBRSS"},
		{slicepkg.Key{SST: 42, SD: 0x123456, SDPresent: true}, "sst-42/sd-123456"},
	}
	for _, tc := range cases {
		got := sliceLabel(tc.k)
		if got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.k, got, tc.want)
		}
	}
}
