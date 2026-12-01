// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Ph 65 — F1 downlink handler IE extraction: Paging identity → 10-bit
// index derivation, SI Delivery SItype list.

package f1ap

import (
	"testing"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

type capturePaging struct {
	idx []byte
	drx int64
	n   int
}

func (c *capturePaging) OnPaging(req PagingRequest) error {
	c.idx = []byte{byte(req.IdentityIndex >> 8), byte(req.IdentityIndex)}
	c.drx = req.DRX
	c.n++
	return nil
}

type captureSI struct{ types []int64 }

func (c *captureSI) OnSIDelivery(siType int64, _ []byte) {
	c.types = append(c.types, siType)
}

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	return &Manager{log: nopLog{}, ues: newUETable()}
}

type nopLog struct{}

func (nopLog) Infof(string, ...any)      {}
func (nopLog) Warnf(string, ...any)      {}
func (nopLog) Errorf(string, ...any)     {}
func (nopLog) Debugf(string, ...any)     {}
func (nopLog) With(...any) logpkg.Logger { return logpkg.Discard() }

func encodePagingBody(t *testing.T, pdu *f1apgen.Paging) []byte {
	t.Helper()
	enc, err := EncodePDU(PresentInitiatingMessage, ProcPaging, CriticalityIgnore, pdu)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return dec.Body
}

// TestHandlePaging_IRNTIIdentity covers the RAN-paging interop with
// the CU's Ph 59 sender: PagingIdentity carries a 40-bit I-RNTI and
// the DU derives the 10-bit paging index from its low bits.
func TestHandlePaging_IRNTIIdentity(t *testing.T) {
	m := newTestManager(t)
	sink := &capturePaging{}
	m.SetPagingHandler(sink)

	drx := f1apgen.PagingDRX(0) // v32
	pdu := &f1apgen.Paging{}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs,
		f1apgen.PagingIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdPagingIdentity),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.PagingIEsValue{
				Present: f1apgen.PagingIEsValuePresentPagingIdentity,
				PagingIdentity: &f1apgen.PagingIdentity{
					Present: f1apgen.PagingIdentityPresentRANUEPagingIdentity,
					RANUEPagingIdentity: &f1apgen.RANUEPagingIdentity{
						// I-RNTI 0x0000000487 → 0x487 mod 1024 = 0x087
						IRNTI: runtime.BitString{Bytes: []byte{0, 0, 0, 0x04, 0x87}, BitLength: 40},
					},
				},
			},
		},
		f1apgen.PagingIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdPagingDRX),
			Criticality: f1apgen.Criticality(CriticalityIgnore),
			Value: f1apgen.PagingIEsValue{
				Present:   f1apgen.PagingIEsValuePresentPagingDRX,
				PagingDRX: &drx,
			},
		},
	)
	if err := m.HandlePaging(encodePagingBody(t, pdu)); err != nil {
		t.Fatalf("HandlePaging: %v", err)
	}
	if sink.n != 1 {
		t.Fatalf("paging sink calls: got %d, want 1", sink.n)
	}
	if len(sink.idx) != 2 || sink.idx[0] != 0x00 || sink.idx[1] != 0x87 {
		t.Errorf("derived index: got %x, want 0087", sink.idx)
	}
	if sink.drx != 0 {
		t.Errorf("drx: got %d, want 0 (v32)", sink.drx)
	}
}

// TestHandleSIDelivery_TypeList pins the §9.2.10 SItype extraction:
// one sink call per requested type.
func TestHandleSIDelivery_TypeList(t *testing.T) {
	m := newTestManager(t)
	sink := &captureSI{}
	m.SetSIDeliveryHandler(sink)

	tx := f1apgen.TransactionID(1)
	list := f1apgen.SItypeList{{SItype: 2}, {SItype: 5}}
	pdu := &f1apgen.SystemInformationDeliveryCommand{}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs,
		f1apgen.SystemInformationDeliveryCommandIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.SystemInformationDeliveryCommandIEsValue{
				Present:       f1apgen.SystemInformationDeliveryCommandIEsValuePresentTransactionID,
				TransactionID: &tx,
			},
		},
		f1apgen.SystemInformationDeliveryCommandIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdSItypeList),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.SystemInformationDeliveryCommandIEsValue{
				Present:    f1apgen.SystemInformationDeliveryCommandIEsValuePresentSItypeList,
				SItypeList: &list,
			},
		},
	)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcSystemInformationDelivery, CriticalityIgnore, pdu)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if err := m.HandleSIDelivery(dec.Body); err != nil {
		t.Fatalf("HandleSIDelivery: %v", err)
	}
	if len(sink.types) != 2 || sink.types[0] != 2 || sink.types[1] != 5 {
		t.Errorf("SI types: got %v, want [2 5]", sink.types)
	}
}
