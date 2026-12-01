// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// UE-level E2SM-KPM indication support.
//
// O-RAN.WG3.TS.E2SM-KPM-R003-v03.00 defines three report granularities
// the DU can serve (§7.8, RIC Report Style list):
//
//   - Style 1 "E2 Node Measurement"                → IndMsg Format 1 (§8.2.1.4.1)
//   - Style 2 "E2 Node Measurement for a single UE"→ IndMsg Format 1 scoped to one UE
//   - Style 3 "Condition-based, UE-level"          → IndMsg Format 2 (§8.2.1.4.2)
//   - Style 4/5 "UE-level, per-UE reports"         → IndMsg Format 3 (§8.2.1.4.3)
//
// This file adds the per-UE collection surface plus the Format 2 / 3
// message builders; kpm.go's Produce selects the format from the
// subscription's Action Definition.
//
// UE identity: every per-UE record is keyed by the gNB-DU UE F1AP ID
// carried in the UEID CHOICE as UEID-GNB-DU (E2SM common IEs
// §6.2.2.6) — the only UE handle an O-DU owns natively.
package kpm

import (
	"time"

	kpmgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2sm-kpm"
)

// UESample is one UE's counter snapshot.
type UESample struct {
	// UEID is the gNB-DU UE F1AP ID (E2SM common §6.2.2.6,
	// UEID-GNB-DU.gNB-CU-UE-F1AP-ID as encoded by the F1AP layer).
	UEID uint32
	// Counters maps a name from the local E2SM-KPM measurement catalogue
	// to its value.
	Counters map[string]uint64
}

// PerUECounterSource is the optional extension a CounterSource can
// implement to serve UE-level subscriptions. It is intentionally a
// separate interface (checked via type assertion) so existing
// CounterSource implementors keep compiling.
//
// Plumbing point: kpm.Source implements it via SetUESample - the DU
// bridge publishes per-UE counters there each granularity period: the
// data-path tallies and the scheduler's own per-UE measurements
// (bridge.PerUEStats, plan_ue_kpi).
type PerUECounterSource interface {
	// PerUECounters returns one sample per tracked UE, sorted by
	// ascending UEID (deterministic emission order for tests and
	// pcap diffing).
	PerUECounters() []UESample
}

// duUEID builds the UEID CHOICE for a DU-owned UE per E2SM common
// §6.2.2.6 (UEID-GNB-DU).
func duUEID(ueID uint32) kpmgen.UEID {
	return kpmgen.UEID{
		Present: kpmgen.UEIDPresentGNBDUUEID,
		GNBDUUEID: &kpmgen.UEIDGNBDU{
			GNBCUUEF1APID: kpmgen.GNBCUUEF1APID(int64(ueID)),
		},
	}
}

// buildIndicationMessageFormat3 assembles an
// E2SM-KPM-IndicationMessage-Format 3 (§8.2.1.4.3): one
// UEMeasurementReportItem per UE, each carrying the UEID plus a
// complete Format 1 measurement report for that UE.
func buildIndicationMessageFormat3(samples []UESample, period time.Duration) *kpmgen.E2SMKPMIndicationMessageFormat3 {
	list := make(kpmgen.UEMeasurementReportList, 0, len(samples))
	for _, s := range samples {
		list = append(list, kpmgen.UEMeasurementReportItem{
			UeID:       duUEID(s.UEID),
			MeasReport: *buildIndicationMessageFormat1(s.Counters, period),
		})
	}
	return &kpmgen.E2SMKPMIndicationMessageFormat3{UeMeasReportList: list}
}

