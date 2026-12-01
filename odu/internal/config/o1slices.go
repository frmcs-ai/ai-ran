// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
)

type nrmRRMPolicyRatio = o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRatio

// applySliceBudgets derives the per-slice admission budgets from the
// RRMPolicyRatio entries of the NRCellDU (TS 28.541 clause 4.3.44): for
// each S-NSSAI in rRMPolicyMemberList, the entry's resourceType selects
// the budget dimension (RRC → UEs, DRB → DRBs, PRB → PRBs) and
// rRMPolicyMaxRatio is the share of the mmtCellCapacity ceiling. A
// dimension no entry covers is unlimited for that slice.
//
// The PRB entries also reach the scheduler (cfg.SliceAdmission.
// SchedulerSlices): resourceType PRB sets both directions, PRB_DL and
// PRB_UL one each, with all three ratios (max = the slice's ceiling of
// the slot's PRBs, min = its prioritized floor, dedicated = its reserved
// floor; local _3gpp-nr-nrm-rrmpolicy.yang descriptions). Admission keeps
// one PRB ceiling per slice, from the PRB entries only.
func applySliceBudgets(cfg *Config, cell *nrmCell) error {
	type key struct {
		sst uint8
		sd  *uint32
		id  string
	}
	budgets := map[string]*RRMSliceBudgetConfig{}
	sched := map[string]*SchedulerSliceConfig{}
	var order []string
	ids := make([]string, 0, len(cell.RRMPolicyRatio))
	for id := range cell.RRMPolicyRatio {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		pr := cell.RRMPolicyRatio[id]
		if pr == nil || pr.Attributes == nil {
			return fmt.Errorf("RRMPolicyRatio %q has no attributes", id)
		}
		a := pr.Attributes
		if a.RRMPolicyMaxRatio == nil {
			return fmt.Errorf("RRMPolicyRatio %q carries no rRMPolicyMaxRatio", id)
		}
		if *a.RRMPolicyMaxRatio > 100 {
			return fmt.Errorf("RRMPolicyRatio %q rRMPolicyMaxRatio=%d exceeds 100", id, *a.RRMPolicyMaxRatio)
		}
		var capacity int64
		var dimension func(b *RRMSliceBudgetConfig) *RRMSliceLimitConfig
		dl, ul := false, false // the scheduler directions this entry sets
		switch a.ResourceType {
		case o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType_RRC:
			capacity = int64(cfg.Cell.MaxUEs)
			dimension = func(b *RRMSliceBudgetConfig) *RRMSliceLimitConfig { return &b.MaxUEs }
		case o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType_DRB:
			capacity = int64(cfg.Cell.DRBBudget)
			dimension = func(b *RRMSliceBudgetConfig) *RRMSliceLimitConfig { return &b.DRBBudget }
		case o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType_PRB:
			capacity = int64(cfg.Cell.PRBCeiling)
			dimension = func(b *RRMSliceBudgetConfig) *RRMSliceLimitConfig { return &b.PRBCeiling }
			dl, ul = true, true
		case o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType_PRB_DL:
			dl = true
		case o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType_PRB_UL:
			ul = true
		default:
			return fmt.Errorf("RRMPolicyRatio %q resourceType %v is not RRC, DRB, PRB, PRB_DL or PRB_UL", id, a.ResourceType)
		}
		// The YANG defaults: rRMPolicyMinRatio 0, rRMPolicyDedicatedRatio 0.
		minRatio, dedRatio := uint8(0), uint8(0)
		if a.RRMPolicyMinRatio != nil {
			minRatio = *a.RRMPolicyMinRatio
		}
		if a.RRMPolicyDedicatedRatio != nil {
			dedRatio = *a.RRMPolicyDedicatedRatio
		}
		if minRatio > 100 || dedRatio > 100 {
			return fmt.Errorf("RRMPolicyRatio %q rRMPolicyMinRatio=%d / rRMPolicyDedicatedRatio=%d exceed 100", id, minRatio, dedRatio)
		}
		if dedRatio > minRatio || minRatio > *a.RRMPolicyMaxRatio {
			return fmt.Errorf("RRMPolicyRatio %q: dedicated %d <= min %d <= max %d does not hold (the minimum includes the dedicated share, the maximum the minimum)",
				id, dedRatio, minRatio, *a.RRMPolicyMaxRatio)
		}
		if len(a.RRMPolicyMemberList) == 0 {
			return fmt.Errorf("RRMPolicyRatio %q names no rRMPolicyMemberList S-NSSAI", id)
		}
		for _, m := range a.RRMPolicyMemberList {
			if m == nil || m.Sst == nil {
				return fmt.Errorf("RRMPolicyRatio %q member carries no sst", id)
			}
			var sd *uint32
			sdKey := "absent"
			if m.Sd != nil && *m.Sd != "" {
				v, err := strconv.ParseUint(strings.ReplaceAll(*m.Sd, ":", ""), 16, 32)
				if err != nil || v > 0xFFFFFF {
					return fmt.Errorf("RRMPolicyRatio %q member sd %q is not a 24-bit hex SD", id, *m.Sd)
				}
				sd32 := uint32(v)
				sd = &sd32
				sdKey = fmt.Sprintf("%06X", sd32)
			}
			k := fmt.Sprintf("%d/%s", *m.Sst, sdKey)
			b, ok := budgets[k]
			if !ok {
				b = &RRMSliceBudgetConfig{SST: *m.Sst, SD: sd, RRMSliceLimitsConfig: RRMSliceLimitsConfig{
					MaxUEs:     RRMSliceLimitConfig{Mode: "unlimited"},
					DRBBudget:  RRMSliceLimitConfig{Mode: "unlimited"},
					PRBCeiling: RRMSliceLimitConfig{Mode: "unlimited"},
				}}
				budgets[k] = b
				order = append(order, k)
			}
			if dimension != nil {
				lim := dimension(b)
				if lim.Mode == "limited" {
					return fmt.Errorf("RRMPolicyRatio %q: S-NSSAI %s already has a %v budget from another entry", id, k, a.ResourceType)
				}
				*lim = RRMSliceLimitConfig{Mode: "limited", Value: int64(*a.RRMPolicyMaxRatio) * capacity / 100}
			}
			if dl || ul {
				sc, ok := sched[k]
				if !ok {
					// A direction no entry sets keeps the YANG defaults: max 100, min 0, dedicated 0.
					sc = &SchedulerSliceConfig{SST: *m.Sst, SD: sd, DLMaxPct: 100, ULMaxPct: 100}
					sched[k] = sc
				}
				if dl {
					if sc.DLMaxPct != 100 || sc.DLMinPct != 0 || sc.DLDedicatedPct != 0 {
						return fmt.Errorf("RRMPolicyRatio %q: S-NSSAI %s already has a downlink PRB policy from another entry", id, k)
					}
					sc.DLMaxPct, sc.DLMinPct, sc.DLDedicatedPct = *a.RRMPolicyMaxRatio, minRatio, dedRatio
				}
				if ul {
					if sc.ULMaxPct != 100 || sc.ULMinPct != 0 || sc.ULDedicatedPct != 0 {
						return fmt.Errorf("RRMPolicyRatio %q: S-NSSAI %s already has an uplink PRB policy from another entry", id, k)
					}
					sc.ULMaxPct, sc.ULMinPct, sc.ULDedicatedPct = *a.RRMPolicyMaxRatio, minRatio, dedRatio
				}
			}
		}
	}
	cfg.SliceAdmission.SliceBudgets = nil
	cfg.SliceAdmission.SchedulerSlices = nil
	sumMin, sumDed := [2]int{}, [2]int{}
	for _, k := range order {
		cfg.SliceAdmission.SliceBudgets = append(cfg.SliceAdmission.SliceBudgets, *budgets[k])
		if sc, ok := sched[k]; ok {
			cfg.SliceAdmission.SchedulerSlices = append(cfg.SliceAdmission.SchedulerSlices, *sc)
			sumMin[0] += int(sc.DLMinPct)
			sumMin[1] += int(sc.ULMinPct)
			sumDed[0] += int(sc.DLDedicatedPct)
			sumDed[1] += int(sc.ULDedicatedPct)
		}
	}
	// "The sum of the rRMPolicyMinRatio values assigned to all RRM
	// PolicyRatio(s) name-contained by same ManagedEntity shall be less or
	// equal 100"; the same for rRMPolicyDedicatedRatio.
	for d, name := range []string{"downlink", "uplink"} {
		if sumMin[d] > 100 || sumDed[d] > 100 {
			return fmt.Errorf("RRMPolicyRatio entries: %s rRMPolicyMinRatio values sum to %d and rRMPolicyDedicatedRatio to %d; each sum must be at most 100",
				name, sumMin[d], sumDed[d])
		}
	}
	return nil
}

