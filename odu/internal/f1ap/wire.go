// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"errors"
	"fmt"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

// APERMarshaler is the marshal half of the per-type interface that
// every asn1go-generated struct implements.
type APERMarshaler interface {
	MarshalAPER() ([]byte, error)
}

// PPID is the IANA-assigned F1AP SCTP payload identifier. Local TS 38.472
// v19.0.0 clause 7 requires big-endian PPID byte order; the pinned SCTP
// transport converts this host-order value with htonl/ntohl at the socket.
const PPID uint32 = 62

// Elementary-procedure codes (TS 38.473 §9.3.1.1). We don't enumerate
// every one here; only the ones the O-DU side actually originates or
// responds to. The full list lives in codecs/gen/f1ap/f1ap_constants.go.
const (
	ProcF1Setup                       = int64(f1apgen.IdF1Setup)
	ProcReset                         = int64(f1apgen.IdReset)
	ProcGNBDUConfigurationUpdate      = int64(f1apgen.IdGNBDUConfigurationUpdate)
	ProcGNBCUConfigurationUpdate      = int64(f1apgen.IdGNBCUConfigurationUpdate)
	ProcInitialULRRCMessage           = int64(f1apgen.IdInitialULRRCMessageTransfer)
	ProcUEContextSetup                = int64(f1apgen.IdUEContextSetup)
	ProcUEContextRelease              = int64(f1apgen.IdUEContextRelease)
	ProcUEContextModification         = int64(f1apgen.IdUEContextModification)
	ProcUEContextReleaseRequest       = int64(f1apgen.IdUEContextReleaseRequest)
	ProcUEContextModificationRequired = int64(f1apgen.IdUEContextModificationRequired)
	ProcDLRRCMessageTransfer          = int64(f1apgen.IdDLRRCMessageTransfer)
	ProcULRRCMessageTransfer          = int64(f1apgen.IdULRRCMessageTransfer)
	ProcSystemInformationDelivery     = int64(f1apgen.IdSystemInformationDeliveryCommand)
	ProcPaging                        = int64(f1apgen.IdPaging)
	ProcF1Removal                     = int64(f1apgen.IdF1Removal)
	ProcErrorIndication               = int64(f1apgen.IdErrorIndication)
)

// Criticality enumerants mirror the ASN.1 ENUMERATED values; we use
// raw ints to side-step name shadowing with the gen package.
const (
	CriticalityReject = int64(0)
	CriticalityIgnore = int64(1)
	CriticalityNotify = int64(2)
)

// PDUPresent values from f1apgen.F1APPDUPresent*.
const (
	PresentInitiatingMessage   = f1apgen.F1APPDUPresentInitiatingMessage
	PresentSuccessfulOutcome   = f1apgen.F1APPDUPresentSuccessfulOutcome
	PresentUnsuccessfulOutcome = f1apgen.F1APPDUPresentUnsuccessfulOutcome
)

// EncodePDU wraps a typed F1AP message into the F1AP-PDU envelope and
// returns the APER-encoded byte stream ready for SCTP transport.
//
// `present` is one of the PresentXxx constants; `procedureCode` is the
// TS 38.473 elementary procedure code; `criticality` is the IE-level
// reject/ignore/notify policy; `bodyMarshaler` is the typed PDU body
// (F1SetupRequest, UEContextSetupRequest, …) — anything implementing
// MarshalAPER.
func EncodePDU(present int, procedureCode int64, criticality int64, bodyMarshaler APERMarshaler) ([]byte, error) {
	body, err := bodyMarshaler.MarshalAPER()
	if err != nil {
		return nil, fmt.Errorf("f1ap: marshal body: %w", err)
	}
	pcode := f1apgen.ProcedureCode(procedureCode)
	crit := f1apgen.Criticality(criticality)
	pdu := &f1apgen.F1APPDU{Present: present}
	switch present {
	case PresentInitiatingMessage:
		pdu.InitiatingMessage = &f1apgen.InitiatingMessage{
			ProcedureCode: pcode, Criticality: crit, Value: body,
		}
	case PresentSuccessfulOutcome:
		pdu.SuccessfulOutcome = &f1apgen.SuccessfulOutcome{
			ProcedureCode: pcode, Criticality: crit, Value: body,
		}
	case PresentUnsuccessfulOutcome:
		pdu.UnsuccessfulOutcome = &f1apgen.UnsuccessfulOutcome{
			ProcedureCode: pcode, Criticality: crit, Value: body,
		}
	default:
		return nil, fmt.Errorf("f1ap: unsupported PDU present=%d", present)
	}
	return pdu.MarshalAPER()
}

// DecodedPDU surfaces the parsed envelope shape so callers can dispatch
// without re-reaching into the gen package directly.
type DecodedPDU struct {
	Present       int   // one of PresentXxx
	ProcedureCode int64 // TS 38.473 §9.3.1.1
	Criticality   int64
	Body          []byte // opaque APER, decode with the matching gen-pkg type
}

// DecodePDU parses an SCTP DATA chunk's payload into a DecodedPDU. The
// Body is left as the raw open-type so callers can route by procedure
// code and feed it into the right typed struct's UnmarshalAPER.
func DecodePDU(raw []byte) (*DecodedPDU, error) {
	if len(raw) == 0 {
		return nil, errors.New("f1ap: empty frame")
	}
	pdu := &f1apgen.F1APPDU{}
	if err := pdu.UnmarshalAPER(raw); err != nil {
		return nil, fmt.Errorf("f1ap: unmarshal envelope: %w", err)
	}
	d := &DecodedPDU{Present: pdu.Present}
	switch pdu.Present {
	case PresentInitiatingMessage:
		if pdu.InitiatingMessage == nil {
			return nil, errors.New("f1ap: nil InitiatingMessage")
		}
		d.ProcedureCode = int64(pdu.InitiatingMessage.ProcedureCode)
		d.Criticality = int64(pdu.InitiatingMessage.Criticality)
		d.Body = pdu.InitiatingMessage.Value
	case PresentSuccessfulOutcome:
		if pdu.SuccessfulOutcome == nil {
			return nil, errors.New("f1ap: nil SuccessfulOutcome")
		}
		d.ProcedureCode = int64(pdu.SuccessfulOutcome.ProcedureCode)
		d.Criticality = int64(pdu.SuccessfulOutcome.Criticality)
		d.Body = pdu.SuccessfulOutcome.Value
	case PresentUnsuccessfulOutcome:
		if pdu.UnsuccessfulOutcome == nil {
			return nil, errors.New("f1ap: nil UnsuccessfulOutcome")
		}
		d.ProcedureCode = int64(pdu.UnsuccessfulOutcome.ProcedureCode)
		d.Criticality = int64(pdu.UnsuccessfulOutcome.Criticality)
		d.Body = pdu.UnsuccessfulOutcome.Value
	default:
		return nil, fmt.Errorf("f1ap: unsupported PDU present=%d", pdu.Present)
	}
	return d, nil
}
