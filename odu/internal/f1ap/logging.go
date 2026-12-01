// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"fmt"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// ueLogger attaches the radio and F1AP identities that are actually known at
// the call site. It deliberately omits absent identities instead of emitting
// zero as if the peer had supplied it. Local TS 38.473 v19.3.0 clause 9.3.1
// defines the gNB-CU and gNB-DU UE F1AP identifiers used for UE-associated
// procedure correlation; the C-RNTI is the radio-side correlation key.
func (m *Manager) ueLogger(ctx *UEContext, srbID, drbID *uint8) logpkg.Logger {
	if ctx == nil {
		return m.log.With("context_status", "ue-context-unavailable")
	}
	duID := uint32(ctx.UEID)
	eventCtx := logpkg.EventContext{
		DUUEF1APID: &duID,
		SRBID:      srbID,
		DRBID:      drbID,
	}
	if ctx.CUUE != 0 {
		cuID := uint32(ctx.CUUE)
		eventCtx.CUUEF1APID = &cuID
	}
	if ctx.CRNTI != 0 {
		rnti := ctx.CRNTI
		eventCtx.RNTI = &rnti
	}
	child, err := logpkg.WithContext(m.log, eventCtx)
	if err != nil {
		// The inputs above are width-bounded numeric values. Retain a usable
		// logger if a future context contract rejects them, while exposing the
		// instrumentation defect without dropping the protocol event.
		m.log.Errorf("[f1ap] attach UE log context DU=%d CU=%d: %v", ctx.UEID, ctx.CUUE, err)
		return m.log.With("context_status", "invalid")
	}
	return child
}

func (m *Manager) ueLoggerByID(duUEID UEID, srbID, drbID *uint8) logpkg.Logger {
	ctx := m.ues.Get(duUEID)
	if ctx != nil {
		return m.ueLogger(ctx, srbID, drbID)
	}
	duID := uint32(duUEID)
	child, err := logpkg.WithContext(m.log, logpkg.EventContext{DUUEF1APID: &duID, SRBID: srbID, DRBID: drbID})
	if err != nil {
		m.log.Errorf("[f1ap] attach partial UE log context DU=%d: %v", duUEID, err)
		return m.log.With("context_status", "invalid")
	}
	return child
}

func pduPresentName(present int) string {
	switch present {
	case PresentInitiatingMessage:
		return "initiating-message"
	case PresentSuccessfulOutcome:
		return "successful-outcome"
	case PresentUnsuccessfulOutcome:
		return "unsuccessful-outcome"
	default:
		return fmt.Sprintf("present-%d", present)
	}
}

func procedureName(code int64) string {
	switch code {
	case ProcF1Setup:
		return "F1Setup"
	case ProcReset:
		return "Reset"
	case ProcErrorIndication:
		return "ErrorIndication"
	case ProcGNBDUConfigurationUpdate:
		return "GNBDUConfigurationUpdate"
	case ProcGNBCUConfigurationUpdate:
		return "GNBCUConfigurationUpdate"
	case ProcF1Removal:
		return "F1Removal"
	case ProcInitialULRRCMessage:
		return "InitialULRRCMessageTransfer"
	case ProcDLRRCMessageTransfer:
		return "DLRRCMessageTransfer"
	case ProcULRRCMessageTransfer:
		return "ULRRCMessageTransfer"
	case ProcUEContextSetup:
		return "UEContextSetup"
	case ProcUEContextRelease:
		return "UEContextRelease"
	case ProcUEContextModification:
		return "UEContextModification"
	case ProcUEContextReleaseRequest:
		return "UEContextReleaseRequest"
	case ProcUEContextModificationRequired:
		return "UEContextModificationRequired"
	case ProcPaging:
		return "Paging"
	case ProcSystemInformationDelivery:
		return "SystemInformationDeliveryCommand"
	default:
		return fmt.Sprintf("procedure-%d", code)
	}
}
