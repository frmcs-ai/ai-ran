// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// S-NG-RAN node Counter Check (TS 38.423 §8.3.8): the M-NG-RAN node
// sends the DC bearers' PDCP COUNT pairs; the S-NG-RAN node compares
// them against what its own data path observed and reports
// discrepancies to OAM (here: warning log and counter). Both
// legs to the live C-data-path COUNTs delivered over the E1 bridge
// (see e1ap/countercheck.go).
package xnap

import (
	"fmt"

	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
)

// BearerCount is one DC bearer's COUNT pair (full 32-bit COUNTs).
type BearerCount struct {
	DRBID uint8
	UL    uint32
	DL    uint32
}

// PDCPCountSource resolves the local data-path COUNTs for one DC
// bearer, keyed by the SN-side UE XnAP ID. Wired by main to the
// E1-bridged count cache. ok=false means "no local knowledge" —
// the bearer is skipped, not flagged.
type PDCPCountSource func(snUEID uint32, drbID uint8) (ul, dl uint32, ok bool)

// SetPDCPCountSource installs the local count resolver used when
// this node handles an incoming counter check as the SN.
func (p *Peer) SetPDCPCountSource(src PDCPCountSource) {
	p.mu.Lock()
	p.countSource = src
	p.mu.Unlock()
}

// OnCounterCheckMismatch registers the observer fired once per
// mismatching bearer (TS 33.501 §6.13 — potential packet insertion).
func (p *Peer) OnCounterCheckMismatch(fn func(snUEID uint32, drbID uint8)) {
	p.mu.Lock()
	p.counterMismatchCB = fn
	p.mu.Unlock()
}

// SendSNodeCounterCheckRequest is the MN-side originator (§8.3.8):
// report the given bearers' COUNTs to the SN for verification.
func (p *Peer) SendSNodeCounterCheckRequest(mnUEID, snUEID uint32, bearers []BearerCount) error {
	if len(bearers) == 0 {
		return fmt.Errorf("xnap: counter check needs >=1 bearer (§9.1.2.19)")
	}
	pdu := BuildSNodeCounterCheckRequest(mnUEID, snUEID, bearers)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcSNCounterCheck, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return p.sendOnStream(0, enc)
}

// BuildSNodeCounterCheckRequest assembles the §9.1.2.19 PDU. Split
// from Send for testability.
func BuildSNodeCounterCheckRequest(mnUEID, snUEID uint32, bearers []BearerCount) *xnapgen.SNodeCounterCheckRequest {
	pdu := &xnapgen.SNodeCounterCheckRequest{}
	mn := xnapgen.NGRANnodeUEXnAPID(mnUEID)
	sn := xnapgen.NGRANnodeUEXnAPID(snUEID)
	list := make(xnapgen.BearersSubjectToCounterCheckList, 0, len(bearers))
	for _, b := range bearers {
		list = append(list, xnapgen.BearersSubjectToCounterCheckItem{
			DrbID:   xnapgen.DRBID(b.DRBID),
			UlCount: int64(b.UL),
			DlCount: int64(b.DL),
		})
	}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs,
		xnapgen.SNodeCounterCheckRequestIEsEntry{
			Id:          xnapgen.ProtocolIEID(xnapgen.IdMNGRANnodeUEXnAPID),
			Criticality: xnapgen.Criticality(CriticalityReject),
			Value: xnapgen.SNodeCounterCheckRequestIEsValue{
				Present:           xnapgen.SNodeCounterCheckRequestIEsValuePresentNGRANnodeUEXnAPID,
				NGRANnodeUEXnAPID: &mn,
			},
		},
		xnapgen.SNodeCounterCheckRequestIEsEntry{
			Id:          xnapgen.ProtocolIEID(xnapgen.IdSNGRANnodeUEXnAPID),
			Criticality: xnapgen.Criticality(CriticalityReject),
			Value: xnapgen.SNodeCounterCheckRequestIEsValue{
				Present:           xnapgen.SNodeCounterCheckRequestIEsValuePresentNGRANnodeUEXnAPID,
				NGRANnodeUEXnAPID: &sn,
			},
		},
		xnapgen.SNodeCounterCheckRequestIEsEntry{
			Id:          xnapgen.ProtocolIEID(xnapgen.IdBearersSubjectToCounterCheck),
			Criticality: xnapgen.Criticality(CriticalityIgnore),
			Value: xnapgen.SNodeCounterCheckRequestIEsValue{
				Present:                          xnapgen.SNodeCounterCheckRequestIEsValuePresentBearersSubjectToCounterCheckList,
				BearersSubjectToCounterCheckList: &list,
			},
		},
	)
	return pdu
}
