// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/smo/internal/radiocatalog"
)

func testRadioCatalog() radiocatalog.Catalog {
	return radiocatalog.Catalog{
		FR1: radiocatalog.Range{
			ChannelBandwidthsMHz:     []int{5, 10, 15, 20, 25, 30, 40, 50, 60, 70, 80, 90, 100},
			SSBSubcarrierSpacingsKHz: []int{15, 30},
		},
		FR2: radiocatalog.Range{
			ChannelBandwidthsMHz:     []int{50, 100, 200, 400},
			SSBSubcarrierSpacingsKHz: []int{120, 240},
		},
		Bands: []radiocatalog.Band{
			{Name: "n78", Duplex: "TDD", FrequencyRange: "FR1", ChannelRasterKHz: 30, DLARFCNMin: 620000, DLARFCNMax: 653332, MatchPriority: 30},
			{Name: "n79", Duplex: "TDD", FrequencyRange: "FR1", DLARFCNMin: 693334, DLARFCNMax: 733333, MatchPriority: 20},
			{Name: "n1", Duplex: "FDD", FrequencyRange: "FR1", DLARFCNMin: 422000, DLARFCNMax: 434000, MatchPriority: 10},
		},
	}
}

func buildTestCellEditPatch(
	meID, function, funcID, cellID string,
	vals cellEditValues,
) (string, error) {
	return buildCellEditPatch(
		meID,
		function,
		funcID,
		cellID,
		"632000",
		testRadioCatalog(),
		vals,
	)
}

func TestBuildCellEditPatch_HappyPath(t *testing.T) {
	vals := cellEditValues{
		UserLabel:    "Sector 1 — upgraded",
		UserLabelSet: true,
		AdminState:   "LOCKED",
		NRPCI:        "200",
		ArfcnDL:      "640000",
		ArfcnUL:      "640000",
	}
	got, err := buildTestCellEditPatch("odu1", "GNBDUFunction", "1", "NRCellDU-1", vals)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(got), &parsed); err != nil {
		t.Fatalf("patch is not valid JSON: %v\n%s", err, got)
	}
	for _, want := range []string{
		"_3gpp-common-managed-element:ManagedElement",
		"_3gpp-nr-nrm-gnbdufunction:GNBDUFunction",
		"_3gpp-nr-nrm-nrcelldu:NRCellDU",
		"_3gpp-nr-nrm-nrcelldu:attributes",
		"\"odu1\"",
		"\"NRCellDU-1\"",
		"\"LOCKED\"",
		"\"nRPCI\": 200",
		"640000",
		"Sector 1",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("patch missing %q\n--- patch ---\n%s", want, got)
		}
	}
}

func TestBuildCellEditPatch_RejectsOutOfRangePCI(t *testing.T) {
	_, err := buildTestCellEditPatch("odu1", "GNBDUFunction", "1", "c", cellEditValues{NRPCI: "1008"})
	if err == nil {
		t.Fatal("PCI > 1007 should fail")
	}
	_, err = buildTestCellEditPatch("odu1", "GNBDUFunction", "1", "c", cellEditValues{NRPCI: "-1"})
	if err == nil {
		t.Fatal("PCI < 0 should fail")
	}
}

func TestBuildCellEditPatch_RequiresAtLeastOneField(t *testing.T) {
	_, err := buildTestCellEditPatch("odu1", "GNBDUFunction", "1", "c", cellEditValues{})
	if err == nil {
		t.Fatal("empty form should fail with a clear error")
	}
}

