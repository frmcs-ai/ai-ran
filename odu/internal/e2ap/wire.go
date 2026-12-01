// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"errors"
	"fmt"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

// IANA PPID for E2AP (O-RAN WG3 E2 General Aspects §6.4).
const PPID uint32 = 70

// E2AP elementary procedure codes — exported subset of what an O-DU
// originates or responds to. Full list lives in
// codecs/gen/e2ap/e2ap_constants.go.
const (
	ProcE2Setup                     = int64(e2apgen.IdE2setup)
	ProcErrorIndication             = int64(e2apgen.IdErrorIndication)
	ProcReset                       = int64(e2apgen.IdReset)
	ProcRICControl                  = int64(e2apgen.IdRICcontrol)
	ProcRICIndication               = int64(e2apgen.IdRICindication)
	ProcRICServiceQuery             = int64(e2apgen.IdRICserviceQuery)
	ProcRICServiceUpdate            = int64(e2apgen.IdRICserviceUpdate)
	ProcRICSubscription             = int64(e2apgen.IdRICsubscription)
	ProcRICSubscriptionDelete       = int64(e2apgen.IdRICsubscriptionDelete)
	ProcRICSubscriptionModification = int64(e2apgen.IdRICsubscriptionModification)
	ProcE2NodeConfigurationUpdate   = int64(e2apgen.IdE2nodeConfigurationUpdate)
	ProcE2ConnectionUpdate          = int64(e2apgen.IdE2connectionUpdate)
	ProcE2Removal                   = int64(e2apgen.IdE2removal)
)

// Criticality enumerants mirror E2AP's ENUMERATED.
const (
	CriticalityReject = int64(0)
	CriticalityIgnore = int64(1)
	CriticalityNotify = int64(2)
)

// PDU present-tag aliases.
const (
	PresentInitiatingMessage   = e2apgen.E2APPDUPresentInitiatingMessage
	PresentSuccessfulOutcome   = e2apgen.E2APPDUPresentSuccessfulOutcome
	PresentUnsuccessfulOutcome = e2apgen.E2APPDUPresentUnsuccessfulOutcome
)

// APERMarshaler is the marshal half of asn1go's per-type interface.
type APERMarshaler interface {
	MarshalAPER() ([]byte, error)
}

// EncodePDU wraps a typed body in the E2AP-PDU envelope and APER-
// encodes it for SCTP transport.
func EncodePDU(present int, procedureCode, criticality int64, body APERMarshaler) ([]byte, error) {
	bb, err := body.MarshalAPER()
	if err != nil {
		return nil, fmt.Errorf("e2ap: marshal body: %w", err)
	}
	pdu := &e2apgen.E2APPDU{Present: present}
	pcode := e2apgen.ProcedureCode(procedureCode)
	crit := e2apgen.Criticality(criticality)
	switch present {
	case PresentInitiatingMessage:
		pdu.InitiatingMessage = &e2apgen.InitiatingMessage{ProcedureCode: pcode, Criticality: crit, Value: bb}
	case PresentSuccessfulOutcome:
		pdu.SuccessfulOutcome = &e2apgen.SuccessfulOutcome{ProcedureCode: pcode, Criticality: crit, Value: bb}
	case PresentUnsuccessfulOutcome:
		pdu.UnsuccessfulOutcome = &e2apgen.UnsuccessfulOutcome{ProcedureCode: pcode, Criticality: crit, Value: bb}
	default:
		return nil, fmt.Errorf("e2ap: unsupported PDU present=%d", present)
	}
	return pdu.MarshalAPER()
}

// DecodedPDU is the parsed envelope.
type DecodedPDU struct {
	Present       int
	ProcedureCode int64
	Criticality   int64
	Body          []byte
}

// DecodePDU parses one E2AP frame.
func DecodePDU(raw []byte) (*DecodedPDU, error) {
	if len(raw) == 0 {
		return nil, errors.New("e2ap: empty frame")
	}
	pdu := &e2apgen.E2APPDU{}
	if err := pdu.UnmarshalAPER(raw); err != nil {
		return nil, fmt.Errorf("e2ap: unmarshal envelope: %w", err)
	}
	d := &DecodedPDU{Present: pdu.Present}
	switch pdu.Present {
	case PresentInitiatingMessage:
		if pdu.InitiatingMessage == nil {
			return nil, errors.New("e2ap: nil InitiatingMessage")
		}
		d.ProcedureCode = int64(pdu.InitiatingMessage.ProcedureCode)
		d.Criticality = int64(pdu.InitiatingMessage.Criticality)
		d.Body = pdu.InitiatingMessage.Value
	case PresentSuccessfulOutcome:
		if pdu.SuccessfulOutcome == nil {
			return nil, errors.New("e2ap: nil SuccessfulOutcome")
		}
		d.ProcedureCode = int64(pdu.SuccessfulOutcome.ProcedureCode)
		d.Criticality = int64(pdu.SuccessfulOutcome.Criticality)
		d.Body = pdu.SuccessfulOutcome.Value
	case PresentUnsuccessfulOutcome:
		if pdu.UnsuccessfulOutcome == nil {
			return nil, errors.New("e2ap: nil UnsuccessfulOutcome")
		}
		d.ProcedureCode = int64(pdu.UnsuccessfulOutcome.ProcedureCode)
		d.Criticality = int64(pdu.UnsuccessfulOutcome.Criticality)
		d.Body = pdu.UnsuccessfulOutcome.Value
	default:
		return nil, fmt.Errorf("e2ap: unsupported PDU present=%d", pdu.Present)
	}
	return d, nil
}
