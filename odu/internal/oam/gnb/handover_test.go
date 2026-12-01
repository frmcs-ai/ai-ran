// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import "testing"

func TestNRTCI_RoundTrip(t *testing.T) {
	cases := []struct{ gnbID, cellID, pci int }{
		{0, 0, 0},
		{1, 0, 1},
		{1023, 15, 1007},
		{42, 7, 256},
	}
	for _, c := range cases {
		nrtci := CalculateNRTCI(c.gnbID, c.cellID, c.pci)
		gID, cID, p := DecodeNRTCI(nrtci)
		if gID != c.gnbID || cID != c.cellID || p != c.pci {
			t.Errorf("round-trip (%d,%d,%d) → %d → (%d,%d,%d)",
				c.gnbID, c.cellID, c.pci, nrtci, gID, cID, p)
		}
	}
}

func TestValidateIntra_RangeAndIPv4(t *testing.T) {
	good := IntraNeighbor{GnbID: 1, CellID: 1, PCI: 100, NeighborIP: "10.0.0.1"}
	if errs := ValidateIntra(&good); len(errs) > 0 {
		t.Errorf("good neighbor produced %v", errs)
	}
	if good.NRTCI != CalculateNRTCI(1, 1, 100) {
		t.Errorf("server-side nRTCI not set, got %d", good.NRTCI)
	}
	bad := IntraNeighbor{GnbID: 2000, CellID: 99, PCI: 9999, NeighborIP: "not-an-ip"}
	errs := ValidateIntra(&bad)
	if len(errs) < 4 {
		t.Errorf("expected ≥4 errors, got %v", errs)
	}
}

func TestValidateInter_AddsFreqCheck(t *testing.T) {
	in := InterNeighbor{
		IntraNeighbor: IntraNeighbor{GnbID: 1, CellID: 1, PCI: 1, NeighborIP: "10.0.0.1"},
		Frequency:     -1,
	}
	if errs := ValidateInter(&in); len(errs) == 0 {
		t.Error("expected freq error when Frequency=-1")
	}
	in.Frequency = 1000
	if errs := ValidateInter(&in); len(errs) != 0 {
		t.Errorf("good freq produced %v", errs)
	}
}
