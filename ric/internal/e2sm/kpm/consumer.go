// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package kpm is the Near-RT RIC consumer of E2SM-KPM Indications.
// It registers with the RIC E2AP Server as the IndicationConsumer for
// a configured RANFunctionID; on Indication arrival it parses the
// outer envelope, peels the inner KPM header + message bytes, and
// fans the parsed counters out to xApps subscribed via the Hub.
package kpm

import (
	"sync"

	kpmgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2sm-kpm"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/ric/internal/e2ap"
)

// Measurement is one decoded KPM measurement record. We surface both
// the raw bytes and the parsed Format1 header (the most common KPM
// encoding); xApps with custom decoders can re-parse Header / Message
// via codecs/gen/e2sm-kpm.
type Measurement struct {
	Assoc         sctp.AssocID
	RANFunctionID uint16
	ActionID      uint16
	SN            uint32
	Header        []byte
	Message       []byte
	// Parsed fields (populated when decoding succeeds; nil otherwise).
	HeaderFormat1 *kpmgen.E2SMKPMIndicationHeaderFormat1
	// UEReports carries the per-UE decode when the checked-in codec parses
	// Indication Message Format 2 or 3. Nil denotes the Format 1 path.
	UEReports []UEReport
	// MsgFormat records which format decoded: 1, 2 or 3 (0 when the
	// message did not parse as any known KPM format).
	MsgFormat int
}

// UEReport is one UE's decoded counters. UEID is carried by the generated
// UEID-GNB-DU choice used by this implementation.
type UEReport struct {
	UEID     uint32
	Counters map[string]uint64
}

// DecodeHeaderFormat1 attempts to decode the raw header as a
// E2SMKPMIndicationHeaderFormat1. Returns nil on failure.
func DecodeHeaderFormat1(raw []byte) *kpmgen.E2SMKPMIndicationHeaderFormat1 {
	h := &kpmgen.E2SMKPMIndicationHeaderFormat1{}
	if err := h.UnmarshalAPER(raw); err != nil {
		return nil
	}
	return h
}

// DecodeSingleMeasurement extracts the (name, value) pair from a
// per-counter Format-1 Indication Message — the shape the CU-CP
// producer emits (see ocu/internal/e2sm/kpm/asn1.go).
//
// Returns "", 0, false on decode failure.
func DecodeSingleMeasurement(raw []byte) (name string, value uint64, ok bool) {
	msg1 := &kpmgen.E2SMKPMIndicationMessageFormat1{}
	if err := msg1.UnmarshalAPER(raw); err != nil {
		return "", 0, false
	}
	if msg1.MeasInfoList == nil || len(*msg1.MeasInfoList) == 0 {
		return "", 0, false
	}
	info := (*msg1.MeasInfoList)[0]
	if info.MeasType.Present == kpmgen.MeasurementTypePresentMeasName && info.MeasType.MeasName != nil {
		name = string(*info.MeasType.MeasName)
	}
	if len(msg1.MeasData) == 0 || len(msg1.MeasData[0].MeasRecord) == 0 {
		return name, 0, name != ""
	}
	r := msg1.MeasData[0].MeasRecord[0]
	if r.Present == kpmgen.MeasurementRecordItemPresentInteger && r.Integer != nil {
		return name, uint64(*r.Integer), name != ""
	}
	return name, 0, name != ""
}

// duUEIDFrom peels the gNB-DU UE F1AP ID out of the generated UEID choice.
func duUEIDFrom(id *kpmgen.UEID) (uint32, bool) {
	if id == nil {
		return 0, false
	}
	switch id.Present {
	case kpmgen.UEIDPresentGNBDUUEID:
		if id.GNBDUUEID != nil {
			return uint32(int64(id.GNBDUUEID.GNBCUUEF1APID)), true
		}
	case kpmgen.UEIDPresentGNBUEID:
		if id.GNBUEID != nil && id.GNBUEID.GNBCUUEF1APIDList != nil {
			lst := *id.GNBUEID.GNBCUUEF1APIDList
			if len(lst) > 0 {
				return uint32(int64(lst[0].GNBCUUEF1APID)), true
			}
		}
	}
	return 0, false
}

// countersFromFormat1 flattens the generated Format-1 MeasInfoList/MeasData
// row correspondence into name → value.
func countersFromFormat1(msg *kpmgen.E2SMKPMIndicationMessageFormat1) map[string]uint64 {
	out := make(map[string]uint64)
	if msg.MeasInfoList == nil {
		return out
	}
	info := *msg.MeasInfoList
	for i, it := range info {
		if it.MeasType.Present != kpmgen.MeasurementTypePresentMeasName || it.MeasType.MeasName == nil {
			continue
		}
		if i >= len(msg.MeasData) || len(msg.MeasData[i].MeasRecord) == 0 {
			continue
		}
		r := msg.MeasData[i].MeasRecord[0]
		if r.Present == kpmgen.MeasurementRecordItemPresentInteger && r.Integer != nil {
			out[string(*it.MeasType.MeasName)] = uint64(*r.Integer)
		}
	}
	return out
}

