// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cell

import "fmt"

// supportedMu1CarrierGrid is the fail-closed carrier-profile surface the
// current 30-kHz FR1 implementation has exercised end to end. It is an
// implementation support table, not a substitute for TS 38.104 (which is not
// present locally). Extend it only with the local normative source and full
// PHY/MAC coverage.
var supportedMu1CarrierGrid = map[uint16]uint16{
	40:  106,
	100: 273,
}

func validateSupportedCarrier(direction string, mu uint8, bandwidthMHz, gridSize uint16) error {
	if mu != 1 {
		return fmt.Errorf("cell: %s carrier profile requires supported mu=1, got mu=%d", direction, mu)
	}
	want, ok := supportedMu1CarrierGrid[bandwidthMHz]
	if !ok {
		return fmt.Errorf("cell: %s bandwidth %d MHz is outside the supported mu=1 FR1 carrier profiles", direction, bandwidthMHz)
	}
	if gridSize != want {
		return fmt.Errorf("cell: %s %d MHz at mu=1 requires %d RB in the supported profile, got %d", direction, bandwidthMHz, want, gridSize)
	}
	return nil
}

// validateSupportedPRACHIndex mirrors the format ranges in the locally
// generated TS 38.211 Table 6.3.3.2-3 (odu/c/src/mac/mac_prach_table.c).
// Rows 0..66 are long L_RA=839 formats, while rows 211..255 combine A/B
// formats. The current nFAPI PRACH PDU carries one format for a whole slot and
// cannot faithfully express the combined rows' final B-format occasion.
// Therefore only the pure short L_RA=139 rows 67..210 are admitted.
func validateSupportedPRACHIndex(index uint8) error {
	switch {
	case index < 67:
		return fmt.Errorf("radio.prach_config_index: row %d is a long L839 PRACH format; the active profile requires short L139", index)
	case index > 210:
		return fmt.Errorf("radio.prach_config_index: row %d is a combined A/B PRACH format unsupported by the one-format-per-slot nFAPI profile", index)
	default:
		return nil
	}
}

// ncsShortL139 is TS 38.211 Table 6.3.3.1-7 for L_RA=139, indexed by
// zeroCorrelationZoneConfig. Clause 6.3.3.1 defines 64 preambles per PRACH
// occasion, ordered first by cyclic shift and then by consecutive logical
// roots from prach-RootSequenceIndex. For the unrestricted set, one root
// yields floor(139/N_CS) preambles; N_CS=0 yields one. Thus the number of
// roots is derived from the table and 64-preamble requirement, not configured.
var ncsShortL139 = [16]uint16{
	0, 2, 4, 6, 8, 10, 12, 13, 15, 17, 19, 23, 27, 34, 46, 69,
}

const logicalRootsL139 = 138

func numRootSequencesL139(zeroCorr uint8) uint8 {
	ncs := int(ncsShortL139[zeroCorr])
	perRoot := 1
	if ncs > 0 {
		perRoot = 139 / ncs
	}
	if perRoot < 1 {
		perRoot = 1
	}
	return uint8((64 + perRoot - 1) / perRoot)
}

// unusedRootSequencesL139 complements the roots consumed by the 64-preamble
// construction in TS 38.211 clause 6.3.3.1. SCF 222.10 Table 3.3.2.4-6
// requires the complementary roots for noise estimation, with at least one
// unused root available for every FD occasion.
//
// A flat list is sufficient only because the supported profile admits one
// unrestricted L139 FD occasion. Multi-FD support needs one list per occasion
// and must extend the resolved model instead of reusing this restriction.
func unusedRootSequencesL139(start uint16, usedRoots, fdOccasions uint8) ([]uint16, error) {
	if fdOccasions != 1 {
		return nil, fmt.Errorf("PRACH: %d FD occasions are unsupported by the one-list L139 profile", fdOccasions)
	}
	if start >= logicalRootsL139 {
		return nil, fmt.Errorf("PRACH: L139 logical root start %d is outside 0..%d", start, logicalRootsL139-1)
	}
	if usedRoots == 0 || int(usedRoots) >= logicalRootsL139 {
		return nil, fmt.Errorf(
			"PRACH: %d used L139 roots leave no valid SCF unused-root list", usedRoots)
	}

	unused := make([]uint16, logicalRootsL139-int(usedRoots))
	first := (start + uint16(usedRoots)) % logicalRootsL139
	for i := range unused {
		unused[i] = (first + uint16(i)) % logicalRootsL139
	}
	return unused, nil
}

