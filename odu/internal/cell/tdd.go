// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cell

import "fmt"

// Periods are represented in eighths of a millisecond so every base
// TDD-UL-DL-Pattern enumeration is exact, including ms0p625 and ms1p25.
// TS 38.331 adds ms3/ms4 through dl-UL-TransmissionPeriodicity-v1530.
// These are the base and extension enumerations in TS 38.331 clause 6.3.2,
// TDD-UL-DL-Pattern. When the extension is present it replaces the base value,
// and TS 38.213 clause 11.1 uses the resulting period for the slot pattern.
var basePeriodEighthMS = [8]int{4, 5, 8, 10, 16, 20, 40, 80}
var extPeriodEighthMS = [2]int{24, 32}

// SCF CONFIG.request tdd-Period uses the sum of pattern1 and pattern2
// (SCF 222.10 Table 3.3.2.4-13). This implementation intentionally stops
// at 10 ms: the current scheduler addresses a pattern within one SFN and
// cannot represent a 20-ms pattern's parity without another state input.
var scfTDDPeriod = map[int]uint8{
	4: 0, 5: 1, 8: 2, 10: 3, 16: 4, 20: 5, 40: 6, 80: 7,
}

type tddPatternInput struct {
	name                          string
	periodicity, periodicityV1530 int64
	dlSlots, dlSymbols            int64
	ulSlots, ulSymbols            int64
}

type resolvedPattern struct {
	periodEighthMS int
	dir            []uint8
	symbols        []uint8
}

func resolveTDDPattern(in tddPatternInput, mu uint8) (resolvedPattern, error) {
	if in.periodicity < 0 || in.periodicity >= int64(len(basePeriodEighthMS)) {
		return resolvedPattern{}, fmt.Errorf("%s periodicity: %d is outside the 38.331 base enum 0..7", in.name, in.periodicity)
	}
	period := basePeriodEighthMS[in.periodicity]
	switch in.periodicityV1530 {
	case -1:
	case 0, 1:
		period = extPeriodEighthMS[in.periodicityV1530]
	default:
		return resolvedPattern{}, fmt.Errorf("%s periodicity-v1530: %d is neither absent (-1), ms3 (0), nor ms4 (1)", in.name, in.periodicityV1530)
	}

	// TS 38.213 clause 11.1 defines period P ms as P*2^mu slots at the
	// reference SCS; eighth-millisecond units keep the computation integral.
	slotsNumerator := period * (1 << mu)
	if slotsNumerator%8 != 0 {
		return resolvedPattern{}, fmt.Errorf("%s: %.3g ms is not an integer number of slots at mu=%d", in.name, float64(period)/8, mu)
	}
	nSlots := slotsNumerator / 8
	if nSlots < 1 || nSlots > MaxSlots {
		return resolvedPattern{}, fmt.Errorf("%s: %d slots is outside the supported range 1..%d", in.name, nSlots, MaxSlots)
	}
	if in.dlSlots < 0 || in.ulSlots < 0 || in.dlSlots > int64(nSlots) || in.ulSlots > int64(nSlots) {
		return resolvedPattern{}, fmt.Errorf("%s: full-slot counts DL=%d UL=%d do not fit %d slots", in.name, in.dlSlots, in.ulSlots, nSlots)
	}
	if in.dlSymbols < 0 || in.dlSymbols > 13 || in.ulSymbols < 0 || in.ulSymbols > 13 {
		return resolvedPattern{}, fmt.Errorf("%s: partial-symbol counts DL=%d UL=%d must each be 0..13", in.name, in.dlSymbols, in.ulSymbols)
	}
	if in.dlSlots+in.ulSlots > int64(nSlots) {
		return resolvedPattern{}, fmt.Errorf("%s: DL and UL full slots overlap", in.name)
	}

	// TS 38.331 clause 6.3.2, TDD-UL-DL-Pattern, places consecutive full DL
	// slots at the beginning and consecutive full UL slots at the end.
	// The partial DL symbols start the following slot; partial UL symbols end
	// the slot preceding the first full UL slot. TS 38.213 clause 11.1 treats
	// every symbol left between those regions as flexible.
	symbols := make([]uint8, nSlots*SymbolsPerSlot)
	for i := range symbols {
		symbols[i] = SlotFlexible
	}
	fillSlot := func(slot int, value uint8) {
		for sym := 0; sym < SymbolsPerSlot; sym++ {
			symbols[slot*SymbolsPerSlot+sym] = value
		}
	}
	for slot := 0; slot < int(in.dlSlots); slot++ {
		fillSlot(slot, SlotDL)
	}
	for slot := nSlots - int(in.ulSlots); slot < nSlots; slot++ {
		fillSlot(slot, SlotUL)
	}

	dlPartial := int(in.dlSlots)
	ulPartial := nSlots - int(in.ulSlots) - 1
	if in.dlSymbols > 0 {
		if dlPartial < 0 || dlPartial >= nSlots-int(in.ulSlots) {
			return resolvedPattern{}, fmt.Errorf("%s: no slot remains for %d partial DL symbols", in.name, in.dlSymbols)
		}
		for sym := 0; sym < int(in.dlSymbols); sym++ {
			symbols[dlPartial*SymbolsPerSlot+sym] = SlotDL
		}
	}
	if in.ulSymbols > 0 {
		if ulPartial < int(in.dlSlots) || ulPartial < 0 {
			return resolvedPattern{}, fmt.Errorf("%s: no slot remains for %d partial UL symbols", in.name, in.ulSymbols)
		}
		start := SymbolsPerSlot - int(in.ulSymbols)
		for sym := start; sym < SymbolsPerSlot; sym++ {
			pos := ulPartial*SymbolsPerSlot + sym
			if symbols[pos] == SlotDL {
				return resolvedPattern{}, fmt.Errorf("%s: partial DL and UL symbols overlap in slot %d", in.name, ulPartial)
			}
			symbols[pos] = SlotUL
		}
	}

	dir := make([]uint8, nSlots)
	for slot := 0; slot < nSlots; slot++ {
		allDL, allUL := true, true
		for sym := 0; sym < SymbolsPerSlot; sym++ {
			v := symbols[slot*SymbolsPerSlot+sym]
			allDL = allDL && v == SlotDL
			allUL = allUL && v == SlotUL
		}
		switch {
		case allDL:
			dir[slot] = SlotDL
		case allUL:
			dir[slot] = SlotUL
		default:
			dir[slot] = SlotFlexible
		}
	}
	return resolvedPattern{periodEighthMS: period, dir: dir, symbols: symbols}, nil
}

