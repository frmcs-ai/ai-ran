// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"testing"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

func TestLongDRXCycleFor_CategoryDefaults(t *testing.T) {
	cases := []struct {
		ms   uint32
		want f1apgen.LongDRXCycleLength
		who  string
	}{
		{40, f1apgen.LongDRXCycleLength_Ms40, "URLLC"},
		{80, f1apgen.LongDRXCycleLength_Ms80, "eMBB"},
		{320, f1apgen.LongDRXCycleLength_Ms320, "RedCap"},
		{10240, f1apgen.LongDRXCycleLength_Ms10240, "MIoT"},
	}
	for _, tc := range cases {
		got, err := LongDRXCycleFor(tc.ms)
		if err != nil {
			t.Fatalf("%s %dms: %v", tc.who, tc.ms, err)
		}
		if got != tc.want {
			t.Errorf("%s %dms: got %v, want %v", tc.who, tc.ms, got, tc.want)
		}
	}
}

func TestLongDRXCycleFor_RejectsNonMember(t *testing.T) {
	for _, value := range []uint32{0, 1, 50, 300, 15000} {
		if _, err := LongDRXCycleFor(value); err == nil {
			t.Errorf("%dms should be rejected", value)
		}
	}
}

func TestBuildDRXCycleIE_OmitsShortForMIoT(t *testing.T) {
	ie, err := BuildDRXCycleIE(10240, 0)
	if err != nil {
		t.Fatal(err)
	}
	if ie.LongDRXCycleLength != f1apgen.LongDRXCycleLength_Ms10240 {
		t.Errorf("long cycle: got %v", ie.LongDRXCycleLength)
	}
	if ie.ShortDRXCycleLength != nil {
		t.Errorf("MIoT should omit short cycle, got %v", *ie.ShortDRXCycleLength)
	}
}

func TestBuildDRXCycleIE_PopulatesShort(t *testing.T) {
	ie, err := BuildDRXCycleIE(40, 10)
	if err != nil {
		t.Fatal(err)
	}
	if ie.LongDRXCycleLength != f1apgen.LongDRXCycleLength_Ms40 {
		t.Errorf("URLLC long cycle wrong: %v", ie.LongDRXCycleLength)
	}
	if ie.ShortDRXCycleLength == nil {
		t.Fatal("URLLC short cycle should be set")
	}
}
