// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package cfgowner says which system is authoritative for a
// configuration parameter, and holds the invariants that keep the
// answer honest.
//
// The DU worked this out first: it had two configuration systems that
// never met, an O1 surface reading 3GPP NRM XML and a runtime booting
// from YAML, with nothing saying which owned what. The answer was
// "whichever one someone wired last".
//
// The CU has the same two systems and needed the same answer, so the
// rules live here rather than being written twice. Each node keeps its
// own registry -- a registry is a statement about one node's parameters
// and cannot be shared -- but there is one definition of what the
// owners MEAN and one set of checks that a registry is coherent.
//
// Ownership follows the standard, not convenience:
//
//	SMO      A checked-in 3GPP NRM YANG module exposes the parameter as
//	         a managed attribute. The SMO is the source of truth and a
//	         local file must not override
//	         it -- that is what makes the SMO's view of the network
//	         true rather than aspirational.
//
//	Local    the NRM does not model it. Deployment or implementation
//	         configuration, and the registry must say WHICH part of the
//	         standard leaves it to us.
//
//	Derived  computed from other parameters. Never configured directly,
//	         because a computed value with a second settable copy is the
//	         failure this whole arrangement exists to prevent.
//
// There is no built-in configuration tier. A spec-mandated constant is code,
// named and cited at its use site; every deployment or operator choice must
// be present in the owning SMO/local configuration. Missing values fail
// validation instead of selecting a reference profile or compiled fallback.
package cfgowner

import "fmt"

// Owner says which system is authoritative for a parameter.
type Owner int

const (
	// SMO is modelled in the 3GPP NRM and configured through O1.
	SMO Owner = iota
	// Local is not modelled by 3GPP; deployment or implementation
	// configuration.
	Local
	// Derived is computed and must not be set directly.
	Derived
)

func (o Owner) String() string {
	switch o {
	case SMO:
		return "SMO"
	case Local:
		return "local"
	case Derived:
		return "derived"
	}
	return "unknown"
}

// Param records one configuration parameter and who owns it.
type Param struct {
	Name string
	// NRMAttr is the 3GPP NRM attribute for an SMO-owned parameter, and
	// empty otherwise. Naming it here is what lets a test check that an
	// SMO-owned parameter really is modelled, rather than being asserted
	// to be: without an attribute no O1 write can reach it, and the
	// declaration is false.
	NRMAttr string
	Owner   Owner
	// Why records the reason for a Local or Derived owner. Without it,
	// "local" decays into "we did not get round to wiring it to SMO",
	// which is the confusion the registry exists to remove.
	Why string
}

// Validate returns every way a registry contradicts itself.
//
// Returned rather than logged so each node's tests can assert on it,
// and so a caller adding a parameter finds out at test time instead of
// discovering months later that an O1 write goes nowhere.
func Validate(reg []Param) []string {
	var bad []string
	seen := map[string]bool{}
	for _, p := range reg {
		if p.Name == "" {
			bad = append(bad, "a parameter has no name")
			continue
		}
		if seen[p.Name] {
			// Two entries for one parameter is two answers to the
			// question this registry exists to answer once.
			bad = append(bad, fmt.Sprintf("%s appears twice", p.Name))
		}
		seen[p.Name] = true

		switch p.Owner {
		case SMO:
			if p.NRMAttr == "" {
				bad = append(bad, fmt.Sprintf(
					"%s is SMO-owned but names no NRM attribute, so no O1 "+
						"write can reach it", p.Name))
			}
		case Local:
			if p.Why == "" {
				bad = append(bad, fmt.Sprintf(
					"%s is local but gives no reason; is it really not "+
						"modelled by the NRM, or merely unwired?", p.Name))
			}
			if p.NRMAttr != "" {
				bad = append(bad, fmt.Sprintf(
					"%s is local but names NRM attribute %q -- if the NRM "+
						"models it, the SMO is authoritative", p.Name, p.NRMAttr))
			}
		case Derived:
			if p.Why == "" {
				bad = append(bad, fmt.Sprintf(
					"%s is derived but does not say what from", p.Name))
			}
			if p.NRMAttr != "" {
				bad = append(bad, fmt.Sprintf(
					"%s is derived but names an NRM attribute", p.Name))
			}
		default:
			bad = append(bad, fmt.Sprintf("%s has an unknown owner", p.Name))
		}
	}
	return bad
}

// Filter returns the parameters with one owner.
func Filter(reg []Param, o Owner) []Param {
	var out []Param
	for _, p := range reg {
		if p.Owner == o {
			out = append(out, p)
		}
	}
	return out
}
