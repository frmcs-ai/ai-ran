package sib

import (
	"fmt"
	"sort"

	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

// TS 38.331 PUCCH-Config: "dl-DataToUL-ACK SEQUENCE (SIZE (1..8)) OF INTEGER
// (0..15)" - the k1 values a DCI format 1_1 indexes with its PDSCH-to-
// HARQ_feedback timing indicator (TS 38.213 9.2.3).
const (
	dlDataToULACKMaxEntries = 8
	dlDataToULACKMaxValue   = 15
)

// WithDLDataToULACKList sets the k1 set the RRCSetup signals and the
// scheduler indexes, checked against the ASN.1 range.
func (c RRCSetupConfig) WithDLDataToULACKList(list []int64) (RRCSetupConfig, error) {
	if len(list) == 0 || len(list) > dlDataToULACKMaxEntries {
		return c, fmt.Errorf("dl-DataToUL-ACK: %d entries, TS 38.331 PUCCH-Config holds 1..%d", len(list), dlDataToULACKMaxEntries)
	}
	for _, v := range list {
		if v < 0 || v > dlDataToULACKMaxValue {
			return c, fmt.Errorf("dl-DataToUL-ACK: k1 %d is outside INTEGER (0..%d)", v, dlDataToULACKMaxValue)
		}
	}
	c.DLDataToULACK = append([]int64(nil), list...)
	return c, nil
}

// WithDLDataToULACK derives the k1 set from the cell's slot pattern (see
// DeriveDLDataToULACK) and sets it.
func (c RRCSetupConfig) WithDLDataToULACK(p cell.Params, rows []config.TimeDomainAlloc, floor int64) (RRCSetupConfig, error) {
	set, err := DeriveDLDataToULACK(p, sib1Rows(rows), c, floor)
	if err != nil {
		return c, err
	}
	return c.WithDLDataToULACKList(set)
}

// DeriveDLDataToULACK builds dl-DataToUL-ACK from the cell's slot pattern.
//
// TS 38.213 9.2.3 (local v19.4.0): a UE reports HARQ-ACK "in a slot indicated
// by a value of a PDSCH-to-HARQ_feedback timing indicator field in a
// corresponding DCI format or provided by dl-DataToUL-ACK", so a PDSCH slot
// whose slot plus every value of the set is a downlink slot can carry no
// PDSCH of a dedicated UE (the scheduler warns of it, config-timing-unused).
// The set therefore holds, for every slot that carries a PDSCH - a downlink
// slot, or the special slot when a row of the PDSCH list fits its downlink
// symbols (specialSlotPDSCHRow) - the smallest k1 at or above `floor` that
// reaches an uplink slot; the remaining entries, up to the eight the IE
// holds, are the next smallest values that reach an uplink slot from some
// PDSCH slot, so the scheduler keeps a choice of turnarounds. `floor` is the
// peer's turnaround requirement (peer_min_k1_slots), at least 1: at 30 kHz
// the PDSCH processing time N1 of TS 38.214 Table 5.3-1 is below one slot.
// Until 2026-10-03 the set was the literal {6..13}: on the rig's pattern
// (DDDSUUDDDD) slots 0 and 10 reached no uplink slot through it.
func DeriveDLDataToULACK(p cell.Params, rows []TimeDomainAlloc, cfg RRCSetupConfig, floor int64) ([]int64, error) {
	period := len(p.SlotDir)
	spf := p.SlotsPerFrame
	if period == 0 || spf <= 0 {
		return nil, fmt.Errorf("dl-DataToUL-ACK: the cell has no resolved slot pattern")
	}
	if floor < 1 {
		floor = 1
	}
	special := map[string]int64{}
	if err := specialSlotPDSCHRow(special, rows, p, cfg); err != nil {
		return nil, fmt.Errorf("dl-DataToUL-ACK: %w", err)
	}
	specialCarries := special["dl-special-num-symbols"] != 0
	carries := func(s int) bool {
		d := p.SlotDir[s%period]
		return d == cell.SlotDL || (d == cell.SlotFlexible && specialCarries)
	}
	isUL := func(s int) bool { return p.SlotDir[s%period] == cell.SlotUL }
	reaches := func(k1 int64) []int {
		var out []int
		for s := 0; s < spf; s++ {
			if carries(s) && isUL((s+int(k1))%spf) {
				out = append(out, s)
			}
		}
		return out
	}
	covered := make([]bool, spf)
	var set []int64
	for k1 := floor; k1 <= dlDataToULACKMaxValue && len(set) < dlDataToULACKMaxEntries; k1++ {
		added := false
		for _, s := range reaches(k1) {
			if !covered[s] {
				covered[s] = true
				added = true
			}
		}
		if added {
			set = append(set, k1)
		}
	}
	var unreached []int
	for s := 0; s < spf; s++ {
		if carries(s) && !covered[s] {
			unreached = append(unreached, s)
		}
	}
	if len(unreached) != 0 {
		return nil, fmt.Errorf("dl-DataToUL-ACK: PDSCH slots %v reach no uplink slot with a k1 in %d..%d", unreached, floor, dlDataToULACKMaxValue)
	}
	for k1 := floor; k1 <= dlDataToULACKMaxValue && len(set) < dlDataToULACKMaxEntries; k1++ {
		dup := false
		for _, v := range set {
			dup = dup || v == k1
		}
		if !dup && len(reaches(k1)) != 0 {
			set = append(set, k1)
		}
	}
	sort.Slice(set, func(i, j int) bool { return set[i] < set[j] })
	return set, nil
}
