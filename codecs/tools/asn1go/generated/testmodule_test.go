// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package testgen

import (
	"bytes"
	"testing"

	"github.com/makemytechnology/asn1go/pkg/runtime"
)

func TestItemRoundTrip(t *testing.T) {
	data := []byte{0xde, 0xad, 0xbe, 0xef}
	orig := &Item{
		Id:       ItemID(42),
		Name:     ItemName("widget"),
		Priority: Priority_High,
		Data:     data,
	}
	enc, err := orig.MarshalAPER()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got Item
	if err := got.UnmarshalAPER(enc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Id != orig.Id || got.Priority != orig.Priority {
		t.Errorf("basic mismatch: %+v vs %+v", got, *orig)
	}
	if !bytes.Equal(got.Data, orig.Data) {
		t.Errorf("Data: got %x want %x", got.Data, orig.Data)
	}
}

func TestItemIDBounds(t *testing.T) {
	id := ItemID(12345)
	enc, err := id.MarshalAPER()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if len(enc) != 2 {
		t.Errorf("expected 2 bytes for 0..65535, got %d: %x", len(enc), enc)
	}
	var got ItemID
	if err := got.UnmarshalAPER(enc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got != id {
		t.Errorf("got %d want %d", got, id)
	}
}

func TestRuntimePrimitive(t *testing.T) {
	for _, v := range []int64{0, 1, 127, 128, 255, 256, 65535} {
		w := runtime.NewWriter(true)
		if err := w.PutConstrainedWhole(v, 0, 65535); err != nil {
			t.Fatalf("put %d: %v", v, err)
		}
		r := runtime.NewReader(w.Bytes(), true)
		got, err := r.GetConstrainedWhole(0, 65535)
		if err != nil {
			t.Fatalf("get %d: %v", v, err)
		}
		if got != v {
			t.Errorf("got %d want %d", got, v)
		}
	}
}

// The elementary-procedure envelope must be spec APER (X.691): the CHOICE
// index in one octet (extension bit + 2-bit index), procedureCode as a
// constrained INTEGER (0..255) in one octet, criticality as a 2-bit
// ENUMERATED padded to the octet, then the open-type length determinant
// and the inner encoding. Before class value fields were typed, the
// generator erased procedureCode and criticality to []byte and framed each
// with a length octet (00 01 01 01 00 ..), which every asn1c/tshark/pycrate
// peer rejects as malformed.
func TestElementaryProcedureEnvelopeIsSpecAPER(t *testing.T) {
	body := &Item{Id: ItemID(7), Name: ItemName("x"), Priority: Priority_Low}
	inner, err := body.MarshalAPER()
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	pdu := &TestPDU{Present: TestPDUPresentInitiatingMessage, InitiatingMessage: &InitiatingMessage{
		ProcedureCode: ProcedureCode(1), Criticality: Criticality_Reject, Value: inner}}
	enc, err := pdu.MarshalAPER()
	if err != nil {
		t.Fatalf("marshal pdu: %v", err)
	}
	want := append([]byte{0x00, 0x01, 0x00, byte(len(inner))}, inner...)
	if !bytes.Equal(enc, want) {
		t.Fatalf("envelope: got %x want %x", enc, want)
	}
	var got TestPDU
	if err := got.UnmarshalAPER(enc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Present != TestPDUPresentInitiatingMessage || got.InitiatingMessage == nil ||
		got.InitiatingMessage.ProcedureCode != 1 || got.InitiatingMessage.Criticality != Criticality_Reject ||
		!bytes.Equal(got.InitiatingMessage.Value, inner) {
		t.Fatalf("round trip: %+v", got.InitiatingMessage)
	}
	notify := &TestPDU{Present: TestPDUPresentUnsuccessfulOutcome, UnsuccessfulOutcome: &InitiatingMessage{
		ProcedureCode: ProcedureCode(255), Criticality: Criticality_Notify, Value: inner}}
	enc, err = notify.MarshalAPER()
	if err != nil {
		t.Fatalf("marshal notify: %v", err)
	}
	if want := []byte{0x40, 0xff, 0x80}; !bytes.Equal(enc[:3], want) {
		t.Fatalf("unsuccessfulOutcome/notify header: got %x want %x", enc[:3], want)
	}
}
