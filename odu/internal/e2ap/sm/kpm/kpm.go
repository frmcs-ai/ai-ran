// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package kpm implements the E2 KPM Service Model (E2SM-KPM-R004 v07)
// as an IndicationSource that the E2AP Manager can register against a
// RAN-function ID.
package kpm

import (
	"encoding/binary"
	"fmt"
	"sync/atomic"
	"time"

	kpmgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2sm-kpm"
	"github.com/mmt/mmt-studio-gnb/odu/internal/e2ap"
)

// CounterSource is what KPM asks the bridge for. The Indicator
// produces one MeasurementInfoItem per counter name in the sample
// and one MeasurementRecordItem per scalar value.
type CounterSource interface {
	// CellCounters returns a flat map of measurement-name → uint64
	// for the cell identified by NR-CGI. Names come from the local per-SM
	// catalogue carried through the checked-in E2SM-KPM ASN.1 types.
	CellCounters(nrcgi []byte) map[string]uint64

	// UECounters returns per-UE counters when the subscription's
	// Action specifies UE-level granularity.
	UECounters(ueIDs [][]byte) map[string]uint64
}

// Identity is deployment-owned KPM Indication Header metadata.
type Identity struct {
	SenderName string
	SenderType string
	VendorName string
}

// Indicator implements e2ap.IndicationSource. One instance per
// E2AP Manager.
type Indicator struct {
	src        CounterSource
	sn         uint32
	period     time.Duration
	senderName string // populated into IndicationHeaderFormat1.SenderName
	senderType string // populated into IndicationHeaderFormat1.SenderType
	vendorName string
}

// New constructs an Indicator backed by `src`. `period` is the
// granularity period reported in IndicationMessageFormat1 (the
// subscription's Reporting Period is enforced upstream by the
// E2AP Manager scheduler).
func New(src CounterSource, period time.Duration, identity Identity) (*Indicator, error) {
	if src == nil {
		return nil, fmt.Errorf("kpm: counter source is required")
	}
	// Checked-in codecs/api/asn1/e2sm-kpm/E2SM-KPM-IEs.asn defines
	// GranularityPeriod as milliseconds in 1..4294967295.
	maxPeriod := time.Duration(^uint32(0)) * time.Millisecond
	if period < time.Millisecond || period > maxPeriod || period%time.Millisecond != 0 {
		return nil, fmt.Errorf("kpm: period must be whole milliseconds in 1..4294967295")
	}
	if identity.SenderName == "" || len(identity.SenderName) > 400 {
		return nil, fmt.Errorf("kpm: sender name must contain 1..400 bytes")
	}
	if identity.SenderType == "" || len(identity.SenderType) > 8 {
		return nil, fmt.Errorf("kpm: sender type must contain 1..8 bytes")
	}
	if identity.VendorName == "" || len(identity.VendorName) > 32 {
		return nil, fmt.Errorf("kpm: vendor name must contain 1..32 bytes")
	}

	return &Indicator{
		src:        src,
		period:     period,
		senderName: identity.SenderName, senderType: identity.SenderType, vendorName: identity.VendorName,
	}, nil
}

// SetIdentity overrides the Indication Header senderName/Type and
// vendor at runtime — called by the bridge once it knows the gNB-DU
// identity.
func (i *Indicator) SetIdentity(senderName, senderType, vendor string) {
	if senderName != "" {
		i.senderName = senderName
	}
	if senderType != "" {
		i.senderType = senderType
	}
	if vendor != "" {
		i.vendorName = vendor
	}
}