// buildIndicationMessageFormat2 assembles an
// E2SM-KPM-IndicationMessage-Format 2 (§8.2.1.4.2, condition-based
// UE-level report):
//
//   - MeasCondUEidList: one MeasurementCondUEidItem per measurement
//     type (union across UEs, name-sorted), each echoing the matching
//     condition (bare noLabel MeasurementLabel per §8.3.11 — the DU
//     matched "all UEs") and the MatchingUEidList of UEs that
//     reported that measurement, UEID-ascending.
//   - MeasData: one MeasurementDataItem for the (single) granularity
//     period, whose MeasurementRecord holds one item per
//     (measurement, UE) pair — measurement-major, UE-minor, in
//     MeasCondUEidList / MatchingUEidList order. §8.2.1.4.2 leaves
//     the record ordering to the measData/measCondUEidList index
//     correspondence; this producer and the RIC consumer share this
//     deterministic layout.
func buildIndicationMessageFormat2(samples []UESample, period time.Duration) *kpmgen.E2SMKPMIndicationMessageFormat2 {
	// Union of measurement names, sorted.
	nameSet := make(map[string]struct{})
	for _, s := range samples {
		for n := range s.Counters {
			nameSet[n] = struct{}{}
		}
	}
	nameOrder := make(map[string]uint64, len(nameSet))
	for n := range nameSet {
		nameOrder[n] = 0
	}
	names := sortedKeys(nameOrder)

	condList := make(kpmgen.MeasurementCondUEidList, 0, len(names))
	record := make(kpmgen.MeasurementRecord, 0, len(names)*len(samples))
	for _, name := range names {
		meas := kpmgen.MeasurementTypeName(name)
		matched := make(kpmgen.MatchingUEidList, 0, len(samples))
		// samples arrive UEID-ascending (PerUECounterSource contract).
		for _, s := range samples {
			v, ok := s.Counters[name]
			if !ok {
				continue
			}
			matched = append(matched, kpmgen.MatchingUEidItem{UeID: duUEID(s.UEID)})
			val := int64(v)
			record = append(record, kpmgen.MeasurementRecordItem{
				Present: kpmgen.MeasurementRecordItemPresentInteger,
				Integer: &val,
			})
		}
		if len(matched) == 0 {
			continue
		}
		condList = append(condList, kpmgen.MeasurementCondUEidItem{
			MeasType: kpmgen.MeasurementType{
				Present:  kpmgen.MeasurementTypePresentMeasName,
				MeasName: &meas,
			},
			// Bare noLabel condition per §8.3.11 / §8.3.27: the DU
			// applied no sub-counter label filter.
			MatchingCond: kpmgen.MatchingCondList{{
				MatchingCondChoice: kpmgen.MatchingCondItemChoice{
					Present:   kpmgen.MatchingCondItemChoicePresentMeasLabel,
					MeasLabel: bareNoLabel(),
				},
			}},
			MatchingUEidList: &matched,
		})
	}

	gp := kpmgen.GranularityPeriod(int64(period / time.Millisecond))
	return &kpmgen.E2SMKPMIndicationMessageFormat2{
		MeasData:         kpmgen.MeasurementData{{MeasRecord: record}},
		MeasCondUEidList: condList,
		GranulPeriod:     &gp,
	}
}

// bareNoLabel returns the MeasurementLabel with noLabel=true(0) per
// §8.3.11 — "no label applies to the measured quantity".
func bareNoLabel() *kpmgen.MeasurementLabel {
	no := int64(0)
	return &kpmgen.MeasurementLabel{NoLabel: &no}
}

// ── Action-Definition classification ─────────────────────────────

// ueScope describes what the subscription's Action Definition asked
// for, resolved by classifyActionDefinition.
type ueScope int

const (
	scopeCell      ueScope = iota // Style 1 → IndMsg Format 1 (cell)
	scopeSingleUE                 // Style 2 → IndMsg Format 1 (one UE)
	scopeCondition                // Style 3 → IndMsg Format 2
	scopeMultiUE                  // Style 4/5 → IndMsg Format 3
)

// classifyActionDefinition probes the opaque Action Definition OCTET
// STRING against the E2SM-KPM Action Definition formats (§8.2.1.2.x).
//
// The E2AP layer hands us the Definition verbatim (it is opaque per
// O-RAN.WG3.E2AP §9.2.12); the E2SM-KPM outer
// E2SM-KPM-ActionDefinition wrapper cannot be decoded by the
// generated codec (its CHOICE is emitted as interface{}), so — like
// the rest of this repo's E2SM plumbing — producer and consumer agree
// to carry the bare per-format struct. Probe order goes from the most
// structurally-constrained format to the least, each candidate decode
// validated semantically before being accepted:
//
//	Format 3 (§8.2.1.2.3, condition-based)  → scopeCondition
//	Format 5 (§8.2.1.2.5, ≥2 explicit UEs)  → scopeMultiUE
//	Format 2 (§8.2.1.2.2, single UE)        → scopeSingleUE
//	anything else (incl. empty)             → scopeCell
func classifyActionDefinition(def []byte) (ueScope, *kpmgen.E2SMKPMActionDefinitionFormat2, []uint32) {
	if len(def) == 0 {
		return scopeCell, nil, nil
	}

	f3 := &kpmgen.E2SMKPMActionDefinitionFormat3{}
	if err := f3.UnmarshalAPER(def); err == nil && validCondList(f3.MeasCondList) {
		return scopeCondition, nil, nil
	}

	f5 := &kpmgen.E2SMKPMActionDefinitionFormat5{}
	if err := f5.UnmarshalAPER(def); err == nil && len(f5.MatchingUEidList) >= 2 {
		ids := make([]uint32, 0, len(f5.MatchingUEidList))
		valid := true
		for _, it := range f5.MatchingUEidList {
			id, ok := ueIDFromChoice(&it.UeID)
			if !ok {
				valid = false
				break
			}
			ids = append(ids, id)
		}
		if valid && validInfoList(f5.SubscriptionInfo.MeasInfoList) {
			return scopeMultiUE, nil, ids
		}
	}

	f2 := &kpmgen.E2SMKPMActionDefinitionFormat2{}
	if err := f2.UnmarshalAPER(def); err == nil {
		if _, ok := ueIDFromChoice(&f2.UeID); ok && validInfoList(f2.SubscriptInfo.MeasInfoList) {
			return scopeSingleUE, f2, nil
		}
	}

	return scopeCell, nil, nil
}