type coreset0Geometry struct {
	valid    bool
	nRB      uint16
	nSymbols uint8
	offsetRB uint16
}

func c0(nrb uint16, nsym uint8, off uint16) coreset0Geometry {
	return coreset0Geometry{valid: true, nRB: nrb, nSymbols: nsym, offsetRB: off}
}

// coreset0Key names one TS 38.213 clause 13 CORESET#0 table: the
// {SS/PBCH SCS, PDCCH SCS} pair and the band's set (Tables 13-5 / 13-6 for
// the 40 MHz set, 13-1..13-4 otherwise). coreset0Tables is generated from
// the local specification (coreset0_tables.gen.go); reserved rows stay zero
// and are rejected.
type coreset0Key struct {
	ssbSCSKHz   uint16
	pdcchSCSKHz uint16
	tables40MHz bool
	fr2         bool
}

// nrBandFR2 is one band's row of nrBandsFR2 (bands.gen.go, from TS 38.101-2
// Table 5.2-1): its downlink range, and whether it is the unlicensed band.
type nrBandFR2 struct {
	dlLowKHz, dlHighKHz uint32
	unlicensed          bool
}

// nrBandFR1 is one band's row of nrBandsFR1 (bands.gen.go, from TS 38.101-1).
type nrBandFR1 struct {
	minChannelBandwidthMHz uint16
	note17                 bool
	sharedSpectrum         bool
}

// coreset0TableSet chooses the band's CORESET#0 table set, TS 38.213 clause
// 13: Tables 13-1..13-4 "for frequency bands with minimum channel bandwidth
// 5 MHz or 10 MHz" (13-1 also "with minimum channel bandwidth 3 MHz and
// channel bandwidth larger than 3 MHz"), Tables 13-5 / 13-6 "for frequency
// bands with minimum channel bandwidth 40MHz or for the frequency bands
// defined by note 17 of Table 5.2-1 in [8-1, TS 38.101-1]". The tables this
// gNB does not carry - Table 13-0 (3 MHz channels) and the shared-spectrum
// Tables 13-1A / 13-4A - fail closed, as does a band the local Table 5.2-1
// does not list.
func coreset0TableSet(band int64, ssbSCSKHz, pdcchSCSKHz, channelBandwidthMHz uint16) (bool, error) {
	b, ok := nrBandsFR1[band]
	if !ok {
		if _, fr2 := nrBandsFR2[band]; fr2 {
			return false, nil // the FR2 tables are chosen by the SCS pair alone
		}
		return false, fmt.Errorf("sib1.freq_band_indicator_nr: n%d is not a band of TS 38.101-1 or TS 38.101-2 Table 5.2-1", band)
	}
	if b.sharedSpectrum {
		return false, fmt.Errorf("CORESET#0: n%d operates with shared spectrum channel access; Tables 13-1A / 13-4A are not carried", band)
	}
	if b.note17 || b.minChannelBandwidthMHz == 40 {
		return true, nil
	}
	switch {
	case b.minChannelBandwidthMHz == 5 || b.minChannelBandwidthMHz == 10:
		return false, nil
	case b.minChannelBandwidthMHz == 3 && ssbSCSKHz == 15 && pdcchSCSKHz == 15:
		// Table 13-0 covers "channel bandwidth 3 MHz or 5 MHz", Table 13-1
		// "channel bandwidth larger than 3 MHz": both name 5 MHz.
		if channelBandwidthMHz > 5 {
			return false, nil
		}
		return false, fmt.Errorf("CORESET#0: n%d at %d MHz is a case of Table 13-0, which is not carried", band, channelBandwidthMHz)
	}
	return false, fmt.Errorf("CORESET#0: no TS 38.213 table for n%d (minimum channel bandwidth %d MHz) at {%d,%d} kHz",
		band, b.minChannelBandwidthMHz, ssbSCSKHz, pdcchSCSKHz)
}

