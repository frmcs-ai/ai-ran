// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kpm

import (
	"encoding/binary"
	"testing"
	"time"

	kpmgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2sm-kpm"
)

// buildHeaderForTest mirrors the CU-CP encoder shape so we test
// the RIC decoder against the exact wire format the CU-CP emits.
// (Cross-package internal-tree imports aren't allowed, so we
// rebuild the same shape locally.)
func buildHeaderForTest(t *testing.T, at time.Time, senderName, senderType, vendor string) []byte {
	t.Helper()
	ts := make(kpmgen.TimeStamp, 8)
	binary.BigEndian.PutUint64(ts, uint64(at.UnixNano()))
	hdr1 := &kpmgen.E2SMKPMIndicationHeaderFormat1{
		ColletStartTime: ts,
		SenderName:      &senderName,
		SenderType:      &senderType,
		VendorName:      &vendor,
	}
	enc, err := hdr1.MarshalAPER()
	if err != nil {
		t.Fatalf("encode header: %v", err)
	}
	return enc
}

func buildSingleMeasurementForTest(t *testing.T, name string, value uint64) []byte {
	t.Helper()
	measName := kpmgen.MeasurementTypeName(name)
	noLabel := int64(0)
	infoList := kpmgen.MeasurementInfoList{{
		MeasType: kpmgen.MeasurementType{
			Present:  kpmgen.MeasurementTypePresentMeasName,
			MeasName: &measName,
		},
		LabelInfoList: kpmgen.LabelInfoList{{
			MeasLabel: kpmgen.MeasurementLabel{NoLabel: &noLabel},
		}},
	}}
	v := int64(value)
	dataList := kpmgen.MeasurementData{{
		MeasRecord: kpmgen.MeasurementRecord{{
			Present: kpmgen.MeasurementRecordItemPresentInteger,
			Integer: &v,
		}},
	}}
	msg1 := &kpmgen.E2SMKPMIndicationMessageFormat1{
		MeasData:     dataList,
		MeasInfoList: &infoList,
	}
	enc, err := msg1.MarshalAPER()
	if err != nil {
		t.Fatalf("encode message: %v", err)
	}
	return enc
}

// TestInterop_HeaderRoundTrip — Header Format 1 produced with the
// CU-CP encoder shape decodes via the RIC consumer.
func TestInterop_HeaderRoundTrip(t *testing.T) {
	at := time.Unix(0, 1700000000_000_000_000).UTC()
	enc := buildHeaderForTest(t, at, "ocu1", "CU-CP", "mmt")
	hdr := DecodeHeaderFormat1(enc)
	if hdr == nil {
		t.Fatal("RIC consumer rejected CU-CP-shaped header")
	}
	if hdr.SenderName == nil || *hdr.SenderName != "ocu1" {
		t.Errorf("sender name lost: %+v", hdr.SenderName)
	}
}

// TestInterop_SingleMeasurement — per-counter Indication Message
// produced with the CU-CP shape decodes via DecodeSingleMeasurement.
func TestInterop_SingleMeasurement(t *testing.T) {
	cases := []struct {
		name  string
		value uint64
	}{
		{"RRCConnEstabAttempts", 12},
		{"HOSuccess", 5},
		{"URLLCBearersActive", 3},
		{"NGAssociationUp", 1},
		{"ARPPreemptionsTotal", 7},
	}
	for _, tc := range cases {
		enc := buildSingleMeasurementForTest(t, tc.name, tc.value)
		got, val, ok := DecodeSingleMeasurement(enc)
		if !ok {
			t.Errorf("decode %s: not-ok", tc.name)
			continue
		}
		if got != tc.name {
			t.Errorf("%s: name drift, got %q", tc.name, got)
		}
		if val != tc.value {
			t.Errorf("%s: value drift, got %d want %d", tc.name, val, tc.value)
		}
	}
}
