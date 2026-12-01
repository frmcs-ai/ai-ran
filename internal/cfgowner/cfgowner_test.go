// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package cfgowner

import "testing"

// The invariants are the whole point of this package, so they are worth
// testing directly rather than only through a node's registry: a rule
// that silently stops firing would let both registries drift at once.
func TestValidateCatchesEachContradiction(t *testing.T) {
	cases := []struct {
		name string
		p    Param
		want string
	}{
		{"SMO without an attribute",
			Param{Name: "a", Owner: SMO},
			"names no NRM attribute"},
		{"local without a reason",
			Param{Name: "b", Owner: Local},
			"gives no reason"},
		{"local claiming an attribute",
			Param{Name: "c", Owner: Local, Why: "x", NRMAttr: "NRPCI"},
			"if the NRM models it"},
		{"derived without a source",
			Param{Name: "d", Owner: Derived},
			"does not say what from"},
		{"derived claiming an attribute",
			Param{Name: "e", Owner: Derived, Why: "x", NRMAttr: "NRPCI"},
			"names an NRM attribute"},
		{"nameless",
			Param{Owner: Local, Why: "x"},
			"has no name"},
	}
	for _, c := range cases {
		got := Validate([]Param{c.p})
		if len(got) == 0 {
			t.Errorf("%s: accepted, should have been reported", c.name)
			continue
		}
		if !contains(got, c.want) {
			t.Errorf("%s: reported %q, expected something about %q",
				c.name, got, c.want)
		}
	}
}

// Two entries for one parameter is two answers to the question the
// registry exists to answer once.
func TestValidateCatchesDuplicates(t *testing.T) {
	reg := []Param{
		{Name: "same", Owner: Local, Why: "TS x"},
		{Name: "same", Owner: Derived, Why: "computed"},
	}
	if !contains(Validate(reg), "appears twice") {
		t.Error("a duplicated parameter was accepted")
	}
}

// A coherent registry must produce nothing, or the checks above would
// pass by reporting everything.
func TestValidateAcceptsACoherentRegistry(t *testing.T) {
	reg := []Param{
		{Name: "pci", Owner: SMO, NRMAttr: "NRPCI"},
		{Name: "prach", Owner: Local, Why: "RACH-ConfigCommon (38.331)"},
		{Name: "k1", Owner: Derived, Why: "38.214 Table 5.3-1"},
	}
	if bad := Validate(reg); len(bad) != 0 {
		t.Errorf("coherent registry rejected: %q", bad)
	}
}

func TestFilterSelectsOneOwner(t *testing.T) {
	reg := []Param{
		{Name: "a", Owner: SMO, NRMAttr: "X"},
		{Name: "b", Owner: Local, Why: "y"},
		{Name: "c", Owner: SMO, NRMAttr: "Z"},
	}
	if got := Filter(reg, SMO); len(got) != 2 {
		t.Errorf("Filter(SMO) returned %d, want 2", len(got))
	}
	if got := Filter(reg, Derived); len(got) != 0 {
		t.Errorf("Filter(Derived) returned %d, want 0", len(got))
	}
}

func contains(msgs []string, want string) bool {
	for _, m := range msgs {
		for i := 0; i+len(want) <= len(m); i++ {
			if m[i:i+len(want)] == want {
				return true
			}
		}
	}
	return false
}
