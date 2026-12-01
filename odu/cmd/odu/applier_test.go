// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package main

import (
	"strings"
	"testing"
)

type nopLog struct{}

func (nopLog) Infof(string, ...any) {}

// The SMO must be refused a parameter it does not own.
//
// Accepting prach-ConfigurationIndex would put a value in the
// operator's view of the network that the cell never had -- worse than
// rejecting it, because the operator would believe it took effect.
func TestApplyCMRefusesLocallyOwnedParameters(t *testing.T) {
	a := &cmApplier{log: nopLog{}, cell: nil}
	for _, attr := range []string{
		"prach_config_index",
		"pucch_resource_common",
		"rlc_t_poll_retransmit",
		"tdd_period",
	} {
		err := a.ApplyCM("NRCellDU", "dn=1", attr, 3)
		if err == nil {
			t.Errorf("%s: accepted, but the NRM does not model it and the "+
				"SMO is not authoritative", attr)
			continue
		}
		if !strings.Contains(err.Error(), "local configuration") {
			t.Errorf("%s: refused for the wrong reason: %v", attr, err)
		}
	}
}

// NR-ARFCN and SCF frequency-in-kHz are different numeric domains. The
// ownership gate must classify the NRM attribute by its ARFCN intent; the
// radio applier then either performs an explicit conversion or rejects it.
func TestCMAttrParamKeepsARFCNDomain(t *testing.T) {
	if got := cmAttrParam("ArfcnDL"); got != "arfcn_dl" {
		t.Fatalf("ArfcnDL maps to %q, want arfcn_dl", got)
	}
	if got := cmAttrParam("ArfcnUL"); got != "arfcn_ul" {
		t.Fatalf("ArfcnUL maps to %q, want arfcn_ul", got)
	}
	if got := cmAttrParam("SsbSubCarrierSpacing"); got != "ssb_scs_khz" {
		t.Fatalf("SsbSubCarrierSpacing maps to %q, want ssb_scs_khz", got)
	}
	if got := cmAttrParam("SsbOffset"); got != "measurement_timing_offset" {
		t.Fatalf("SsbOffset maps to %q, want measurement_timing_offset", got)
	}
	if got := cmAttrParam("SsbFrequency"); got != "measurement_timing_carrier_arfcn" {
		t.Fatalf("SsbFrequency maps to %q, want measurement_timing_carrier_arfcn", got)
	}
	if got := cmAttrParam("SsbDuration"); got != "measurement_timing_duration_subframes" {
		t.Fatalf("SsbDuration maps to %q, want measurement_timing_duration_subframes", got)
	}
}

// Radio attributes must be refused while the cell carries traffic.
// The checked-in NRCellDU YANG makes administrativeState the gate; changing PCI or the
// ARFCN under load drops every UE, so it has to be a deliberate act.
func TestApplyCMRequiresLockForRadioChange(t *testing.T) {
	applied := 0
	a := &cmApplier{
		log:        nopLog{},
		applyRadio: func(smoRadio) error { applied++; return nil },
	}

	err := a.ApplyCM("NRCellDU", "dn=1", "nRPCI", 42)
	if err == nil {
		t.Fatal("nRPCI accepted on an unlocked cell; every UE would have " +
			"been dropped without the operator asking for it")
	}
	if !strings.Contains(err.Error(), "LOCKED") {
		t.Errorf("refused, but not for the lock: %v", err)
	}
	if applied != 0 {
		t.Error("the reconfiguration ran despite being refused")
	}
}

// Once locked, the same write must actually reach the reconfiguration
// path -- a rule that only ever refuses is not wiring.
func TestApplyCMAppliesRadioWhenLocked(t *testing.T) {
	var got smoRadio
	applied := 0
	a := &cmApplier{
		log:        nopLog{},
		locked:     true,
		applyRadio: func(r smoRadio) error { got = r; applied++; return nil },
	}
	if err := a.ApplyCM("NRCellDU", "dn=1", "nRPCI", 42); err != nil {
		t.Fatalf("nRPCI on a locked cell: %v", err)
	}
	if applied != 1 {
		t.Fatalf("reconfiguration ran %d times, want 1", applied)
	}
	if got.PCI == nil || *got.PCI != 42 {
		t.Errorf("PCI did not reach the reconfiguration path: %+v", got)
	}
}

// A radio write with no reconfiguration path must be refused, not
// stored. Accepting it would be the original bug: a value in the
// datastore that the cell never reads.
func TestApplyCMRefusesRadioWithoutAPath(t *testing.T) {
	a := &cmApplier{log: nopLog{}, locked: true}
	if err := a.ApplyCM("NRCellDU", "dn=1", "arfcnDL", 600000); err == nil {
		t.Error("accepted a radio write with no way to apply it")
	}
}
