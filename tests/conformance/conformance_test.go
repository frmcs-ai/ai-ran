// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package conformance

import (
	"encoding/hex"
	"testing"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

// TestSelfConsistency: bootstrap the canonical vectors by encoding
// known-good IE values, then verify decode + reencode produces bit-
// identical output. Once external pcap / asn1c vectors land in
// testdata/, drop them in as additional Case entries.
func TestSelfConsistency(t *testing.T) {
	cases := []Case{
		f1apResetCase(t),
		e2apResetCase(t),
	}
	results := RunAll(cases)
	for _, r := range results {
		if r.Err != nil {
			t.Errorf("%s", r)
		} else {
			t.Logf("%s", r)
		}
	}
	t.Logf("%s", Summary(results))
}

func f1apResetCase(t *testing.T) Case {
	t.Helper()
	pdu := &f1apgen.Reset{}
	tx := f1apgen.TransactionID(1)
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.ResetIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
		Criticality: f1apgen.Criticality(0), // reject
		Value: f1apgen.ResetIEsValue{
			Present:       f1apgen.ResetIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	bs, err := pdu.MarshalAPER()
	if err != nil {
		t.Fatalf("seed F1AP Reset encode: %v", err)
	}
	return Case{
		Name:     "F1AP Reset self-roundtrip",
		Tag:      "self-seed",
		Protocol: "f1ap",
		PDU:      "Reset",
		HexBytes: hex.EncodeToString(bs),
		Decoder: func(b []byte) (any, error) {
			p := &f1apgen.Reset{}
			return p, p.UnmarshalAPER(b)
		},
		Encoder: func(v any) ([]byte, error) {
			return v.(*f1apgen.Reset).MarshalAPER()
		},
	}
}

func e2apResetCase(t *testing.T) Case {
	t.Helper()
	pdu := &e2apgen.ResetRequest{}
	tx := e2apgen.TransactionID(7)
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, e2apgen.ResetRequestIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(0), // reject
		Value: e2apgen.ResetRequestIEsValue{
			Present:       e2apgen.ResetRequestIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	bs, err := pdu.MarshalAPER()
	if err != nil {
		t.Fatalf("seed E2AP Reset encode: %v", err)
	}
	return Case{
		Name:     "E2AP Reset self-roundtrip",
		Tag:      "self-seed",
		Protocol: "e2ap",
		PDU:      "ResetRequest",
		HexBytes: hex.EncodeToString(bs),
		Decoder: func(b []byte) (any, error) {
			p := &e2apgen.ResetRequest{}
			return p, p.UnmarshalAPER(b)
		},
		Encoder: func(v any) ([]byte, error) {
			return v.(*e2apgen.ResetRequest).MarshalAPER()
		},
	}
}

func TestStructuralAssertion(t *testing.T) {
	// Decode a F1AP Reset and assert the TransactionID round-trips.
	c := f1apResetCase(t)
	c.Asserter = func(v any) error {
		p := v.(*f1apgen.Reset)
		if len(p.ProtocolIEs) == 0 {
			return errAssertion("expected at least one IE")
		}
		ie := p.ProtocolIEs[0]
		if int64(ie.Id) != int64(f1apgen.IdTransactionID) {
			return errAssertion("expected TransactionID IE first")
		}
		if ie.Value.TransactionID == nil {
			return errAssertion("TransactionID value missing")
		}
		if int64(*ie.Value.TransactionID) != 1 {
			return errAssertion("TransactionID mismatch")
		}
		return nil
	}
	r := Run(&c)
	if r.Err != nil {
		t.Errorf("structural: %v", r.Err)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func errAssertion(s string) error { return errString(s) }