func resolveCORESET0(index uint8, ssbSCSKHz uint16, commonSCS uint8, band int64, channelBandwidthMHz uint16) (coreset0Geometry, bool, error) {
	if index > 15 {
		return coreset0Geometry{}, false, fmt.Errorf("mib.coreset0_index: %d is outside 0..15", index)
	}
	if commonSCS > 4 {
		return coreset0Geometry{}, false, fmt.Errorf("radio.scs_common: %d is outside the SCF range 0..4", commonSCS)
	}
	pdcchSCS := uint16(15) << commonSCS
	set40, err := coreset0TableSet(band, ssbSCSKHz, pdcchSCS, channelBandwidthMHz)
	if err != nil {
		return coreset0Geometry{}, false, err
	}
	_, fr2 := nrBandsFR2[band]
	table, ok := coreset0Tables[coreset0Key{ssbSCSKHz, pdcchSCS, set40, fr2}]
	if !ok {
		return coreset0Geometry{}, false, fmt.Errorf(
			"CORESET#0: no TS 38.213 table for {SSB,PDCCH} SCS {%d,%d} kHz in the band's set (40 MHz set: %t, FR2: %t)",
			ssbSCSKHz, pdcchSCS, set40, fr2)
	}
	g := table[index]
	if !g.valid {
		return coreset0Geometry{}, false, fmt.Errorf(
			"mib.coreset0_index: %d is reserved, or of a multiplexing pattern not carried, in the {%d,%d} kHz CORESET#0 table (40 MHz set: %t, FR2: %t)",
			index, ssbSCSKHz, pdcchSCS, set40, fr2)
	}
	return g, set40, nil
}

// deriveCORESET0Start applies the offset definition immediately before
// TS 38.213 Tables 13-0..13-10: the table offset runs from the smallest
// CORESET RB to the smallest common RB overlapping the first SS/PBCH RB.
// TS 38.211 clauses 4.4.4.2-3 anchor FR1 offsetToPointA to the 15-kHz
// reference grid and define common-RB overlap at the configured SCS. Integer
// division below applies that floor overlap; the table offset is then
// subtracted in PDCCH-SCS RBs. All tables supported above are FR1 tables, so
// no FR2 reference-grid assumption is hidden here.
func deriveCORESET0Start(offsetToPointA uint16, commonSCS uint8, g coreset0Geometry) (uint16, error) {
	pdcchSCS := uint32(15) << commonSCS
	ssbFirstCommonRB := uint32(offsetToPointA) * 15 / pdcchSCS
	if ssbFirstCommonRB < uint32(g.offsetRB) {
		return 0, fmt.Errorf(
			"CORESET#0: offsetToPointA %d places the first SS/PBCH RB at common RB %d, before table offset %d",
			offsetToPointA, ssbFirstCommonRB, g.offsetRB)
	}
	return uint16(ssbFirstCommonRB - uint32(g.offsetRB)), nil
}

// ssbCase is one of the TS 38.213 clause 4.1 candidate SS/PBCH block
// position cases: "For a half frame with SS/PBCH blocks, the first
// symbol indexes for candidate SS/PBCH blocks are determined according
// to the SCS of SS/PBCH blocks as follows, where index 0 corresponds to
// the first symbol of the first slot in a half-frame." firstSymbols is
// the set the clause writes in braces and groupSymbols the multiplier
// of n, so candidate index i has first symbol
// firstSymbols[i mod len] + groupSymbols * (i div len).
type ssbCase struct {
	scsKHz       uint16
	firstSymbols []uint16
	groupSymbols uint16
}