func TestBuildCellEditPatch_CUCPRouting(t *testing.T) {
	got, err := buildTestCellEditPatch("ocu1", "GNBCUCPFunction", "1", "NRCellCU-2", cellEditValues{
		UserLabel: "edited", UserLabelSet: true,
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(got, "_3gpp-nr-nrm-gnbcucpfunction:GNBCUCPFunction") {
		t.Errorf("CUCP module missing:\n%s", got)
	}
	if !strings.Contains(got, "_3gpp-nr-nrm-nrcellcu:NRCellCU") {
		t.Errorf("NRCellCU module missing:\n%s", got)
	}
}

func TestBuildCellEditPatch_RejectsUnknownFunction(t *testing.T) {
	_, err := buildTestCellEditPatch("ocu1", "GNBCUUPFunction", "1", "c", cellEditValues{
		UserLabel: "edited", UserLabelSet: true,
	})
	if err == nil {
		t.Fatal("GNBCUUPFunction has no NRCell* — should be rejected")
	}
}

func TestBuildCellEditPatch_RejectsBadSCS(t *testing.T) {
	for _, scs := range []string{"45", "60"} {
		_, err := buildTestCellEditPatch("odu1", "GNBDUFunction", "1", "c", cellEditValues{
			SsbSubCarrierSpacing: scs,
		})
		if err == nil {
			t.Fatalf("SCS %s must be rejected by the configured FR1 policy", scs)
		}
	}
}

func TestBuildCellEditPatch_RejectsBWNotInConfiguredRange(t *testing.T) {
	_, err := buildTestCellEditPatch("odu1", "GNBDUFunction", "1", "c", cellEditValues{
		BSChannelBwDL: "200",
	})
	if err == nil {
		t.Fatal("BW=200 is not in the configured FR1 options")
	}
	_, err = buildTestCellEditPatch("odu1", "GNBDUFunction", "1", "c", cellEditValues{
		BSChannelBwDL: "100",
	})
	if err != nil {
		t.Errorf("configured BW=100 was rejected: %v", err)
	}
}

func TestBuildCellEditPatch_RejectsUncataloguedDLARFCN(t *testing.T) {
	_, err := buildTestCellEditPatch("odu1", "GNBDUFunction", "1", "c", cellEditValues{ArfcnDL: "1"})
	if err == nil || !strings.Contains(err.Error(), "radio_catalog.bands") {
		t.Fatalf("uncatalogued arfcnDL was not rejected: %v", err)
	}
}

func TestBuildCellEditPatchRejectsOffRasterN78AndUnequalTDD(t *testing.T) {
	_, err := buildTestCellEditPatch("odu1", "GNBDUFunction", "1", "c", cellEditValues{ArfcnDL: "620001"})
	if err == nil || !strings.Contains(err.Error(), "n78 30 kHz raster") {
		t.Fatalf("off-raster n78 cell edit was not rejected: %v", err)
	}
	_, err = buildTestCellEditPatch("odu1", "GNBDUFunction", "1", "c", cellEditValues{
		ArfcnDL: "640572", ArfcnUL: "640574",
	})
	if err == nil || !strings.Contains(err.Error(), "requires equal arfcnDL and arfcnUL") {
		t.Fatalf("unequal n78 TDD edit was not rejected: %v", err)
	}
}

func TestBuildCellEditPatchRejectsARFCNOutsideGlobalRaster(t *testing.T) {
	for _, vals := range []cellEditValues{
		{ArfcnUL: "3279166"},
		{SsbFrequency: "3279166"},
	} {
		if _, err := buildTestCellEditPatch("odu1", "GNBDUFunction", "1", "c", vals); err == nil || !strings.Contains(err.Error(), "5.4.2.1") {
			t.Fatalf("out-of-range NR-ARFCN edit was not rejected: %v", err)
		}
	}
}

func TestDeriveBand_KnownBands(t *testing.T) {
	cases := []struct{ arfcn, want, duplex string }{
		{"632000", "n78", "TDD"},
		{"700000", "n79", "TDD"},
		{"426000", "n1", "FDD"},
		{"0", "", ""},
	}
	for _, c := range cases {
		b, d := deriveBand(testRadioCatalog(), c.arfcn)
		if b != c.want || d != c.duplex {
			t.Errorf("deriveBand(%s) = (%q,%q), want (%q,%q)", c.arfcn, b, d, c.want, c.duplex)
		}
	}
}

func TestDeriveBandDoesNotInferUnconfiguredDuplex(t *testing.T) {
	band, duplex := deriveBand(testRadioCatalog(), "500000")
	if band != "" || duplex != "" {
		t.Fatalf("unconfigured ARFCN inferred (%q, %q)", band, duplex)
	}
}

func TestBuildCellSliceListPatch_HappyPath(t *testing.T) {
	got, err := buildCellSliceListPatch("odu1", "GNBDUFunction", "1", "NRCellDU-1", []slicePLMN{
		{MCC: "404", MNC: "10", SST: "1", SD: "FF:FF:FF"},
		{MCC: "404", MNC: "10", SST: "2", SD: "00:00:01"},
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(got, "pLMNInfoList") {
		t.Errorf("missing list key:\n%s", got)
	}
	if !strings.Contains(got, "FF:FF:FF") || !strings.Contains(got, "00:00:01") {
		t.Errorf("SDs missing:\n%s", got)
	}
	if !strings.Contains(got, "\"sst\": 1") || !strings.Contains(got, "\"sst\": 2") {
		t.Errorf("ssts missing:\n%s", got)
	}
}

func TestBuildCellSliceListPatch_RejectsBadInputs(t *testing.T) {
	cases := []slicePLMN{
		{MCC: "4", MNC: "10", SST: "1"},             // MCC < 2 digits
		{MCC: "404", MNC: "1", SST: "1"},            // MNC < 2 digits
		{MCC: "404", MNC: "10", SST: "300"},         // SST > 255
		{MCC: "404", MNC: "10", SST: "1", SD: "ff"}, // SD wrong length
	}
	for i, c := range cases {
		if _, err := buildCellSliceListPatch("odu1", "GNBDUFunction", "1", "c", []slicePLMN{c}); err == nil {
			t.Errorf("case %d: %+v should have been rejected", i, c)
		}
	}
}

func TestBuildCellSliceListPatch_RejectsEmptyRequiredList(t *testing.T) {
	if _, err := buildCellSliceListPatch("odu1", "GNBDUFunction", "1", "c", nil); err == nil {
		t.Fatal("empty pLMNInfoList was accepted despite YANG min-elements 1")
	}
}
