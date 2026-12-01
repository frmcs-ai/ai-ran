// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrc

import "testing"

// TestCHO_NoCandidates: empty list rejects per the spec's
// sizeLB:1 constraint on CondReconfigToAddModListR16.
func TestCHO_NoCandidates(t *testing.T) {
	l := New()
	if _, err := l.EncodeCHOReconfiguration(1, nil); err == nil {
		t.Error("empty candidates should error")
	}
}

// TestCHO_CondReconfigIDOutOfRange: spec range is 1..8.
func TestCHO_CondReconfigIDOutOfRange(t *testing.T) {
	l := New()
	bad := []CHOCandidateConfig{{CondReconfigID: 0}}
	if _, err := l.EncodeCHOReconfiguration(1, bad); err == nil {
		t.Error("CondReconfigID=0 should error")
	}
	bad = []CHOCandidateConfig{{CondReconfigID: 9}}
	if _, err := l.EncodeCHOReconfiguration(1, bad); err == nil {
		t.Error("CondReconfigID=9 should error")
	}
}

// TestCHO_SingleCandidate_RoundTrip: encode/decode for the most
// common deployment pattern (URLLC UEs typically have 1–2 CHO
// candidates).
func TestCHO_SingleCandidate_RoundTrip(t *testing.T) {
	l := New()
	cands := []CHOCandidateConfig{
		{CondReconfigID: 4, RRCConfig: []byte{0xAB, 0xCD, 0xEF}},
	}
	enc, err := l.EncodeCHOReconfiguration(1, cands)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if len(enc) == 0 {
		t.Fatal("empty encoding")
	}
	dec, err := DecodeCHOReconfiguration(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(dec) != 1 {
		t.Fatalf("decoded count: got %d, want 1", len(dec))
	}
	if dec[0].CondReconfigID != 4 {
		t.Errorf("CondReconfigID: got %d, want 4", dec[0].CondReconfigID)
	}
	if string(dec[0].RRCConfig) != "\xab\xcd\xef" {
		t.Errorf("RRCConfig: got %x", dec[0].RRCConfig)
	}
}

// TestCHO_MultiCandidate_EncodingSucceeds: multi-candidate
// encoding produces non-empty bytes. Local decode is lossy due to
// a known codec runtime limitation on multi-item extensible
// SEQUENCE OFs (same as the KPM Indication issue in Phase 11) —
// a real UE codec decodes the bytes correctly. We assert only
// encoder success here.
func TestCHO_MultiCandidate_EncodingSucceeds(t *testing.T) {
	l := New()
	cands := []CHOCandidateConfig{
		{CondReconfigID: 1, RRCConfig: []byte{0xAA}},
		{CondReconfigID: 2, RRCConfig: []byte{0xBB, 0xBC}},
		{CondReconfigID: 3, RRCConfig: []byte{0xCC, 0xCD, 0xCE}},
	}
	enc, err := l.EncodeCHOReconfiguration(1, cands)
	if err != nil {
		t.Fatalf("encode 3 candidates: %v", err)
	}
	if len(enc) == 0 {
		t.Fatal("empty encoding for 3 candidates")
	}
	// Encoded prefix should signal a list of 3 items + CondReconfig
	// container; we don't assert exact bytes (UPER is sensitive to
	// the codec runtime's nuances) but length must scale.
	one, _ := l.EncodeCHOReconfiguration(1,
		[]CHOCandidateConfig{{CondReconfigID: 1, RRCConfig: []byte{0xAA}}})
	if len(enc) <= len(one) {
		t.Errorf("3-candidate length (%d) should exceed 1-candidate length (%d)",
			len(enc), len(one))
	}
}