// ueIDFromChoice extracts the DU-actionable 32-bit UE handle from the
// UEID CHOICE (§6.2.2.6). Only the gNB-DU arm is native; the gNB arm
// is accepted via its first gNB-CU-UE-F1AP-ID.
func ueIDFromChoice(id *kpmgen.UEID) (uint32, bool) {
	if id == nil {
		return 0, false
	}
	switch id.Present {
	case kpmgen.UEIDPresentGNBDUUEID:
		if id.GNBDUUEID != nil {
			return uint32(int64(id.GNBDUUEID.GNBCUUEF1APID)), true
		}
	case kpmgen.UEIDPresentGNBUEID:
		// The gNB arm carries the CU's view; the F1AP ID list is the
		// handle a DU can act on (same fallback as the RC handler).
		if id.GNBUEID != nil && id.GNBUEID.GNBCUUEF1APIDList != nil {
			lst := *id.GNBUEID.GNBCUUEF1APIDList
			if len(lst) > 0 {
				return uint32(int64(lst[0].GNBCUUEF1APID)), true
			}
		}
	}
	return 0, false
}

// validCondList sanity-checks a decoded MeasurementCondList so that a
// mis-probed buffer (a Format 1/2 payload that happened to satisfy
// the Format 3 APER grammar) is not accepted.
func validCondList(l kpmgen.MeasurementCondList) bool {
	if len(l) == 0 {
		return false
	}
	for _, it := range l {
		if !validMeasType(&it.MeasType) {
			return false
		}
	}
	return true
}

// validInfoList applies the same semantic guard to a
// MeasurementInfoList.
func validInfoList(l kpmgen.MeasurementInfoList) bool {
	if len(l) == 0 {
		return false
	}
	for _, it := range l {
		if !validMeasType(&it.MeasType) {
			return false
		}
	}
	return true
}

// validMeasType accepts measName (printable ASCII, 1..150 per the
// MeasurementTypeName size constraint) or measID (1..65536).
func validMeasType(t *kpmgen.MeasurementType) bool {
	switch t.Present {
	case kpmgen.MeasurementTypePresentMeasName:
		if t.MeasName == nil {
			return false
		}
		s := string(*t.MeasName)
		if len(s) == 0 || len(s) > 150 {
			return false
		}
		for i := 0; i < len(s); i++ {
			if s[i] < 0x20 || s[i] > 0x7e {
				return false
			}
		}
		return true
	case kpmgen.MeasurementTypePresentMeasID:
		return t.MeasID != nil && int64(*t.MeasID) >= 1 && int64(*t.MeasID) <= 65536
	}
	return false
}

// filterSamples keeps only the samples whose UEID appears in ids
// (subscription-pinned UE list, Style 5 §8.2.1.2.5). Empty ids keeps
// everything (condition-based styles match all tracked UEs — this
// DU's only supported matching condition is "no label filter").
func filterSamples(samples []UESample, ids []uint32) []UESample {
	if len(ids) == 0 {
		return samples
	}
	want := make(map[uint32]struct{}, len(ids))
	for _, id := range ids {
		want[id] = struct{}{}
	}
	out := make([]UESample, 0, len(samples))
	for _, s := range samples {
		if _, ok := want[s.UEID]; ok {
			out = append(out, s)
		}
	}
	return out
}
