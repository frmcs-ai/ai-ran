// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sliceadm

import (
	"testing"

	"github.com/mmt/mmt-studio-gnb/libs/slice"
)

func TestAdmitUE_NoBudgetAccepts(t *testing.T) {
	tbl := NewTable(false)
	k := slice.Key{SST: 1}
	if v, _ := tbl.AdmitUE(k); v != VerdictAccept {
		t.Errorf("unconfigured slice should admit, got reject")
	}
}

func TestAdmitUE_StrictUnknownRejects(t *testing.T) {
	tbl := NewTable(true)
	k := slice.Key{SST: 99}
	v, cause := tbl.AdmitUE(k)
	if v != VerdictReject || cause != CauseSliceNotConfigured {
		t.Errorf("strict unknown: got v=%v cause=%v", v, cause)
	}
}

func TestAdmitUE_HonorsMaxUEs(t *testing.T) {
	tbl := NewTable(false)
	k := slice.Key{SST: 2}
	tbl.SetBudget(k, BudgetPolicy{Limits: slice.Budget{MaxUEs: 2}})
	for i := 0; i < 2; i++ {
		if v, _ := tbl.AdmitUE(k); v != VerdictAccept {
			t.Fatalf("setup admit i=%d rejected", i)
		}
	}
	v, cause := tbl.AdmitUE(k)
	if v != VerdictReject || cause != CauseSliceMaxUEs {
		t.Errorf("expected MaxUEs reject, got v=%v cause=%v", v, cause)
	}
	// Release one + retry succeeds.
	tbl.ReleaseUE(k)
	if v, _ := tbl.AdmitUE(k); v != VerdictAccept {
		t.Errorf("retry after release should admit")
	}
}

func TestAdmitFlows_HonorsBudget(t *testing.T) {
	tbl := NewTable(false)
	k := slice.Key{SST: 2, SD: 0x1, SDPresent: true}
	tbl.SetBudget(k, BudgetPolicy{Limits: slice.Budget{MaxFlows: 5}})
	if v, _ := tbl.AdmitFlows(k, 3); v != VerdictAccept {
		t.Fatalf("first 3 flows rejected")
	}
	if v, _ := tbl.AdmitFlows(k, 3); v != VerdictReject {
		t.Errorf("next 3 should overflow MaxFlows=5, got accept")
	}
	tbl.ReleaseFlows(k, 2)
	if v, _ := tbl.AdmitFlows(k, 3); v != VerdictAccept {
		t.Errorf("after release: should fit")
	}
}

func TestSnapshot_IncludesUnbudgetedSlices(t *testing.T) {
	tbl := NewTable(false)
	k := slice.Key{SST: 3, SD: 0xABCDEF, SDPresent: true}
	tbl.AdmitUE(k) // unbudgeted: counters increment
	snap := tbl.Snapshot()
	found := false
	for _, s := range snap {
		if s.Key == k {
			found = true
			if s.UEs != 1 {
				t.Errorf("UEs: got %d, want 1", s.UEs)
			}
		}
	}
	if !found {
		t.Errorf("snapshot missing unbudgeted slice %s", k)
	}
}

func TestKey_String(t *testing.T) {
	cases := []struct {
		k    slice.Key
		want string
	}{
		{slice.Key{SST: 1}, "sst-1"},
		{slice.Key{SST: 2, SD: 0x000001, SDPresent: true}, "sst-2/sd-000001"},
		{slice.Key{SST: 3, SD: 0xABCDEF, SDPresent: true}, "sst-3/sd-abcdef"},
	}
	for _, tc := range cases {
		got := tc.k.String()
		if got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.k, got, tc.want)
		}
	}
}

func TestAdmitGBR_Ceiling(t *testing.T) {
	tbl := NewTable(false)
	k := slice.Key{SST: 2}
	tbl.SetBudget(k, BudgetPolicy{Limits: slice.Budget{MaxGBRDLKbps: 1000, MaxGBRULKbps: 500}})

	// Under ceiling: accept.
	if v, _ := tbl.AdmitGBR(k, 600, 300); v != VerdictAccept {
		t.Fatalf("first GBR reservation should admit")
	}
	// DL would exceed (600+500 > 1000): reject, and the UL portion of
	// this call must be rolled back (all-or-nothing).
	if v, c := tbl.AdmitGBR(k, 500, 100); v != VerdictReject || c != CauseSliceMaxGBR {
		t.Fatalf("over-DL-ceiling GBR should reject with CauseSliceMaxGBR, got v=%d c=%d", v, c)
	}
	sn := findSnap(tbl.Snapshot(), k)
	if sn.GBRULKbpsUsed != 300 {
		t.Fatalf("UL should be rolled back to 300 after failed admit, got %d", sn.GBRULKbpsUsed)
	}
	// Release frees the reservation so a later admit fits again.
	tbl.ReleaseGBR(k, 600, 300)
	if v, _ := tbl.AdmitGBR(k, 1000, 500); v != VerdictAccept {
		t.Fatalf("after release the full ceiling should admit")
	}
}

func TestAdmitPRBs_Ceiling(t *testing.T) {
	tbl := NewTable(false)
	k := slice.Key{SST: 1}
	tbl.SetBudget(k, BudgetPolicy{Limits: slice.Budget{MaxPRBs: 100}})
	if v, _ := tbl.AdmitPRBs(k, 80); v != VerdictAccept {
		t.Fatalf("under-ceiling PRB admit should accept")
	}
	if v, c := tbl.AdmitPRBs(k, 30); v != VerdictReject || c != CauseSliceMaxPRBs {
		t.Fatalf("over-ceiling PRB admit should reject, got v=%d c=%d", v, c)
	}
	tbl.ReleasePRBs(k, 80)
	if v, _ := tbl.AdmitPRBs(k, 100); v != VerdictAccept {
		t.Fatalf("after release, full PRB ceiling should admit")
	}
}

func findSnap(snaps []slice.Snapshot, k slice.Key) slice.Snapshot {
	for _, s := range snaps {
		if s.Key == k {
			return s
		}
	}
	return slice.Snapshot{}
}
