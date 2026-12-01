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

// Elementary-procedure codes (TS 38.473 §9.3.1.1) the CU side cares
// about. The full catalogue lives in codecs/gen/f1ap.
const (
	ProcF1Setup                        = int64(f1apgen.IdF1Setup)
	ProcInitialULRRCMessage            = int64(f1apgen.IdInitialULRRCMessageTransfer)
	ProcULRRCMessageTransfer           = int64(f1apgen.IdULRRCMessageTransfer)
	ProcDLRRCMessageTransfer           = int64(f1apgen.IdDLRRCMessageTransfer)
	ProcUEContextSetup                 = int64(f1apgen.IdUEContextSetup)
	ProcUEContextRelease               = int64(f1apgen.IdUEContextRelease)
	ProcUEContextModification          = int64(f1apgen.IdUEContextModification)
	ProcUEContextReleaseRequest        = int64(f1apgen.IdUEContextReleaseRequest)
	ProcUEContextModificationRequired  = int64(f1apgen.IdUEContextModificationRequired)
	ProcGNBCUConfigurationUpdate       = int64(f1apgen.IdGNBCUConfigurationUpdate)
	ProcGNBDUConfigurationUpdate       = int64(f1apgen.IdGNBDUConfigurationUpdate)
	ProcReset                          = int64(f1apgen.IdReset)
	ProcF1Removal                      = int64(f1apgen.IdF1Removal)
	ProcPaging                         = int64(f1apgen.IdPaging)
	ProcSystemInfoDelivery             = int64(f1apgen.IdSystemInformationDeliveryCommand)
	ProcErrorIndication                = int64(f1apgen.IdErrorIndication)
	ProcUEInactivityNotification       = int64(f1apgen.IdUEInactivityNotification)
	ProcNotify                         = int64(f1apgen.IdNotify)
	ProcRRCDeliveryReport              = int64(f1apgen.IdRRCDeliveryReport)
	ProcGNBDUStatusIndication          = int64(f1apgen.IdGNBDUStatusIndication)
	ProcWriteReplaceWarning            = int64(f1apgen.IdWriteReplaceWarning)
	ProcPWSCancel                      = int64(f1apgen.IdPWSCancel)
	ProcPWSRestartIndication           = int64(f1apgen.IdPWSRestartIndication)
	ProcPWSFailureIndication           = int64(f1apgen.IdPWSFailureIndication)
	ProcTraceStart                     = int64(f1apgen.IdTraceStart)
	ProcDeactivateTrace                = int64(f1apgen.IdDeactivateTrace)
	ProcCellTrafficTrace               = int64(f1apgen.IdCellTrafficTrace)
	ProcGNBDUResourceCoordination      = int64(f1apgen.IdGNBDUResourceCoordination)
	ProcResourceStatusReporting        = int64(f1apgen.IdResourceStatusReporting)
	ProcReferenceTimeInformationReport = int64(f1apgen.IdReferenceTimeInformationReport)
	ProcAccessAndMobilityIndication    = int64(f1apgen.IdAccessAndMobilityIndication)
	ProcNetworkAccessRateReduction     = int64(f1apgen.IdNetworkAccessRateReduction)
	// Positioning (§8.13) and IAB (§8.10) procedure codes.
	ProcPositioningMeasurementExchange    = int64(f1apgen.IdPositioningMeasurementExchange)
	ProcPositioningAssistanceInfoControl  = int64(f1apgen.IdPositioningAssistanceInformationControl)
	ProcPositioningAssistanceInfoFeedback = int64(f1apgen.IdPositioningAssistanceInformationFeedback)
	ProcPositioningMeasurementReport      = int64(f1apgen.IdPositioningMeasurementReport)
	ProcPositioningMeasurementAbort       = int64(f1apgen.IdPositioningMeasurementAbort)
	ProcPositioningMeasurementFailureInd  = int64(f1apgen.IdPositioningMeasurementFailureIndication)
	ProcPositioningMeasurementUpdate      = int64(f1apgen.IdPositioningMeasurementUpdate)
	ProcTRPInformationExchange            = int64(f1apgen.IdTRPInformationExchange)
	ProcPositioningInformationExchange    = int64(f1apgen.IdPositioningInformationExchange)
	ProcPositioningActivation             = int64(f1apgen.IdPositioningActivation)
	ProcPositioningDeactivation           = int64(f1apgen.IdPositioningDeactivation)
	ProcPositioningInformationUpdate      = int64(f1apgen.IdPositioningInformationUpdate)
	ProcECIDMeasurementInitiation         = int64(f1apgen.IdECIDMeasurementInitiation)
	ProcECIDMeasurementFailureIndication  = int64(f1apgen.IdECIDMeasurementFailureIndication)
	ProcBAPMappingConfiguration           = int64(f1apgen.IdBAPMappingConfiguration)
	ProcIABTNLAddressAllocation           = int64(f1apgen.IdIABTNLAddressAllocation)
	ProcIABUPConfigurationUpdate          = int64(f1apgen.IdIABUPConfigurationUpdate)
)

// Criticality enumerants — raw ints to side-step name shadowing with
// the gen package.
const (
	CriticalityReject = int64(0)
	CriticalityIgnore = int64(1)
	CriticalityNotify = int64(2)
)

// PDUPresent alternatives.
const (
	PresentInitiatingMessage   = f1apgen.F1APPDUPresentInitiatingMessage
	PresentSuccessfulOutcome   = f1apgen.F1APPDUPresentSuccessfulOutcome
	PresentUnsuccessfulOutcome = f1apgen.F1APPDUPresentUnsuccessfulOutcome
)

// EncodePDU wraps a typed F1AP message into the F1AP-PDU envelope and
// APER-encodes it. Mirror of odu/internal/f1ap.EncodePDU — the wire
// shape doesn't depend on the role, only on who originates which PDU.
func EncodePDU(present int, procedureCode int64, criticality int64, body APERMarshaler) ([]byte, error) {
	enc, err := body.MarshalAPER()
	if err != nil {
		return nil, fmt.Errorf("f1ap: marshal body: %w", err)
	}
	pcode := f1apgen.ProcedureCode(procedureCode)
	crit := f1apgen.Criticality(criticality)
	pdu := &f1apgen.F1APPDU{Present: present}
	switch present {
	case PresentInitiatingMessage:
		pdu.InitiatingMessage = &f1apgen.InitiatingMessage{
			ProcedureCode: pcode, Criticality: crit, Value: enc,
		}
	case PresentSuccessfulOutcome:
		pdu.SuccessfulOutcome = &f1apgen.SuccessfulOutcome{
			ProcedureCode: pcode, Criticality: crit, Value: enc,
		}
	case PresentUnsuccessfulOutcome:
		pdu.UnsuccessfulOutcome = &f1apgen.UnsuccessfulOutcome{
			ProcedureCode: pcode, Criticality: crit, Value: enc,
		}
	default:
		return nil, fmt.Errorf("f1ap: unsupported PDU present=%d", present)
	}
	return pdu.MarshalAPER()
}

// DecodedPDU is the parsed envelope routing key.
type DecodedPDU struct {
	Present       int
	ProcedureCode int64
	Criticality   int64
	Body          []byte
}

// DecodePDU parses one SCTP DATA payload into a DecodedPDU.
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
