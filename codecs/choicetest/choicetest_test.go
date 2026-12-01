// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package choicetest holds regression tests for the asn1go inline-
// CHOICE fix: types whose choice fields were previously unencodable
// interface{} (E2SM-LLC IndicationHeader, RRC MeasConfig) now
// round-trip through the hoisted named CHOICE structs. Lives outside
// codecs/gen/ so `make gen-*` (which wipes generated dirs) can't
// delete it.
package choicetest

import (
	"testing"

	llc "github.com/mmt/mmt-studio-gnb/codecs/gen/e2sm-llc"
	"github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// TestLLCIndicationHeaderRoundTrip — E2SM-LLC IndicationHeader
// (RicIndicationHeaderFormats was interface{} before Phase 48).
func TestLLCIndicationHeaderRoundTrip(t *testing.T) {
	trig := llc.RICEventTriggerConditionID(7)
	h := llc.E2SMLLCIndicationHeader{
		RicIndicationHeaderFormats: llc.E2SMLLCIndicationHeaderRicIndicationHeaderFormats{
			Present: llc.E2SMLLCIndicationHeaderRicIndicationHeaderFormatsPresentIndicationHeaderFormat1,
			IndicationHeaderFormat1: &llc.E2SMLLCIndicationHeaderFormat1{
				RicEventTriggerConditionID: &trig,
			},
		},
	}
	b, err := h.MarshalAPER()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back llc.E2SMLLCIndicationHeader
	if err := back.UnmarshalAPER(b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	got := back.RicIndicationHeaderFormats
	if got.IndicationHeaderFormat1 == nil ||
		got.IndicationHeaderFormat1.RicEventTriggerConditionID == nil ||
		*got.IndicationHeaderFormat1.RicEventTriggerConditionID != 7 {
		t.Fatalf("round-trip lost trigger condition: %+v", got.IndicationHeaderFormat1)
	}
}

// TestRRCMeasConfigRoundTrip — RRC MeasConfig (MeasObject/ReportConfig
// choices were interface{} before Phase 48) now carries an on-air
// MeasObjectNR through real UPER.
func TestRRCMeasConfigRoundTrip(t *testing.T) {
	freq := rrc.ARFCNValueNR(632000)
	moList := rrc.MeasObjectToAddModList{{
		MeasObjectId: 1,
		MeasObject: rrc.MeasObjectToAddModMeasObject{
			Present: rrc.MeasObjectToAddModMeasObjectPresentMeasObjectNR,
			MeasObjectNR: &rrc.MeasObjectNR{
				QuantityConfigIndex: 1,
				SsbFrequency:        &freq,
			},
		},
	}}
	idList := rrc.MeasIdToAddModList{{MeasId: 1, MeasObjectId: 1, ReportConfigId: 1}}
	mc := rrc.MeasConfig{
		MeasObjectToAddModList: &moList,
		MeasIdToAddModList:     &idList,
	}
	b, err := mc.MarshalUPER()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back rrc.MeasConfig
	if err := back.UnmarshalUPER(b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.MeasObjectToAddModList == nil || len(*back.MeasObjectToAddModList) != 1 {
		t.Fatalf("meas object list lost")
	}
	got := (*back.MeasObjectToAddModList)[0].MeasObject
	if got.Present != rrc.MeasObjectToAddModMeasObjectPresentMeasObjectNR ||
		got.MeasObjectNR == nil || got.MeasObjectNR.SsbFrequency == nil ||
		*got.MeasObjectNR.SsbFrequency != 632000 {
		t.Fatalf("MeasObjectNR lost in round-trip: %+v", got.MeasObjectNR)
	}
}