func combineTDD(p1 resolvedPattern, p2 *resolvedPattern) (period uint8, dir, symbols []uint8, err error) {
	// TS 38.213 clause 11.1 applies pattern1 first and then pattern2, when
	// present, over a combined period equal to the sum of both periods.
	// Appending the resolved slots preserves that UE-visible ordering.
	totalPeriod := p1.periodEighthMS
	dir = append(dir, p1.dir...)
	symbols = append(symbols, p1.symbols...)
	if p2 != nil {
		totalPeriod += p2.periodEighthMS
		dir = append(dir, p2.dir...)
		symbols = append(symbols, p2.symbols...)
	}
	if totalPeriod > 80 {
		return 0, nil, nil, fmt.Errorf("TDD combined period %.3g ms exceeds the current 10-ms scheduler limit", float64(totalPeriod)/8)
	}
	period, ok := scfTDDPeriod[totalPeriod]
	if !ok {
		return 0, nil, nil, fmt.Errorf("TDD combined period %.3g ms has no SCF tdd-Period enum", float64(totalPeriod)/8)
	}
	if len(dir) > MaxSlots {
		return 0, nil, nil, fmt.Errorf("TDD combined pattern has %d slots, maximum is %d", len(dir), MaxSlots)
	}
	// SCF 222.10 slotConfig is a fixed 80-slot array. Repeat the combined
	// 38.331 pattern through the entire array; consumers use SlotsPerFrame
	// and SlotsPerPeriod to select the active prefix and period.
	periodSymbols := symbols
	symbols = make([]uint8, MaxSlots*SymbolsPerSlot)
	for i := range symbols {
		symbols[i] = periodSymbols[i%len(periodSymbols)]
	}
	return period, dir, symbols, nil
}

// DLSymbolsPerSlot counts the leading downlink symbols of each of the
// first nSlots slots of a per-symbol slot configuration (TS 38.213 clause
// 11.1: the downlink symbols of a slot precede its flexible and uplink
// symbols).
// ULSymbolsPerSlot is the number of trailing uplink symbols of each slot
// (TS 38.213 clause 11.1): 14 for an uplink slot, 0 for a downlink slot,
// nrofUplinkSymbols in the special slot.
func ULSymbolsPerSlot(slotConfig []uint8, nSlots int) []uint8 {
	out := make([]uint8, nSlots)
	for slot := 0; slot < nSlots; slot++ {
		for sym := SymbolsPerSlot - 1; sym >= 0; sym-- {
			pos := slot*SymbolsPerSlot + sym
			if pos >= len(slotConfig) || slotConfig[pos] != SlotUL {
				break
			}
			out[slot]++
		}
	}
	return out
}

func DLSymbolsPerSlot(slotConfig []uint8, nSlots int) []uint8 {
	out := make([]uint8, nSlots)
	for slot := 0; slot < nSlots; slot++ {
		for sym := 0; sym < SymbolsPerSlot; sym++ {
			pos := slot*SymbolsPerSlot + sym
			if pos >= len(slotConfig) || slotConfig[pos] != SlotDL {
				break
			}
			out[slot]++
		}
	}
	return out
}