// Produce implements e2ap.IndicationSource. It samples the
// CounterSource, builds an E2SM-KPM-IndicationHeader-Format1 and
// E2SM-KPM-IndicationMessage-Format1, and returns their APER
// encodings.
func (i *Indicator) Produce(sub *e2ap.Subscription, action e2ap.SubscribedAction) (header, message []byte, sn uint32, err error) {
	sn = atomic.AddUint32(&i.sn, 1)

	// ── Header: Format 1.
	hdr := &kpmgen.E2SMKPMIndicationHeaderFormat1{
		ColletStartTime: encodeTimestamp(time.Now()),
	}
	if i.senderName != "" {
		v := i.senderName
		hdr.SenderName = &v
	}
	if i.senderType != "" {
		v := i.senderType
		hdr.SenderType = &v
	}
	if i.vendorName != "" {
		v := i.vendorName
		hdr.VendorName = &v
	}
	header, err = hdr.MarshalAPER()
	if err != nil {
		return nil, nil, sn, fmt.Errorf("kpm: marshal header format 1: %w", err)
	}

	// ── Message: format per the subscription's Action Definition.
	// §7.8 maps Report Styles to Indication Message formats:
	// Style 1 → Format 1 (cell), Style 2 → Format 1 (single UE),
	// Style 3 → Format 2 (condition-based UE-level, §8.2.1.4.2),
	// Style 4/5 → Format 3 (per-UE reports, §8.2.1.4.3).
	scope, singleUE, pinnedUEs := classifyActionDefinition(action.Definition)

	// UE-level scopes need a per-UE source; degrade to cell scope
	// when the wired CounterSource is cell-only (see
	// PerUECounterSource for the plumbing contract).
	perUE, hasPerUE := i.src.(PerUECounterSource)
	if scope != scopeCell && !hasPerUE {
		scope = scopeCell
	}

	switch scope {
	case scopeCondition:
		// §8.2.1.4.2 — condition-based, UE-level (Format 2).
		msg := buildIndicationMessageFormat2(perUE.PerUECounters(), i.period)
		message, err = msg.MarshalAPER()
		if err != nil {
			return nil, nil, sn, fmt.Errorf("kpm: marshal message format 2: %w", err)
		}
	case scopeMultiUE:
		// §8.2.1.4.3 — per-UE measurement reports (Format 3),
		// restricted to the subscription's pinned UE list.
		samples := filterSamples(perUE.PerUECounters(), pinnedUEs)
		msg := buildIndicationMessageFormat3(samples, i.period)
		message, err = msg.MarshalAPER()
		if err != nil {
			return nil, nil, sn, fmt.Errorf("kpm: marshal message format 3: %w", err)
		}
	case scopeSingleUE:
		// Style 2 — single-UE report, still Format 1 per §7.8.
		ueID, _ := ueIDFromChoice(&singleUE.UeID)
		samples := filterSamples(perUE.PerUECounters(), []uint32{ueID})
		counters := map[string]uint64{}
		if len(samples) > 0 {
			counters = samples[0].Counters
		}
		msg := buildIndicationMessageFormat1(counters, i.period)
		message, err = msg.MarshalAPER()
		if err != nil {
			return nil, nil, sn, fmt.Errorf("kpm: marshal message format 1: %w", err)
		}
	default:
		// Style 1 — cell-scoped Format 1 (§8.2.1.4.1).
		counters := i.src.CellCounters(action.Definition)
		msg := buildIndicationMessageFormat1(counters, i.period)
		message, err = msg.MarshalAPER()
		if err != nil {
			return nil, nil, sn, fmt.Errorf("kpm: marshal message format 1: %w", err)
		}
	}
	_ = sub
	return header, message, sn, nil
}

// buildIndicationMessageFormat1 turns a name->value sample into a
// MeasurementInfoList + MeasurementData pair. Each measurement gets
// one MeasurementInfoItem (by name) and one MeasurementRecord with a
// single integer value.
func buildIndicationMessageFormat1(counters map[string]uint64, period time.Duration) *kpmgen.E2SMKPMIndicationMessageFormat1 {
	infoList := make(kpmgen.MeasurementInfoList, 0, len(counters))
	data := make(kpmgen.MeasurementData, 0, len(counters))

	// Deterministic order helps tests + diff reviews against pcaps.
	names := sortedKeys(counters)
	for _, name := range names {
		// MeasurementInfoItem
		meas := kpmgen.MeasurementTypeName(name)
		infoList = append(infoList, kpmgen.MeasurementInfoItem{
			MeasType: kpmgen.MeasurementType{
				Present:  kpmgen.MeasurementTypePresentMeasName,
				MeasName: &meas,
			},
			LabelInfoList: kpmgen.LabelInfoList{
				{MeasLabel: kpmgen.MeasurementLabel{}}, // bare label per §6.1.x
			},
		})
		// MeasurementDataItem with a single integer value
		val := int64(counters[name])
		recItem := kpmgen.MeasurementRecordItem{
			Present: kpmgen.MeasurementRecordItemPresentInteger,
			Integer: &val,
		}
		data = append(data, kpmgen.MeasurementDataItem{
			MeasRecord: kpmgen.MeasurementRecord{recItem},
		})
	}

	gp := kpmgen.GranularityPeriod(int64(period / time.Millisecond))
	return &kpmgen.E2SMKPMIndicationMessageFormat1{
		MeasData:     data,
		MeasInfoList: &infoList,
		GranulPeriod: &gp,
	}
}

// encodeTimestamp fills the checked-in eight-byte E2SM-KPM TimeStamp using
// this implementation's NTP64 wire convention for ColletStartTime.
func encodeTimestamp(t time.Time) kpmgen.TimeStamp {
	var b [8]byte
	// Top 32 bits: seconds since epoch; bottom 32 bits: fractional.
	secs := uint32(t.Unix())
	nsec := uint32(t.Nanosecond())
	binary.BigEndian.PutUint32(b[:4], secs)
	binary.BigEndian.PutUint32(b[4:], nsec)
	return kpmgen.TimeStamp(b[:])
}

// sortedKeys is a small alloc-free name sort for deterministic
// emission order.
func sortedKeys(m map[string]uint64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	// insertion sort — N is small (typical 5–50 counters).
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j-1] > out[j]; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}