// ssbCases carries the FR1 cases of clause 4.1. Cases D, E and F are
// FR2 numerologies the resolved 30-kHz FR1 carrier profile cannot run.
var ssbCases = map[string]ssbCase{
	"A": {scsKHz: 15, firstSymbols: []uint16{2, 8}, groupSymbols: 14},
	"B": {scsKHz: 30, firstSymbols: []uint16{4, 8, 16, 20}, groupSymbols: 28},
	"C": {scsKHz: 30, firstSymbols: []uint16{2, 8}, groupSymbols: 14},
	// TS 38.213 4.1: "Case D - 120 kHz SCS: the first symbols of the
	// candidate SS/PBCH blocks have indexes 4,8,16,20 + 28 n" and "Case E -
	// 240 kHz SCS: ... 8,12,16,20,32,36,40,44 + 56 n".
	"D": {scsKHz: 120, firstSymbols: []uint16{4, 8, 16, 20}, groupSymbols: 28},
	"E": {scsKHz: 240, firstSymbols: []uint16{8, 12, 16, 20, 32, 36, 40, 44}, groupSymbols: 56},
}

// fr1UpperKHz bounds "carrier frequencies within FR1" in the clause 4.1
// conditions below; the SS/PBCH cases above are all FR1 cases.
const fr1UpperKHz = 7_125_000

// ssbGroups is the list of values n takes in TS 38.213 clause 4.1 for
// the case, the carrier frequency and the spectrum pairing, for
// operation without shared spectrum channel access (TS 37.213, which
// governs the shared-spectrum rows, is not a local document, so those
// rows are not represented):
//
//   - Case A: "For carrier frequencies smaller than or equal to 3 GHz,
//     n = 0, 1. For carrier frequencies within FR1 larger than 3 GHz,
//     n = 0, 1, 2, 3."
//   - Case B: "For carrier frequencies smaller than or equal to 3 GHz,
//     n = 0. For carrier frequencies within FR1 larger than 3 GHz,
//     n = 0, 1."
//   - Case C, paired spectrum: "For carrier frequencies smaller than or
//     equal to 3 GHz, n = 0, 1. For carrier frequencies within FR1
//     larger than 3 GHz, n = 0, 1, 2, 3."
//   - Case C, unpaired spectrum: "For carrier frequencies smaller than
//     1.88 GHz, n = 0, 1. For carrier frequencies within FR1 equal to
//     or larger than 1.88 GHz, n = 0, 1, 2, 3."
func ssbGroups(name string, carrierKHz uint32, paired bool) ([]int, error) {
	if carrierKHz > fr1UpperKHz {
		// TS 38.213 4.1: case D "For carrier frequencies within FR2 and
		// FR2-NTN, n = 0, 1, 2, 3, 5, 6, 7, 8, 10, 11, 12, 13, 15, 16, 17, 18";
		// case E "For carrier frequencies within FR2-1 and FR2-NTN, n = 0, 1,
		// 2, 3, 5, 6, 7, 8". FR2 is 24250-71000 MHz, FR2-1 24250-52600 MHz
		// (TS 38.101-2 Table 5.1-1, bands.gen.go).
		switch name {
		case "D":
			if carrierKHz < fr2_1LowKHz || carrierKHz > fr2_2HighKHz {
				return nil, fmt.Errorf("radio.ssb_case: case D needs a carrier within FR2 (%d-%d kHz), not %d kHz", fr2_1LowKHz, fr2_2HighKHz, carrierKHz)
			}
			return []int{0, 1, 2, 3, 5, 6, 7, 8, 10, 11, 12, 13, 15, 16, 17, 18}, nil
		case "E":
			if carrierKHz < fr2_1LowKHz || carrierKHz > fr2_1HighKHz {
				return nil, fmt.Errorf("radio.ssb_case: case E needs a carrier within FR2-1 (%d-%d kHz), not %d kHz", fr2_1LowKHz, fr2_1HighKHz, carrierKHz)
			}
			return []int{0, 1, 2, 3, 5, 6, 7, 8}, nil
		}
		return nil, fmt.Errorf("radio.ssb_case: carrier %d kHz is outside FR1; TS 38.213 clause 4.1 cases A, B and C are FR1 cases", carrierKHz)
	}
	const threeGHz, oneEightEightGHz = 3_000_000, 1_880_000
	count := 0
	switch name {
	case "A":
		count = 4
		if carrierKHz <= threeGHz {
			count = 2
		}
	case "B":
		count = 2
		if carrierKHz <= threeGHz {
			count = 1
		}
	case "C":
		count = 4
		if paired {
			if carrierKHz <= threeGHz {
				count = 2
			}
		} else if carrierKHz < oneEightEightGHz {
			count = 2
		}
	case "D", "E":
		return nil, fmt.Errorf("radio.ssb_case: case %s is an FR2 case; carrier %d kHz is within FR1", name, carrierKHz)
	default:
		return nil, fmt.Errorf("radio.ssb_case: %q is not one of the TS 38.213 clause 4.1 cases A, B, C, D, E", name)
	}
	out := make([]int, count)
	for i := range out {
		out[i] = i
	}
	return out, nil
}

