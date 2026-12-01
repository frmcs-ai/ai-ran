// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package sib

import "testing"

// A configuration field that the builder never reads is worse than a
// missing one: the YAML key exists, a deployment sets it, and nothing
// happens. T310 and defaultPagingCycle shipped in exactly that state --
// surfaced, defaulted, documented, and dead, because the substitution
// that was meant to wire the builder rewrote the reference default
// instead.
//
// A test that checked the DEFAULT value could not have caught it: the
// default was right. What distinguishes a wired field from a dead one
// is that CHANGING it changes the bytes, so that is what this asserts,
// for every field of SIB1 that a deployment can set.
func TestEverySIB1FieldChangesTheBroadcast(t *testing.T) {
	base, err := BuildSIB1(referenceCell(t))
	if err != nil {
		t.Fatalf("reference SIB1: %v", err)
	}

	// Each mutation must be a legal value that differs from the
	// default, so a byte-identical result means "not read", never
	// "same value".
	for _, tc := range []struct {
		name string
		set  func(*Config)
	}{
		{"t300", func(c *Config) { c.T300 = 4 }},
		{"t301", func(c *Config) { c.T301 = 4 }},
		{"t310", func(c *Config) { c.T310 = 4 }},
		{"n310", func(c *Config) { c.N310 = 3 }},
		{"t311", func(c *Config) { c.T311 = 2 }},
		{"n311", func(c *Config) { c.N311 = 1 }},
		{"t319", func(c *Config) { c.T319 = 4 }},
		{"time_alignment_timer", func(c *Config) { c.TimeAlignmentTimer = 5 }},
		{"default_paging_cycle", func(c *Config) { c.DefaultPagingCycle = 2 }},
		{"paging_ns", func(c *Config) { c.PagingNs = 1 }},
		{"ssb_periodicity", func(c *Config) { c.SSBPeriodicity = 3 }},
		{"searchspace_al4_candidates", func(c *Config) {
			c.SearchSpaceAL4Candidates = 1
		}},
		{"cell_reserved_for_operator_use", func(c *Config) {
			c.CellReservedForOperatorUse = 0
		}},
		{"bcch_modification_period_coeff", func(c *Config) {
			c.BCCHModificationPeriodCoeff = 1
		}},
		{"pucch_group_hopping", func(c *Config) { c.PucchGroupHopping = 1 }},
		{"pucch_resource_common", func(c *Config) { c.PucchResourceCommon = 2 }},
		{"pusch_k2", func(c *Config) {
			c.PUSCHTimeDomainAlloc = []TimeDomainAlloc{
				{MappingType: 0, StartSymbolAndLength: 27, K2: 7},
			}
		}},
		// ssb_per_rach_occasion is exactly the failure this test exists
		// for: declared, documented and defaulted, but BuildSIB1
		// emitted the `one` CHOICE arm unconditionally, so a deployment
		// asking for oneHalf was still given one. 2 is oneHalf against
		// the reference `one` (branch 3).
		{"ssb_per_rach_occasion", func(c *Config) { c.SsbPerRachOcc = 2 }},
		{"cb_preambles_per_ssb", func(c *Config) { c.CbPreamblesPerSSB = 15 }},
		{"total_number_of_ra_preambles", func(c *Config) {
			c.TotalNumberOfRAPreambles = 32
		}},
		{"pdsch_time_domain_allocations", func(c *Config) {
			c.PDSCHTimeDomainAlloc = []TimeDomainAlloc{
				{MappingType: 0, StartSymbolAndLength: 41},
			}
		}},
		{"pusch_time_domain_allocations", func(c *Config) {
			c.PUSCHTimeDomainAlloc = []TimeDomainAlloc{
				{MappingType: 1, StartSymbolAndLength: 40, K2: 3},
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := referenceCell(t)
			tc.set(&cfg)
			got, err := BuildSIB1(cfg)
			if err != nil {
				t.Fatalf("BuildSIB1: %v", err)
			}
			if string(got) == string(base) {
				t.Errorf("changing %s left SIB1 byte-identical: the field is "+
					"surfaced in configuration but the builder never reads "+
					"it, so setting it does nothing", tc.name)
			}
		})
	}
}

// The same guard for the radio overrides, which is the path an SMO
// write travels. ssb_period already reached the PHY through the
// CONFIG.request while SIB1 told every UE a fixed ms20, so this asserts
// the override actually lands in the broadcast.
func TestRadioOverridesReachTheBroadcast(t *testing.T) {
	base, err := BuildSIB1(referenceCell(t))
	if err != nil {
		t.Fatalf("reference SIB1: %v", err)
	}
	p := uint8(3) // ms40, against the ms20 default
	cfg := referenceCell(t).ApplyRadio(RadioOverrides{SSBPeriod: &p})
	if cfg.SSBPeriodicity != 3 {
		t.Fatalf("ApplyRadio did not carry ssb_period into the SIB1 "+
			"configuration: got %d, want 3", cfg.SSBPeriodicity)
	}
	got, err := BuildSIB1(cfg)
	if err != nil {
		t.Fatalf("BuildSIB1: %v", err)
	}
	if string(got) == string(base) {
		t.Error("ssb_period changed the PHY but not the broadcast: the UE " +
			"is still told the reference periodicity")
	}
}