// DecodeUEReportsFormat3 decodes an E2SM-KPM Indication Message
// Format 3: one UEMeasurementReportItem per UE, each
// carrying a nested Format-1 report. Returns nil,false when the
// bytes do not parse (or fail the semantic guard — every item must
// carry a decodable UE ID).
func DecodeUEReportsFormat3(raw []byte) ([]UEReport, bool) {
	msg := &kpmgen.E2SMKPMIndicationMessageFormat3{}
	if err := msg.UnmarshalAPER(raw); err != nil {
		return nil, false
	}
	if len(msg.UeMeasReportList) == 0 {
		return nil, false
	}
	out := make([]UEReport, 0, len(msg.UeMeasReportList))
	for i := range msg.UeMeasReportList {
		it := &msg.UeMeasReportList[i]
		id, ok := duUEIDFrom(&it.UeID)
		if !ok {
			return nil, false
		}
		out = append(out, UEReport{UEID: id, Counters: countersFromFormat1(&it.MeasReport)})
	}
	return out, true
}

// DecodeUEReportsFormat2 decodes an E2SM-KPM Indication Message
// Format 2. The producer/consumer record layout
// (documented on the O-DU builder): MeasData holds one item per
// granularity period (this stack emits exactly one), whose
// MeasurementRecord lists one value per (measurement, matched UE)
// pair — measurement-major in MeasCondUEidList order, UE-minor in
// each item's MatchingUEidList order.
func DecodeUEReportsFormat2(raw []byte) ([]UEReport, bool) {
	msg := &kpmgen.E2SMKPMIndicationMessageFormat2{}
	if err := msg.UnmarshalAPER(raw); err != nil {
		return nil, false
	}
	if len(msg.MeasCondUEidList) == 0 || len(msg.MeasData) == 0 {
		return nil, false
	}
	record := msg.MeasData[0].MeasRecord
	byUE := make(map[uint32]map[string]uint64)
	var order []uint32
	idx := 0
	for i := range msg.MeasCondUEidList {
		cond := &msg.MeasCondUEidList[i]
		if cond.MeasType.Present != kpmgen.MeasurementTypePresentMeasName || cond.MeasType.MeasName == nil {
			return nil, false
		}
		name := string(*cond.MeasType.MeasName)
		if cond.MatchingUEidList == nil {
			continue
		}
		for _, ue := range *cond.MatchingUEidList {
			id, ok := duUEIDFrom(&ue.UeID)
			if !ok || idx >= len(record) {
				return nil, false
			}
			r := record[idx]
			idx++
			if r.Present != kpmgen.MeasurementRecordItemPresentInteger || r.Integer == nil {
				continue
			}
			if _, seen := byUE[id]; !seen {
				byUE[id] = make(map[string]uint64)
				order = append(order, id)
			}
			byUE[id][name] = uint64(*r.Integer)
		}
	}
	if len(order) == 0 {
		return nil, false
	}
	out := make([]UEReport, 0, len(order))
	for _, id := range order {
		out = append(out, UEReport{UEID: id, Counters: byUE[id]})
	}
	return out, true
}

// decodeMessage classifies the opaque message bytes. The bare-format
// convention (no E2SM-KPM-IndicationMessage CHOICE wrapper — the
// generated codec renders that CHOICE as interface{}, see
// codecs/gen/e2sm-kpm) means the format tag is not on the wire, so we
// probe: Format 3, then Format 2 — both guarded by UE-ID semantic
// validation — then fall back to Format 1.
func decodeMessage(raw []byte) (int, []UEReport) {
	if len(raw) == 0 {
		return 0, nil
	}
	if reports, ok := DecodeUEReportsFormat3(raw); ok {
		return 3, reports
	}
	if reports, ok := DecodeUEReportsFormat2(raw); ok {
		return 2, reports
	}
	msg1 := &kpmgen.E2SMKPMIndicationMessageFormat1{}
	if err := msg1.UnmarshalAPER(raw); err == nil {
		return 1, nil
	}
	return 0, nil
}

// Sink is the per-measurement callback xApps register.
type Sink func(Measurement)

// Consumer wraps a RIC e2ap.IndicationConsumer subscription.
type Consumer struct {
	fnID  uint16
	mu    sync.RWMutex
	sinks []Sink
}

// NewConsumer constructs a Consumer bound to a RAN function ID and
// registers it with the E2AP server.
func NewConsumer(srv *e2ap.Server, fnID uint16) *Consumer {
	c := &Consumer{fnID: fnID}
	srv.SetIndicationConsumer(fnID, c)
	return c
}

// Subscribe adds a sink for parsed KPM measurements.
func (c *Consumer) Subscribe(s Sink) {
	c.mu.Lock()
	c.sinks = append(c.sinks, s)
	c.mu.Unlock()
}

// OnIndication implements e2ap.IndicationConsumer.
func (c *Consumer) OnIndication(assoc sctp.AssocID, pdu *e2ap.DecodedPDU) {
	parsed, ok := e2ap.ParseIndication(pdu)
	if !ok {
		return
	}
	m := Measurement{
		Assoc:         assoc,
		RANFunctionID: parsed.RANFunctionID,
		ActionID:      parsed.ActionID,
		SN:            parsed.SN,
		Header:        parsed.Header,
		Message:       parsed.Message,
		HeaderFormat1: DecodeHeaderFormat1(parsed.Header),
	}
	m.MsgFormat, m.UEReports = decodeMessage(parsed.Message)
	c.mu.RLock()
	sinks := make([]Sink, len(c.sinks))
	copy(sinks, c.sinks)
	c.mu.RUnlock()
	for _, s := range sinks {
		s(m)
	}
}