// ssbCandidate places candidate SS/PBCH block i of the case: the slot
// (at the common numerology mu, counted from the first slot of the half
// frame) and the first symbol within that slot. The clause 4.1 symbol
// index is at the SS/PBCH SCS; slots at the common SCS are 14 symbols
// of that SCS, so the index is rescaled by the numerology difference
// before the division by 14.
func ssbCandidate(c ssbCase, groups []int, i int, muCommon uint8) (slot uint16, firstSymbol uint8) {
	n := groups[i/len(c.firstSymbols)]
	sym := uint32(c.firstSymbols[i%len(c.firstSymbols)]) + uint32(c.groupSymbols)*uint32(n)
	muSSB := uint8(0)
	switch c.scsKHz {
	case 30:
		muSSB = 1
	case 120:
		muSSB = 3
	case 240:
		muSSB = 4
	}
	symCommon := sym
	if muCommon >= muSSB {
		symCommon = sym << (muCommon - muSSB)
	} else {
		symCommon = sym >> (muSSB - muCommon)
	}
	return uint16(symCommon / SymbolsPerSlot), uint8(symCommon % SymbolsPerSlot)
}

// type0PDCCHOccasion applies TS 38.213 clause 13 for multiplexing
// pattern 1: "the UE monitors PDCCH in the Type0-PDCCH CSS set over two
// consecutive slots starting from slot n0", where
// n0 = (O * 2^mu + floor(i * M)) mod N_slot^frame,mu, "in a frame with
// SFN satisfying SFN mod 2 = 0 if floor((O * 2^mu + floor(i * M)) /
// N_slot^frame,mu) mod 2 = 0, or in a frame with SFN satisfying SFN mod
// 2 = 1" otherwise. The returned slot offset counts from slot 0 of an
// even frame over the two-frame window the rule spans; the first symbol
// is the Table 13-11 CORESET first symbol for SS/PBCH block index i.
func type0PDCCHOccasion(searchSpace0 uint8, mu uint8, i int, coresetSymbols uint8, fr2 bool) (slotInTwoFrames uint16, firstSymbol uint8, err error) {
	if searchSpace0 > 15 {
		return 0, 0, fmt.Errorf("mib.search_space0: %d is outside Table 13-11 / 13-12 indexes 0..15", searchSpace0)
	}
	// Table 13-11 for FR1, 13-12 for FR2 (type0pdcch.gen.go, generated from
	// the local TS 38.213).
	row := type0PDCCHTable1311[searchSpace0]
	if fr2 {
		row = type0PDCCHTable1312[searchSpace0]
	}
	if row.setsPerSlot == 0 {
		return 0, 0, fmt.Errorf("mib.search_space0: %d is reserved in Table 13-%d", searchSpace0, map[bool]int{false: 11, true: 12}[fr2])
	}
	spf := uint32(10) << mu
	// n = O * 2^mu + floor(i * M), with O and M carried doubled.
	n := (uint32(row.O2)<<mu)/2 + uint32(i)*uint32(row.M2)/2
	n0 := n % spf
	parity := (n / spf) % 2
	fs := row.firstEven
	if i%2 == 1 {
		fs = row.firstOdd
	}
	first := uint8(fs)
	if fs < 0 {
		first = coresetSymbols
	}
	return uint16(parity*spf + n0), first, nil
}
