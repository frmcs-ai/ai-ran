// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"bytes"
	"testing"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

type rawBody []byte

func (b rawBody) MarshalAPER() ([]byte, error) { return []byte(b), nil }

// The generated NGAP-PDU envelope must produce the spec APER wire form that
// EncodePDU hand-assembles (X.691: one-octet CHOICE index, one-octet
// procedureCode, two-bit criticality, open-type length determinant). Since
// asn1go types the class value fields, the two agree byte for byte; this
// pins that so the hand encoder can be retired without changing the wire.
func TestGeneratedEnvelopeMatchesSpecWireForm(t *testing.T) {
	inner := bytes.Repeat([]byte{0xa5}, 200) // long enough for a two-octet length determinant
	cases := []struct {
		present int
		code    int64
		crit    int64
	}{
		{PresentInitiatingMessage, ProcNGSetup, CriticalityReject},
		{PresentSuccessfulOutcome, ProcNGSetup, CriticalityReject},
		{PresentUnsuccessfulOutcome, ProcNGSetup, CriticalityIgnore},
		{PresentInitiatingMessage, 255, CriticalityNotify},
	}
	for _, c := range cases {
		hand, err := EncodePDU(c.present, c.code, c.crit, rawBody(inner))
		if err != nil {
			t.Fatal(err)
		}
		pdu := &ngapgen.NGAPPDU{Present: c.present}
		env := &ngapgen.InitiatingMessage{ProcedureCode: ngapgen.ProcedureCode(c.code), Criticality: ngapgen.Criticality(c.crit), Value: inner}
		switch c.present {
		case PresentInitiatingMessage:
			pdu.InitiatingMessage = env
		case PresentSuccessfulOutcome:
			pdu.SuccessfulOutcome = &ngapgen.SuccessfulOutcome{ProcedureCode: env.ProcedureCode, Criticality: env.Criticality, Value: inner}
		case PresentUnsuccessfulOutcome:
			pdu.UnsuccessfulOutcome = &ngapgen.UnsuccessfulOutcome{ProcedureCode: env.ProcedureCode, Criticality: env.Criticality, Value: inner}
		}
		generated, err := pdu.MarshalAPER()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(hand, generated) {
			t.Fatalf("present=%d code=%d crit=%d:\n hand      %x\n generated %x", c.present, c.code, c.crit, hand[:6], generated[:6])
		}
		decoded, err := DecodePDU(generated)
		if err != nil {
			t.Fatal(err)
		}
		if decoded.Present != c.present || decoded.ProcedureCode != c.code || decoded.Criticality != c.crit || !bytes.Equal(decoded.Body, inner) {
			t.Fatalf("decode mismatch: %+v", decoded)
		}
	}
}
