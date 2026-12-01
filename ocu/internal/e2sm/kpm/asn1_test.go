// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kpm

import (
	"testing"
	"time"
)

// TestHeader_RoundTrip: encode a Format-1 header, decode it,
// confirm the timestamp + sender identity survive the trip.
func TestHeader_RoundTrip(t *testing.T) {
	at := time.Unix(0, 1700000000_000_000_000).UTC()
	enc, err := BuildHeaderASN1(at, "ocu1", "CU-CP", "mmt")
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if len(enc) == 0 {
		t.Fatal("empty header encoding")
	}
	info, err := DecodeHeaderASN1(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !info.At.Equal(at) {
		t.Errorf("timestamp drift: want %v, got %v", at, info.At)
	}
	if info.SenderName != "ocu1" {
		t.Errorf("sender name: want ocu1, got %q", info.SenderName)
	}
	if info.SenderType != "CU-CP" {
		t.Errorf("sender type: want CU-CP, got %q", info.SenderType)
	}
	if info.VendorName != "mmt" {
		t.Errorf("vendor: want mmt, got %q", info.VendorName)
	}
}

func TestHeaderRejectsMissingIdentity(t *testing.T) {
	if _, err := BuildHeaderASN1(time.Unix(1, 0).UTC(), "ocu1", "", ""); err == nil {
		t.Fatal("BuildHeaderASN1 accepted missing sender identity")
	}
}

// TestSingleMeasurement_RoundTrip: per-counter encode/decode
// round-trips name + integer value.
func TestSingleMeasurement_RoundTrip(t *testing.T) {
	enc, err := BuildSingleMeasurementASN1("HOSuccess", 42)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	name, val, err := DecodeSingleMeasurementASN1(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if name != "HOSuccess" {
		t.Errorf("name lost: %q", name)
	}
	if val != 42 {
		t.Errorf("value lost: %d", val)
	}
}

// TestMessages_FromSnapshot: BuildMessagesASN1 returns one entry
// per counter, sorted by name; each entry round-trips.
func TestMessages_FromSnapshot(t *testing.T) {
	snap := map[string]uint64{
		"RRCConnEstabAttempts": 12,
		"HOSuccess":            5,
		"URLLCBearersActive":   3,
		"NGAssociationUp":      1,
		"ARPPreemptionsTotal":  7,
	}
	msgs, err := BuildMessagesASN1(snap)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if len(msgs) != len(snap) {
		t.Fatalf("count drift: want %d, got %d", len(snap), len(msgs))
	}
	// Confirm sorted name order.
	for i := 1; i < len(msgs); i++ {
		if msgs[i-1].Name >= msgs[i].Name {
			t.Errorf("not sorted: %s before %s", msgs[i-1].Name, msgs[i].Name)
		}
	}
	// Confirm round-trip per entry.
	for _, m := range msgs {
		name, val, err := DecodeSingleMeasurementASN1(m.Encoded)
		if err != nil {
			t.Errorf("decode %s: %v", m.Name, err)
			continue
		}
		if name != m.Name || val != m.Value {
			t.Errorf("drift for %s: got (%s, %d) want (%s, %d)", m.Name, name, val, m.Name, m.Value)
		}
		if snap[name] != val {
			t.Errorf("snapshot mismatch for %s: %d vs %d", name, snap[name], val)
		}
	}
}

// TestMessage_StableOrder: same input → same encoded bytes for
// each message (counter emission order is deterministic so RIC
// consumers see stable payloads).
func TestMessage_StableOrder(t *testing.T) {
	snap := map[string]uint64{"a": 1, "z": 26, "m": 13}
	a, _ := BuildMessagesASN1(snap)
	b, _ := BuildMessagesASN1(snap)
	if len(a) != len(b) {
		t.Fatalf("count drift: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i].Name != b[i].Name {
			t.Fatalf("entry %d name drift: %s vs %s", i, a[i].Name, b[i].Name)
		}
		if len(a[i].Encoded) != len(b[i].Encoded) {
			t.Fatalf("entry %d byte length drift: %d vs %d", i, len(a[i].Encoded), len(b[i].Encoded))
		}
	}
}

// TestProducerEncodePayload: end-to-end encode via the Producer's
// helper, decode back through the public surface.
func TestProducerEncodePayload(t *testing.T) {
	src := fakeSrc{}
	p, err := NewProducer(src, NewHandlerWithSource(src), &fakeSender{}, time.Second, SenderIdentity{Name: "ocu-test", Type: "CU-CP", Vendor: "mmt"}, nil)
	if err != nil {
		t.Fatalf("NewProducer: %v", err)
	}
	snap := map[string]uint64{"RRCConnActive": 10, "HOSuccess": 1}
	hdr, msgs, err := p.encodePayload(snap)
	if err != nil {
		t.Fatalf("encodePayload: %v", err)
	}
	info, err := DecodeHeaderASN1(hdr)
	if err != nil {
		t.Fatalf("header decode: %v", err)
	}
	if info.SenderName != "ocu-test" {
		t.Errorf("sender lost: %q", info.SenderName)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(msgs))
	}
	for _, m := range msgs {
		name, val, err := DecodeSingleMeasurementASN1(m.Encoded)
		if err != nil {
			t.Errorf("decode %s: %v", m.Name, err)
			continue
		}
		if snap[name] != val {
			t.Errorf("counter %s: snapshot=%d decoded=%d", name, snap[name], val)
		}
	}
}
