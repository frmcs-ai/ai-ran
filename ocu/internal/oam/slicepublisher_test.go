// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"strings"
	"testing"
	"time"

	slicepkg "github.com/mmt/mmt-studio-gnb/libs/slice"
)

// TestBuildVESSliceMeasurement_Shape: verify the VES event envelope
// matches the v7 collector contract (domain + event header + per-
// slice additionalMeasurements).
func TestBuildVESSliceMeasurement_Shape(t *testing.T) {
	sn := slicepkg.Snapshot{
		Key:    slicepkg.Key{SST: slicepkg.SSTURLLC, SD: 0x000001, SDPresent: true},
		Budget: slicepkg.Budget{MaxUEs: 100, MaxBearers: 200, MaxFlows: 500},
		UEs:    37, Bearers: 80, Flows: 120, PRBsUsed: 42,
	}
	ev := buildVESSliceMeasurement("ocu1", "ocuSliceMeasurement", 30*time.Second, sn)

	event, ok := ev["event"].(map[string]any)
	if !ok {
		t.Fatal("event envelope missing")
	}
	hdr, ok := event["commonEventHeader"].(map[string]any)
	if !ok {
		t.Fatal("commonEventHeader missing")
	}
	if hdr["domain"] != "measurement" {
		t.Errorf("domain: got %v, want measurement", hdr["domain"])
	}
	if hdr["sourceName"] != "ocu1" {
		t.Errorf("sourceName: got %v, want ocu1", hdr["sourceName"])
	}
	// eventId should include the per-slice key so SMO can dedupe.
	if eid, ok := hdr["eventId"].(string); !ok || !strings.Contains(eid, "sst-2") {
		t.Errorf("eventId missing slice key: got %v", hdr["eventId"])
	}
	mf, ok := event["measurementFields"].(map[string]any)
	if !ok {
		t.Fatal("measurementFields missing")
	}
	addl, ok := mf["additionalMeasurements"].([]map[string]any)
	if !ok {
		t.Fatalf("additionalMeasurements wrong type: %T", mf["additionalMeasurements"])
	}
	// Check that the 7 standard rows are present.
	wantNames := map[string]bool{
		"UEs": true, "UEsMax": true, "Bearers": true, "BearersMax": true,
		"Flows": true, "FlowsMax": true, "PRBsUsed": true,
	}
	for _, m := range addl {
		delete(wantNames, m["name"].(string))
	}
	if len(wantNames) != 0 {
		t.Errorf("missing measurements: %v", wantNames)
	}
	// additionalFields should carry the slice SST+SD breakdown.
	af, ok := mf["additionalFields"].(map[string]any)
	if !ok {
		t.Fatal("additionalFields missing")
	}
	if af["sliceSST"] != slicepkg.SSTURLLC {
		t.Errorf("sliceSST: got %v, want %d", af["sliceSST"], slicepkg.SSTURLLC)
	}
}
