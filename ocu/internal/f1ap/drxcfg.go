// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"fmt"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

// DRX-Config IE construction for UE Context Setup.
//
// Spec reference: local TS 38.473 v19.3.0 clause 9.3.1.74 DRX
// Configuration. LongDRXCycleLength is an enumerated wire value. Local policy
// must select one exact member; this adapter rejects values that are not
// representable instead of silently changing the configured cycle.

func LongDRXCycleFor(ms uint32) (f1apgen.LongDRXCycleLength, error) {
	values := map[uint32]f1apgen.LongDRXCycleLength{
		10: f1apgen.LongDRXCycleLength_Ms10, 20: f1apgen.LongDRXCycleLength_Ms20,
		32: f1apgen.LongDRXCycleLength_Ms32, 40: f1apgen.LongDRXCycleLength_Ms40,
		60: f1apgen.LongDRXCycleLength_Ms60, 64: f1apgen.LongDRXCycleLength_Ms64,
		70: f1apgen.LongDRXCycleLength_Ms70, 80: f1apgen.LongDRXCycleLength_Ms80,
		128: f1apgen.LongDRXCycleLength_Ms128, 160: f1apgen.LongDRXCycleLength_Ms160,
		256: f1apgen.LongDRXCycleLength_Ms256, 320: f1apgen.LongDRXCycleLength_Ms320,
		512: f1apgen.LongDRXCycleLength_Ms512, 640: f1apgen.LongDRXCycleLength_Ms640,
		1024: f1apgen.LongDRXCycleLength_Ms1024, 1280: f1apgen.LongDRXCycleLength_Ms1280,
		2048: f1apgen.LongDRXCycleLength_Ms2048, 2560: f1apgen.LongDRXCycleLength_Ms2560,
		5120: f1apgen.LongDRXCycleLength_Ms5120, 10240: f1apgen.LongDRXCycleLength_Ms10240,
	}
	value, ok := values[ms]
	if !ok {
		return 0, fmt.Errorf("f1ap: long DRX cycle %d ms is not an exact TS 38.473 clause 9.3.1.74 enum member", ms)
	}
	return value, nil
}

// BuildDRXCycleIE constructs the F1AP DRXCycle struct from a
// per-UE DRXCycleMs recommendation. Returns the struct ready to
// embed in the UE Context Setup Request IE list.
//
// The DRXCycle.LongDRXCycleLength field is required; ShortDRX
// fields are populated when shortCycleMs > 0 (URLLC / RedCap)
// and omitted for MIoT to maximise sleep windows.
func BuildDRXCycleIE(longMs, shortMs uint32) (f1apgen.DRXCycle, error) {
	longCycle, err := LongDRXCycleFor(longMs)
	if err != nil {
		return f1apgen.DRXCycle{}, err
	}
	out := f1apgen.DRXCycle{LongDRXCycleLength: longCycle}
	if shortMs > 0 {
		s, err := ShortDRXCycleFor(shortMs)
		if err != nil {
			return f1apgen.DRXCycle{}, err
		}
		out.ShortDRXCycleLength = &s
	}
	return out, nil
}

// ShortDRXCycleFor maps an exact configured millisecond value to the F1AP
// ShortDRXCycleLength enum. A non-member is rejected.
//
// TS 38.473 declares "ShortDRXCycleLength ::= ENUMERATED {ms2, ms3,
// ms4, ms5, ms6, ms7, ms8, ms10, ms14, ms16, ms20, ms30, ms32, ms35,
// ms40, ms64, ms80, ms128, ms160, ms256, ms320, ms512, ms640, ...}",
// so the 23 members are positions 0..22. This used to return those
// positions as bare integers with the member name only in a trailing
// comment — the same twenty-three facts the generated codec already
// declares as ShortDRXCycleLength_Ms*, written a second time by hand
// where nothing could check them. The named constants below ARE the
// spec's declaration order; the sibling LongDRXCycleFor has always
// used them.
func ShortDRXCycleFor(ms uint32) (f1apgen.ShortDRXCycleLength, error) {
	values := map[uint32]f1apgen.ShortDRXCycleLength{
		2: f1apgen.ShortDRXCycleLength_Ms2, 3: f1apgen.ShortDRXCycleLength_Ms3,
		4: f1apgen.ShortDRXCycleLength_Ms4, 5: f1apgen.ShortDRXCycleLength_Ms5,
		6: f1apgen.ShortDRXCycleLength_Ms6, 7: f1apgen.ShortDRXCycleLength_Ms7,
		8: f1apgen.ShortDRXCycleLength_Ms8, 10: f1apgen.ShortDRXCycleLength_Ms10,
		14: f1apgen.ShortDRXCycleLength_Ms14, 16: f1apgen.ShortDRXCycleLength_Ms16,
		20: f1apgen.ShortDRXCycleLength_Ms20, 30: f1apgen.ShortDRXCycleLength_Ms30,
		32: f1apgen.ShortDRXCycleLength_Ms32, 35: f1apgen.ShortDRXCycleLength_Ms35,
		40: f1apgen.ShortDRXCycleLength_Ms40, 64: f1apgen.ShortDRXCycleLength_Ms64,
		80: f1apgen.ShortDRXCycleLength_Ms80, 128: f1apgen.ShortDRXCycleLength_Ms128,
		160: f1apgen.ShortDRXCycleLength_Ms160, 256: f1apgen.ShortDRXCycleLength_Ms256,
		320: f1apgen.ShortDRXCycleLength_Ms320, 512: f1apgen.ShortDRXCycleLength_Ms512,
		640: f1apgen.ShortDRXCycleLength_Ms640,
	}
	value, ok := values[ms]
	if !ok {
		return 0, fmt.Errorf("f1ap: short DRX cycle %d ms is not an exact TS 38.473 clause 9.3.1.74 enum member", ms)
	}
	return value, nil
}
