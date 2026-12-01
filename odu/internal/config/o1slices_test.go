// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"strings"
	"testing"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
)

type sliceEntry struct {
	id       string
	resource o1nrm.E_X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType
	max      uint8
	min, ded *uint8
	sst      uint8
	sd       *string
}

func u8(v uint8) *uint8    { return &v }
func str(v string) *string { return &v }

func cellWithRatios(entries ...sliceEntry) *nrmCell {
	cell := &nrmCell{RRMPolicyRatio: map[string]*o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRatio{}}
	for _, e := range entries {
		e := e
		member := &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRatio_Attributes_RRMPolicyMemberList{
			Mcc: str("404"), Mnc: str("10"), Sst: u8(e.sst), Sd: e.sd,
		}
		if member.Sd == nil {
			member.Sd = str("")
		}
		key := o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRatio_Attributes_RRMPolicyMemberList_Key{
			Mcc: "404", Mnc: "10", Sd: *member.Sd, Sst: e.sst,
		}
		cell.RRMPolicyRatio[e.id] = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRatio{
			Id: str(e.id),
			Attributes: &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRatio_Attributes{
				ResourceType: e.resource, RRMPolicyMaxRatio: u8(e.max), RRMPolicyMinRatio: e.min, RRMPolicyDedicatedRatio: e.ded,
				RRMPolicyMemberList: map[o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRatio_Attributes_RRMPolicyMemberList_Key]*o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_RRMPolicyRatio_Attributes_RRMPolicyMemberList{key: member},
			},
		}
	}
	return cell
}

const (
	rtPRB   = o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType_PRB
	rtPRBDL = o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType_PRB_DL
	rtPRBUL = o1nrm.X3GppCommonManagedElement_ManagedElement_GNBCUCPFunction_NRCellCU_RRMPolicyRatio_Attributes_ResourceType_PRB_UL
)

// The scheduler's slice policy from the NRCellDU's RRMPolicyRatio entries:
// PRB sets both directions, PRB_DL / PRB_UL one each, the min and dedicated
// ratios ride along (YANG defaults 0), and the admission PRB ceiling still
// comes from the PRB entries only.
func TestRRMPolicyRatioPRBEntriesReachTheScheduler(t *testing.T) {
	cfg := &Config{}
	cfg.Cell.PRBCeiling = 200
	cell := cellWithRatios(
		sliceEntry{id: "embb", resource: rtPRB, max: 60, min: u8(30), ded: u8(10), sst: 1, sd: str("000001")},
		sliceEntry{id: "urllc-dl", resource: rtPRBDL, max: 40, min: u8(20), sst: 2},
		sliceEntry{id: "urllc-ul", resource: rtPRBUL, max: 50, sst: 2},
	)
	if err := applySliceBudgets(cfg, cell); err != nil {
		t.Fatalf("applySliceBudgets: %v", err)
	}
	got := cfg.SliceAdmission.SchedulerSlices
	if len(got) != 2 {
		t.Fatalf("SchedulerSlices = %+v, want 2 entries", got)
	}
	embb, urllc := got[0], got[1]
	if embb.SST != 1 || embb.SD == nil || *embb.SD != 1 || embb.DLMaxPct != 60 || embb.DLMinPct != 30 || embb.DLDedicatedPct != 10 ||
		embb.ULMaxPct != 60 || embb.ULMinPct != 30 || embb.ULDedicatedPct != 10 {
		t.Errorf("PRB entry: %+v", embb)
	}
	if urllc.SST != 2 || urllc.SD != nil || urllc.DLMaxPct != 40 || urllc.DLMinPct != 20 || urllc.DLDedicatedPct != 0 ||
		urllc.ULMaxPct != 50 || urllc.ULMinPct != 0 || urllc.ULDedicatedPct != 0 {
		t.Errorf("PRB_DL + PRB_UL entries: %+v", urllc)
	}
	// admission: only the PRB entry sets a ceiling (60% of 200)
	if b := cfg.SliceAdmission.SliceBudgets; len(b) != 2 || b[0].PRBCeiling.Mode != "limited" || b[0].PRBCeiling.Value != 120 ||
		b[1].PRBCeiling.Mode != "unlimited" {
		t.Errorf("admission budgets: %+v", b)
	}
}

func TestRRMPolicyRatioRefusesWhatTheYANGForbids(t *testing.T) {
	for name, entries := range map[string][]sliceEntry{
		"dedicated above min":  {{id: "a", resource: rtPRB, max: 100, min: u8(20), ded: u8(30), sst: 1}},
		"min above max":        {{id: "a", resource: rtPRB, max: 40, min: u8(50), sst: 1}},
		"min ratios above 100": {{id: "a", resource: rtPRB, max: 100, min: u8(60), sst: 1}, {id: "b", resource: rtPRB, max: 100, min: u8(50), sst: 2}},
		"two DL policies":      {{id: "a", resource: rtPRB, max: 50, sst: 1}, {id: "b", resource: rtPRBDL, max: 40, sst: 1}},
		"ratio above 100":      {{id: "a", resource: rtPRBDL, max: 101, sst: 1}},
	} {
		cfg := &Config{}
		cfg.Cell.PRBCeiling = 100
		if err := applySliceBudgets(cfg, cellWithRatios(entries...)); err == nil {
			t.Errorf("%s: accepted", name)
		} else if !strings.Contains(err.Error(), "RRMPolicyRatio") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
