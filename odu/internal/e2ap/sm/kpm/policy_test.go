// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kpm

import (
	"testing"
	"time"
)

type policyCounters struct{}

func (policyCounters) CellCounters([]byte) map[string]uint64 { return map[string]uint64{} }
func (policyCounters) UECounters([][]byte) map[string]uint64 { return map[string]uint64{} }

func TestNewRequiresConfiguredIdentity(t *testing.T) {
	_, err := New(policyCounters{}, time.Second, Identity{})
	if err == nil {
		t.Fatal("New accepted an absent KPM identity")
	}
}

func TestNewPreservesConfiguredIdentity(t *testing.T) {
	want := Identity{SenderName: "du-west-1", SenderType: "O-DU", VendorName: "operator-a"}
	got, err := New(policyCounters{}, 15*time.Second, want)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got.senderName != want.SenderName || got.senderType != want.SenderType || got.vendorName != want.VendorName {
		t.Fatalf("identity = %q/%q/%q, want %q/%q/%q",
			got.senderName, got.senderType, got.vendorName,
			want.SenderName, want.SenderType, want.VendorName)
	}
}

func TestNewRejectsNonMillisecondPeriod(t *testing.T) {
	id := Identity{SenderName: "du", SenderType: "O-DU", VendorName: "vendor"}
	_, err := New(policyCounters{}, time.Millisecond+time.Nanosecond, id)
	if err == nil {
		t.Fatal("New accepted a period that cannot be represented by GranularityPeriod")
	}
}
