// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"errors"
	"fmt"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

const (
	ProcE2Setup                             = int64(e2apgen.IdE2setup)
	ProcErrorIndication                     = int64(e2apgen.IdErrorIndication)
	ProcRICControl                          = int64(e2apgen.IdRICcontrol)
	ProcRICIndication                       = int64(e2apgen.IdRICindication)
	ProcRICSubscription                     = int64(e2apgen.IdRICsubscription)
	ProcRICSubscriptionDelete               = int64(e2apgen.IdRICsubscriptionDelete)
	ProcRICSubscriptionModification         = int64(e2apgen.IdRICsubscriptionModification)
	ProcReset                               = int64(e2apgen.IdReset)
	ProcRICServiceUpdate                    = int64(e2apgen.IdRICserviceUpdate)
	ProcE2NodeConfigurationUpdate           = int64(e2apgen.IdE2nodeConfigurationUpdate)
	ProcRICServiceQuery                     = int64(e2apgen.IdRICserviceQuery)
	ProcE2ConnectionUpdate                  = int64(e2apgen.IdE2connectionUpdate)
	ProcRICSubscriptionDeleteRequired       = int64(e2apgen.IdRICsubscriptionDeleteRequired)
	ProcE2Removal                           = int64(e2apgen.IdE2removal)
	ProcRICSubscriptionModificationRequired = int64(e2apgen.IdRICsubscriptionModificationRequired)
	ProcRICQuery                            = int64(e2apgen.IdRICquery)
	ProcRICSubscriptionAudit                = int64(e2apgen.IdRICsubscriptionAudit)
	ProcRICServiceLoadStatus                = int64(e2apgen.IdRICserviceLoadStatus)
	ProcRICServiceLoadUpdate                = int64(e2apgen.IdRICserviceLoadUpdate)
	ProcRICSubscriptionStateControl         = int64(e2apgen.IdRICsubscriptionStateControl)
	ProcRICAssistance                       = int64(e2apgen.IdRICassistance)
	ProcRICAssistanceIndication             = int64(e2apgen.IdRICassistanceIndication)
	ProcRICAssistanceHalt                   = int64(e2apgen.IdRICassistanceHalt)
	ProcE2ResourceStatusReportingInit       = int64(e2apgen.IdE2resourceStatusReportingInitiation)
	ProcE2ResourceStatusUpdate              = int64(e2apgen.IdE2resourceStatusUpdate)
)

const (
	CriticalityReject = int64(e2apgen.Criticality_Reject)
	CriticalityIgnore = int64(e2apgen.Criticality_Ignore)
	CriticalityNotify = int64(e2apgen.Criticality_Notify)
)

const (
	PresentInitiatingMessage   = e2apgen.E2APPDUPresentInitiatingMessage
	PresentSuccessfulOutcome   = e2apgen.E2APPDUPresentSuccessfulOutcome
	PresentUnsuccessfulOutcome = e2apgen.E2APPDUPresentUnsuccessfulOutcome
)

type APERMarshaler interface {
	MarshalAPER() ([]byte, error)
}

// EncodePDU wraps a typed body in the E2AP-PDU envelope.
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

type DecodedPDU struct {
	Present       int
	ProcedureCode int64
	Criticality   int64
	Body          []byte
}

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
