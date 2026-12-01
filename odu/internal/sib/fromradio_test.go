// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package sib

import (
	"reflect"
	"testing"
)

func u8(v uint8) *uint8     { return &v }
func u16p(v uint16) *uint16 { return &v }

// The two fields that reached the PHY and not SIB1. This is the
// regression: a deployment could set either, have CONFIG.request
// reconfigure the PHY, and leave the UE being told the reference value
// -- random access then fails completely and silently.
func TestRadioOverridesReachSIB1(t *testing.T) {
	base := referenceCell(t)
	got := base.ApplyRadio(RadioOverrides{
		PRACHZeroCorrConf: u8(7),
		PRACHRootSeqIndex: u16p(22),
	})
	if got.ZeroCorrZoneConfig != 7 {
		t.Errorf("zeroCorrelationZoneConfig: got %d, want 7 -- the PHY would "+
			"have been reconfigured while the UE kept %d",
			got.ZeroCorrZoneConfig, base.ZeroCorrZoneConfig)
	}
	if got.PrachRootSeqL139 != 22 {
		t.Errorf("prach-RootSequenceIndex: got %d, want 22", got.PrachRootSeqL139)
	}
}

// Not-configured must leave the reference value alone, and must be
// distinguishable from a configured zero.
func TestRadioOverridesNilKeepsConfiguredValues(t *testing.T) {
	base := referenceCell(t)
	got := base.ApplyRadio(RadioOverrides{})
	if !reflect.DeepEqual(got, base) {
		t.Error("an empty override changed the configuration")
	}
	// A configured ZERO must apply, not read as absent.
	z := base.ApplyRadio(RadioOverrides{PRACHZeroCorrConf: u8(0)})
	if z.ZeroCorrZoneConfig != 0 {
		t.Errorf("configured zero was ignored: got %d", z.ZeroCorrZoneConfig)
	}
}

// The MIB is read before SIB1 can be found at all, so a mismatch here
// does not degrade the cell, it makes it undiscoverable.
func TestRadioOverridesReachMIB(t *testing.T) {
	got := DefaultMIBConfig().ApplyRadio(RadioOverrides{
		SCSCommon:        u8(0),
		SSBSubcarrierOff: u8(3),
	})
	if got.SCSCommon != 0 {
		t.Errorf("MIB subCarrierSpacingCommon: got %d, want 0", got.SCSCommon)
	}
	if got.SSBSubcarrierOffset != 3 {
		t.Errorf("MIB ssb-SubcarrierOffset: got %d, want 3", got.SSBSubcarrierOffset)
	}
}

// The propagation has to survive ENCODING, not just assignment: a field
// mapped into the struct but dropped by the builder is the same bug
// wearing a different hat.
func TestConfiguredPRACHIndexChangesSIB1Bytes(t *testing.T) {
	a, err := BuildSIB1(referenceCell(t))
	if err != nil {
		t.Fatalf("reference SIB1: %v", err)
	}
	b, err := BuildSIB1(referenceCell(t).ApplyRadio(
		RadioOverrides{PRACHConfigIndex: u8(97)}))
	if err != nil {
		t.Fatalf("overridden SIB1: %v", err)
	}
	if string(a) == string(b) {
		t.Error("changing prach-ConfigurationIndex did not change the " +
			"emitted SIB1 -- the value is mapped but not encoded")
	}
}
