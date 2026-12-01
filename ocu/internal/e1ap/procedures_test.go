// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"testing"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

func roundtripDecodeE1(t *testing.T, present int, code int64, pdu APERMarshaler) []byte {
	t.Helper()
	enc, err := EncodePDU(present, code, CriticalityIgnore, pdu)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return dec.Body
}

func newTestMgr() *Manager {
	return &Manager{log: e1apDiscardLog{}}
}

type e1apDiscardLog struct{}

func (e1apDiscardLog) Infof(string, ...any)      {}
func (e1apDiscardLog) Warnf(string, ...any)      {}
func (e1apDiscardLog) Errorf(string, ...any)     {}
func (e1apDiscardLog) Debugf(string, ...any)     {}
func (e1apDiscardLog) With(...any) logpkg.Logger { return logpkg.Discard() }

func TestHandleBearerContextModificationRequired_RoundTrip(t *testing.T) {
	body := roundtripDecodeE1(t, PresentInitiatingMessage,
		int64(e1apgen.IdBearerContextModificationRequired),
		&e1apgen.BearerContextModificationRequired{})
	if err := newTestMgr().HandleBearerContextModificationRequired(0, body); err != nil {
		t.Errorf("HandleBearerContextModificationRequired: %v", err)
	}
}

func TestHandleDLDataNotification_RejectsMissingMandatoryUEIDs(t *testing.T) {
	body := roundtripDecodeE1(t, PresentInitiatingMessage,
		int64(e1apgen.IdDLDataNotification),
		&e1apgen.DLDataNotification{})
	if err := newTestMgr().HandleDLDataNotification(0, body); err == nil {
		t.Fatal("HandleDLDataNotification accepted missing mandatory UE IDs")
	}
}

// TestDLDataNotification_FiresPagingTrigger — the §8.3.7 handler
// extracts the CU-CP UE E1AP ID + session count and fires the
// OnDLDataNotification paging hook.
func TestDLDataNotification_FiresPagingTrigger(t *testing.T) {
	cucp := e1apgen.GNBCUCPUEE1APID(4242)
	cuup := e1apgen.GNBCUUPUEE1APID(2424)
	notif := &e1apgen.DLDataNotification{
		ProtocolIEs: []e1apgen.DLDataNotificationIEsEntry{
			{
				Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPUEE1APID),
				Criticality: e1apgen.Criticality(CriticalityReject),
				Value: e1apgen.DLDataNotificationIEsValue{
					Present:         e1apgen.DLDataNotificationIEsValuePresentGNBCUCPUEE1APID,
					GNBCUCPUEE1APID: &cucp,
				},
			},
			{
				Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUUPUEE1APID),
				Criticality: e1apgen.Criticality(CriticalityReject),
				Value: e1apgen.DLDataNotificationIEsValue{
					Present:         e1apgen.DLDataNotificationIEsValuePresentGNBCUUPUEE1APID,
					GNBCUUPUEE1APID: &cuup,
				},
			},
		},
	}
	body := roundtripDecodeE1(t, PresentInitiatingMessage,
		int64(e1apgen.IdDLDataNotification), notif)

	m := newTestMgr()
	var gotUE uint64
	var fired bool
	m.OnDLDataNotification(func(ue uint64, _ int) { gotUE = ue; fired = true })
	if err := m.HandleDLDataNotification(0, body); err != nil {
		t.Fatalf("HandleDLDataNotification: %v", err)
	}
	if !fired {
		t.Fatal("paging trigger not fired")
	}
	if gotUE != 4242 {
		t.Fatalf("cucpUE = %d, want 4242", gotUE)
	}
}

func TestHandleULDataNotification_RoundTrip(t *testing.T) {
	body := roundtripDecodeE1(t, PresentInitiatingMessage,
		int64(e1apgen.IdULDataNotification),
		&e1apgen.ULDataNotification{})
	if err := newTestMgr().HandleULDataNotification(0, body); err != nil {
		t.Errorf("HandleULDataNotification: %v", err)
	}
}

func TestHandleMRDCDataUsageReport_RoundTrip(t *testing.T) {
	body := roundtripDecodeE1(t, PresentInitiatingMessage,
		int64(e1apgen.IdMRDCDataUsageReport),
		&e1apgen.MRDCDataUsageReport{})
	if err := newTestMgr().HandleMRDCDataUsageReport(0, body); err != nil {
		t.Errorf("HandleMRDCDataUsageReport: %v", err)
	}
}

func TestHandleCellTrafficTrace_RoundTrip(t *testing.T) {
	body := roundtripDecodeE1(t, PresentInitiatingMessage,
		int64(e1apgen.IdCellTrafficTrace),
		&e1apgen.CellTrafficTrace{})
	if err := newTestMgr().HandleCellTrafficTrace(0, body); err != nil {
		t.Errorf("HandleCellTrafficTrace: %v", err)
	}
}

func TestHandleResourceStatusUpdate_RoundTrip(t *testing.T) {
	body := roundtripDecodeE1(t, PresentInitiatingMessage,
		int64(e1apgen.IdResourceStatusReporting),
		&e1apgen.ResourceStatusUpdate{})
	if err := newTestMgr().HandleResourceStatusUpdate(0, body); err != nil {
		t.Errorf("HandleResourceStatusUpdate: %v", err)
	}
}
