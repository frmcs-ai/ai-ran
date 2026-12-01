// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	"errors"
	"fmt"

	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
)

// PPID 61 per IANA.
const PPID uint32 = 61

const (
	ProcXnSetup               = int64(xnapgen.IdXnSetup)
	ProcHandoverPreparation   = int64(xnapgen.IdHandoverPreparation)
	ProcSNStatusTransfer      = int64(xnapgen.IdSNStatusTransfer)
	ProcHandoverCancel        = int64(xnapgen.IdHandoverCancel)
	ProcXnUEContextRelease    = int64(xnapgen.IdUEContextRelease)
	ProcHandoverSuccess       = int64(xnapgen.IdHandoverSuccess)
	ProcRANPaging             = int64(xnapgen.IdRANPaging)
	ProcXnRemoval             = int64(xnapgen.IdXnRemoval)
	ProcActivityNotification  = int64(xnapgen.IdActivityNotification)
	ProcNGRANNodeConfigUpdate = int64(xnapgen.IdNGRANnodeConfigurationUpdate)
	ProcReset                 = int64(xnapgen.IdReset)
	ProcErrorIndication       = int64(xnapgen.IdErrorIndication)
	ProcCellActivation        = int64(xnapgen.IdCellActivation)
	ProcNotificationControl   = int64(xnapgen.IdNotificationControl)
	ProcRetrieveUEContext     = int64(xnapgen.IdRetrieveUEContext)
	ProcXnUAddressIndication  = int64(xnapgen.IdXnUAddressIndication)
	ProcRRCTransfer           = int64(xnapgen.IdRRCTransfer)
	// Dual Connectivity (§8.3) — EN-DC / NR-DC SN-related procedures.
	ProcSNAdditionPreparation       = int64(xnapgen.IdSNGRANnodeAdditionPreparation)
	ProcSNReconfigurationCompletion = int64(xnapgen.IdSNGRANnodeReconfigurationCompletion)
	ProcMNInitSNModificationPrep    = int64(xnapgen.IdMNGRANnodeinitiatedSNGRANnodeModificationPreparation)
	ProcSNInitSNModificationPrep    = int64(xnapgen.IdSNGRANnodeinitiatedSNGRANnodeModificationPreparation)
	ProcMNInitSNRelease             = int64(xnapgen.IdMNGRANnodeinitiatedSNGRANnodeRelease)
	ProcSNInitSNRelease             = int64(xnapgen.IdSNGRANnodeinitiatedSNGRANnodeRelease)
	ProcSNCounterCheck              = int64(xnapgen.IdSNGRANnodeCounterCheck)
	ProcSNChange                    = int64(xnapgen.IdSNGRANnodeChange)
	ProcRetrieveUEContextConfirm    = int64(xnapgen.IdRetrieveUEContextConfirm)
)

const (
	CriticalityReject = int64(0)
	CriticalityIgnore = int64(1)
	CriticalityNotify = int64(2)
)

const (
	PresentInitiatingMessage   = xnapgen.XnAPPDUPresentInitiatingMessage
	PresentSuccessfulOutcome   = xnapgen.XnAPPDUPresentSuccessfulOutcome
	PresentUnsuccessfulOutcome = xnapgen.XnAPPDUPresentUnsuccessfulOutcome
)

type APERMarshaler interface {
	MarshalAPER() ([]byte, error)
}

func EncodePDU(present int, procedureCode, criticality int64, body APERMarshaler) ([]byte, error) {
	bb, err := body.MarshalAPER()
	if err != nil {
		return nil, fmt.Errorf("xnap: marshal body: %w", err)
	}
	pdu := &xnapgen.XnAPPDU{Present: present}
	pcode := xnapgen.ProcedureCode(procedureCode)
	crit := xnapgen.Criticality(criticality)
	switch present {
	case PresentInitiatingMessage:
		pdu.InitiatingMessage = &xnapgen.InitiatingMessage{ProcedureCode: pcode, Criticality: crit, Value: bb}
	case PresentSuccessfulOutcome:
		pdu.SuccessfulOutcome = &xnapgen.SuccessfulOutcome{ProcedureCode: pcode, Criticality: crit, Value: bb}
	case PresentUnsuccessfulOutcome:
		pdu.UnsuccessfulOutcome = &xnapgen.UnsuccessfulOutcome{ProcedureCode: pcode, Criticality: crit, Value: bb}
	default:
		return nil, fmt.Errorf("xnap: unsupported PDU present=%d", present)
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
		return nil, errors.New("xnap: empty frame")
	}
	pdu := &xnapgen.XnAPPDU{}
	if err := pdu.UnmarshalAPER(raw); err != nil {
		return nil, fmt.Errorf("xnap: unmarshal envelope: %w", err)
	}
	d := &DecodedPDU{Present: pdu.Present}
	switch pdu.Present {
	case PresentInitiatingMessage:
		if pdu.InitiatingMessage == nil {
			return nil, errors.New("xnap: nil InitiatingMessage")
		}
		d.ProcedureCode = int64(pdu.InitiatingMessage.ProcedureCode)
		d.Criticality = int64(pdu.InitiatingMessage.Criticality)
		d.Body = pdu.InitiatingMessage.Value
	case PresentSuccessfulOutcome:
		if pdu.SuccessfulOutcome == nil {
			return nil, errors.New("xnap: nil SuccessfulOutcome")
		}
		d.ProcedureCode = int64(pdu.SuccessfulOutcome.ProcedureCode)
		d.Criticality = int64(pdu.SuccessfulOutcome.Criticality)
		d.Body = pdu.SuccessfulOutcome.Value
	case PresentUnsuccessfulOutcome:
		if pdu.UnsuccessfulOutcome == nil {
			return nil, errors.New("xnap: nil UnsuccessfulOutcome")
		}
		d.ProcedureCode = int64(pdu.UnsuccessfulOutcome.ProcedureCode)
		d.Criticality = int64(pdu.UnsuccessfulOutcome.Criticality)
		d.Body = pdu.UnsuccessfulOutcome.Value
	default:
		return nil, fmt.Errorf("xnap: unsupported PDU present=%d", pdu.Present)
	}
	return d, nil
}
