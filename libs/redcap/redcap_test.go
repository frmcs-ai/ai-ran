// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package redcap

import "testing"

func TestDecodedEvidencePreservesIndependentIndications(t *testing.T) {
	got := DecodedCapability{CapabilityDecoded: true, RedCapSupported: true, ERedCapSupported: true}
	if err := got.Validate(); err != nil {
		t.Fatalf("valid decoded evidence rejected: %v", err)
	}
	if !got.RedCapSupported || !got.ERedCapSupported {
		t.Fatalf("decoded indications were not preserved: %+v", got)
	}
	if err := (DecodedCapability{}).Validate(); err == nil {
		t.Fatal("zero-value capability evidence was accepted as decoded")
	}
}
