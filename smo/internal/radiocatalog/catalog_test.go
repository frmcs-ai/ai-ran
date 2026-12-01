// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package radiocatalog

import (
	"strings"
	"testing"
)

func validCatalog() Catalog {
	return Catalog{
		FR1: Range{
			ChannelBandwidthsMHz:     []int{5, 10, 20, 100},
			SSBSubcarrierSpacingsKHz: []int{15, 30},
		},
		FR2: Range{
			ChannelBandwidthsMHz:     []int{50, 100, 200, 400},
			SSBSubcarrierSpacingsKHz: []int{120, 240},
		},
		Bands: []Band{
			{
				Name:             "n78",
				Duplex:           "TDD",
				FrequencyRange:   "FR1",
				ChannelRasterKHz: 30,
				DLARFCNMin:       620000,
				DLARFCNMax:       653332,
				MatchPriority:    20,
			},
			{
				Name:           "n77",
				Duplex:         "TDD",
				FrequencyRange: "FR1",
				DLARFCNMin:     620000,
				DLARFCNMax:     680000,
				MatchPriority:  10,
			},
		},
	}
}

func TestValidateRejectsMissingCatalog(t *testing.T) {
	err := (Catalog{}).Validate()
	if err == nil {
		t.Fatal("missing catalog was accepted")
	}
	for _, want := range []string{
		"fr1.channel_bandwidths_mhz",
		"fr2.ssb_subcarrier_spacings_khz",
		"bands",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}

func TestValidateRejectsMalformedOptions(t *testing.T) {
	catalog := validCatalog()
	catalog.FR1.ChannelBandwidthsMHz = []int{20, 10}
	catalog.FR1.SSBSubcarrierSpacingsKHz = []int{15, 60}
	err := catalog.Validate()
	if err == nil {
		t.Fatal("malformed option lists were accepted")
	}
	for _, want := range []string{"strictly increasing", "60 is not applicable"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}

func TestValidateRejectsAmbiguousOverlap(t *testing.T) {
	catalog := validCatalog()
	catalog.Bands[1].MatchPriority = catalog.Bands[0].MatchPriority
	err := catalog.Validate()
	if err == nil || !strings.Contains(err.Error(), "ambiguously overlap") {
		t.Fatalf("ambiguous overlap was not rejected: %v", err)
	}
}

func TestValidateAcceptsExplicitOverlapPriority(t *testing.T) {
	catalog := validCatalog()
	if err := catalog.Validate(); err != nil {
		t.Fatalf("valid overlap policy: %v", err)
	}
	band, err := catalog.ResolveDLARFCN(632000)
	if err != nil {
		t.Fatalf("configured ARFCN did not resolve: %v", err)
	}
	if band.Name != "n78" {
		t.Fatalf("ResolveDLARFCN = %q, want higher-priority n78", band.Name)
	}
	if _, err := catalog.ResolveDLARFCN(700000); err == nil {
		t.Fatal("unconfigured ARFCN unexpectedly resolved without an error")
	}
}

func TestN78RejectsOffRasterARFCN(t *testing.T) {
	catalog := validCatalog()
	if _, err := catalog.ResolveDLARFCN(620001); err == nil || !strings.Contains(err.Error(), "n78 30 kHz raster") {
		t.Fatalf("off-raster n78 value was not rejected: %v", err)
	}
	if _, err := catalog.ResolveDLARFCN(620001); err == nil {
		t.Fatal("strict lookup accepted an off-raster n78 value")
	}
	band, err := catalog.ResolveDLARFCN(653332)
	if err != nil || band.Name != "n78" {
		t.Fatalf("last n78 raster point resolved as band=%q err=%v", band.Name, err)
	}
}

func TestValidatePinsN78ThirtyKHzRasterEndpoints(t *testing.T) {
	catalog := validCatalog()
	catalog.Bands[0].DLARFCNMax = 653333
	err := catalog.Validate()
	if err == nil || !strings.Contains(err.Error(), "dl_arfcn_max=653332") {
		t.Fatalf("stale n78 endpoint was not rejected: %v", err)
	}
}

func TestValidateRequiresExplicitN78RasterSelection(t *testing.T) {
	catalog := validCatalog()
	catalog.Bands[0].ChannelRasterKHz = 0
	err := catalog.Validate()
	if err == nil || !strings.Contains(err.Error(), "channel_raster_khz") {
		t.Fatalf("missing n78 raster selection was not rejected: %v", err)
	}
}

func TestValidateRejectsMalformedBand(t *testing.T) {
	catalog := validCatalog()
	catalog.Bands[0] = Band{
		Name:             "",
		Duplex:           "AUTO",
		FrequencyRange:   "FR3",
		ChannelRasterKHz: 30,
		DLARFCNMin:       10,
		DLARFCNMax:       9,
		MatchPriority:    0,
	}
	err := catalog.Validate()
	if err == nil {
		t.Fatal("malformed band was accepted")
	}
	for _, want := range []string{"name", "duplex", "frequency_range", "dl_arfcn_max", "match_priority"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}
