// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"errors"
	"fmt"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
)

// PPID 64 per IANA (E1AP).
const PPID uint32 = 64

const (
	ProcGNBCUCPE1Setup                    = int64(e1apgen.IdGNBCUCPE1Setup)
	ProcGNBCUUPE1Setup                    = int64(e1apgen.IdGNBCUUPE1Setup)
	ProcBearerContextSetup                = int64(e1apgen.IdBearerContextSetup)
	ProcBearerContextModification         = int64(e1apgen.IdBearerContextModification)
	ProcBearerContextRelease              = int64(e1apgen.IdBearerContextRelease)
	ProcBearerContextReleaseReq           = int64(e1apgen.IdBearerContextReleaseRequest)
	ProcBearerInactivityNotify            = int64(e1apgen.IdBearerContextInactivityNotification)
	ProcReset                             = int64(e1apgen.IdReset)
	ProcGNBCUCPConfigurationUpdate        = int64(e1apgen.IdGNBCUCPConfigurationUpdate)
	ProcGNBCUUPConfigurationUpdate        = int64(e1apgen.IdGNBCUUPConfigurationUpdate)
	ProcDataUsageReport                   = int64(e1apgen.IdDataUsageReport)
	ProcGNBCUUPStatusIndication           = int64(e1apgen.IdGNBCUUPStatusIndication)
	ProcResourceStatusReportInit          = int64(e1apgen.IdResourceStatusReportingInitiation)
	ProcErrorIndication                   = int64(e1apgen.IdErrorIndication)
	ProcBearerContextModificationRequired = int64(e1apgen.IdBearerContextModificationRequired)
	ProcDLDataNotification                = int64(e1apgen.IdDLDataNotification)
	ProcULDataNotification                = int64(e1apgen.IdULDataNotification)
	ProcGNBCUUPCounterCheck               = int64(e1apgen.IdGNBCUUPCounterCheck)
	ProcMRDCDataUsageReport               = int64(e1apgen.IdMRDCDataUsageReport)
	ProcTraceStart                        = int64(e1apgen.IdTraceStart)
	ProcDeactivateTrace                   = int64(e1apgen.IdDeactivateTrace)
	ProcCellTrafficTrace                  = int64(e1apgen.IdCellTrafficTrace)
	ProcResourceStatusReporting           = int64(e1apgen.IdResourceStatusReporting)
	// IAB (§8.5) + Broadcast Bearer Context (§8.6, Rel-17 MBS)
	ProcIABUPTNLAddressUpdate          = int64(e1apgen.IdIABUPTNLAddressUpdate)
	ProcIABPSKNotification             = int64(e1apgen.IdIABPSKNotification)
	ProcBCBearerContextSetup           = int64(e1apgen.IdBCBearerContextSetup)
	ProcBCBearerContextModification    = int64(e1apgen.IdBCBearerContextModification)
	ProcBCBearerContextModificationReq = int64(e1apgen.IdBCBearerContextModificationRequired)
	ProcBCBearerContextRelease         = int64(e1apgen.IdBCBearerContextRelease)
	ProcBCBearerContextReleaseRequest  = int64(e1apgen.IdBCBearerContextReleaseRequest)
)

const (
	CriticalityReject = int64(0)
	CriticalityIgnore = int64(1)
	CriticalityNotify = int64(2)
)

const (
	PresentInitiatingMessage   = e1apgen.E1APPDUPresentInitiatingMessage
	PresentSuccessfulOutcome   = e1apgen.E1APPDUPresentSuccessfulOutcome
	PresentUnsuccessfulOutcome = e1apgen.E1APPDUPresentUnsuccessfulOutcome
)

type APERMarshaler interface {
	MarshalAPER() ([]byte, error)
}

func EncodePDU(present int, procedureCode, criticality int64, body APERMarshaler) ([]byte, error) {
	bb, err := body.MarshalAPER()
	if err != nil {
		return nil, fmt.Errorf("e1ap: marshal body: %w", err)
	}
	pdu := &e1apgen.E1APPDU{Present: present}
	pcode := e1apgen.ProcedureCode(procedureCode)
	crit := e1apgen.Criticality(criticality)
	switch present {
	case PresentInitiatingMessage:
		pdu.InitiatingMessage = &e1apgen.InitiatingMessage{ProcedureCode: pcode, Criticality: crit, Value: bb}
	case PresentSuccessfulOutcome:
		pdu.SuccessfulOutcome = &e1apgen.SuccessfulOutcome{ProcedureCode: pcode, Criticality: crit, Value: bb}
	case PresentUnsuccessfulOutcome:
		pdu.UnsuccessfulOutcome = &e1apgen.UnsuccessfulOutcome{ProcedureCode: pcode, Criticality: crit, Value: bb}
	default:
		return nil, fmt.Errorf("e1ap: unsupported PDU present=%d", present)
	}
	return pdu.MarshalAPER()
}

type DecodedPDU struct {
	Present       int
	ProcedureCode int64
	Criticality   int64
	Body          []byte
}

func DecodePDU(raw []byte) (*DecodedPDU, error) {
	if len(raw) == 0 {
		return nil, errors.New("e1ap: empty frame")
	}
	pdu := &e1apgen.E1APPDU{}
	if err := pdu.UnmarshalAPER(raw); err != nil {
		return nil, fmt.Errorf("e1ap: unmarshal envelope: %w", err)
	}
	d := &DecodedPDU{Present: pdu.Present}
	switch pdu.Present {
	case PresentInitiatingMessage:
		if pdu.InitiatingMessage == nil {
			return nil, errors.New("e1ap: nil InitiatingMessage")
		}
		d.ProcedureCode = int64(pdu.InitiatingMessage.ProcedureCode)
		d.Criticality = int64(pdu.InitiatingMessage.Criticality)
		d.Body = pdu.InitiatingMessage.Value
	case PresentSuccessfulOutcome:
		if pdu.SuccessfulOutcome == nil {
			return nil, errors.New("e1ap: nil SuccessfulOutcome")
		}
		d.ProcedureCode = int64(pdu.SuccessfulOutcome.ProcedureCode)
		d.Criticality = int64(pdu.SuccessfulOutcome.Criticality)
		d.Body = pdu.SuccessfulOutcome.Value
	case PresentUnsuccessfulOutcome:
		if pdu.UnsuccessfulOutcome == nil {
			return nil, errors.New("e1ap: nil UnsuccessfulOutcome")
		}
		d.ProcedureCode = int64(pdu.UnsuccessfulOutcome.ProcedureCode)
		d.Criticality = int64(pdu.UnsuccessfulOutcome.Criticality)
		d.Body = pdu.UnsuccessfulOutcome.Value
	default:
		return nil, fmt.Errorf("e1ap: unsupported PDU present=%d", pdu.Present)
	}
	return d, nil
}