var _ = nrmRRMPolicyRatio{}

// applySliceRBAlloc gives the scheduler's slices the O-RAN RRMPolicyRBAlloc
// segments of the NRCellDU (o-ran-o1-odu-rballoc: "the resource segment
// defined as the combination of starting position of common resource block
// (CRB) allocation and number of physical resource blocks"). startCellRBAlloc
// is "the offset in common resource blocks to common resource block 0", so
// the carrier PRB is it less offsetToCarrier; numberOfPRBs, absent, runs to
// the carrier's end ("allowedValues:1 to N_grid_size-startCellRBAlloc"). A
// member without a PRB RRMPolicyRatio entry gets one with the YANG default
// ratios (100, 0, 0). One segment per S-NSSAI and direction.
func applySliceRBAlloc(cfg *Config, cell *nrmCell, offsetToCarrier int64, gridDL, gridUL uint16) error {
	ids := make([]string, 0, len(cell.RRMPolicyRBAlloc))
	for id := range cell.RRMPolicyRBAlloc {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		ra := cell.RRMPolicyRBAlloc[id]
		if ra == nil || ra.Attributes == nil || ra.Attributes.StartCellRBAlloc == nil {
			return fmt.Errorf("RRMPolicyRBAlloc %q carries no startCellRBAlloc", id)
		}
		a := ra.Attributes
		dl, ul := true, true // the YANG default direction BIDIRECTION
		switch a.Direction {
		case o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRBAlloc_Attributes_Direction_DL:
			ul = false
		case o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRBAlloc_Attributes_Direction_UL:
			dl = false
		}
		first := int64(*a.StartCellRBAlloc) - offsetToCarrier
		if len(a.RRMPolicyMemberList) == 0 {
			return fmt.Errorf("RRMPolicyRBAlloc %q names no rRMPolicyMemberList S-NSSAI", id)
		}
		for _, m := range a.RRMPolicyMemberList {
			if m == nil || m.Sst == nil {
				return fmt.Errorf("RRMPolicyRBAlloc %q member carries no sst", id)
			}
			var sd *uint32
			if m.Sd != nil && *m.Sd != "" {
				v, err := strconv.ParseUint(strings.ReplaceAll(*m.Sd, ":", ""), 16, 32)
				if err != nil || v > 0xFFFFFF {
					return fmt.Errorf("RRMPolicyRBAlloc %q member sd %q is not a 24-bit hex SD", id, *m.Sd)
				}
				sd32 := uint32(v)
				sd = &sd32
			}
			sc := sliceEntryFor(cfg, *m.Sst, sd)
			for _, d := range []struct {
				on         bool
				grid       uint16
				start, cnt *uint16
				name       string
			}{{dl, gridDL, &sc.DLRBStart, &sc.DLRBCount, "downlink"}, {ul, gridUL, &sc.ULRBStart, &sc.ULRBCount, "uplink"}} {
				if !d.on {
					continue
				}
				count := int64(d.grid) - first
				if a.NumberOfPRBs != nil {
					count = int64(*a.NumberOfPRBs)
				}
				if first < 0 || count < 1 || first+count > int64(d.grid) {
					return fmt.Errorf("RRMPolicyRBAlloc %q: CRB %d, %d PRBs is not inside the %s carrier (CRBs %d..%d)",
						id, *a.StartCellRBAlloc, count, d.name, offsetToCarrier, offsetToCarrier+int64(d.grid)-1)
				}
				if *d.cnt != 0 {
					return fmt.Errorf("RRMPolicyRBAlloc %q: S-NSSAI %d/%v already has a %s segment", id, *m.Sst, sd, d.name)
				}
				*d.start, *d.cnt = uint16(first), uint16(count)
			}
		}
	}
	return nil
}

// sliceEntryFor is the scheduler slice entry of an S-NSSAI, added with the
// YANG default ratios when no RRMPolicyRatio PRB entry made one.
func sliceEntryFor(cfg *Config, sst uint8, sd *uint32) *SchedulerSliceConfig {
	for i := range cfg.SliceAdmission.SchedulerSlices {
		e := &cfg.SliceAdmission.SchedulerSlices[i]
		if e.SST == sst && (e.SD == nil) == (sd == nil) && (sd == nil || *e.SD == *sd) {
			return e
		}
	}
	cfg.SliceAdmission.SchedulerSlices = append(cfg.SliceAdmission.SchedulerSlices,
		SchedulerSliceConfig{SST: sst, SD: sd, DLMaxPct: 100, ULMaxPct: 100})
	return &cfg.SliceAdmission.SchedulerSlices[len(cfg.SliceAdmission.SchedulerSlices)-1]
}
