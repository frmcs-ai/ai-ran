// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sib

import (
	"fmt"

	"github.com/makemytechnology/asn1go/pkg/runtime"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// The spatial layout the dedicated PDSCH configuration allows, projected
// for the scheduler and encoded for the UE: how many codewords a DCI
// schedules, which DM-RS ports exist, how wide the DCI 1_1 antenna-port
// field is, where a double-symbol DM-RS sits, and the shape of the CSI
// report the UE sends back. Every value is a row of the clause named
// beside it; the scheduler (odu/c/src/sched/gnb_dl_layout.c) holds the
// same tables and the radio-configuration check compares the two.

// pdschMaxCodewords is the maxNrofCodeWordsScheduledByDCI the cell
// configures. TS 38.211 Table 7.3.1.3-1 carries one to four layers on one
// codeword and five to eight on two, so a cell whose maxMIMO-Layers
// exceeds four schedules two codewords (n2) and one (n1, the absent
// value) otherwise; TS 38.212 7.3.1.2.2 adds the second block's fields
// "only present if maxNrofCodeWordsScheduledByDCI equals 2".
func pdschMaxCodewords(cfg RRCSetupConfig) int64 {
	if cfg.DLMaxLayers > 4 {
		return 2
	}
	return 1
}

// dmrsMaxLayers is the most layers the DM-RS configuration has ports
// for: TS 38.211 Table 7.4.1.1.2-5, "Supported antenna ports": type 1
// has 1000-1003 on a single-symbol DM-RS and 1000-1007 on a
// double-symbol one, type 2 has 1000-1005 and 1000-1011; TS 38.212
// Table 7.3.1.2.2-3 caps a single-symbol type-2 transmission at six
// layers (two codewords, ports 0-5). 0 for an unknown configuration.
func dmrsMaxLayers(dmrsType, maxLength int64) int64 {
	switch {
	case dmrsType == 1 && maxLength == 1:
		return 4
	case dmrsType == 1 && maxLength == 2:
		return 8
	case dmrsType == 2 && maxLength == 1:
		return 6
	case dmrsType == 2 && maxLength == 2:
		return 8
	}
	return 0
}

// dciAntennaPortBits is the width of the DCI 1_1 "Antenna port(s)" field:
// TS 38.212 7.3.1.2.2, "4, 5, 6, 7 or 8 bits as defined by Tables
// 7.3.1.2.2-1/2/3/4" -- Table -1 (dmrs-Type 1, maxLength 1) has
// codepoints 0..15, -2 (type 1, len2) 0..31, -3 (type 2, len1) 0..31,
// -4 (type 2, len2) 0..63. 0 for an unknown configuration.
func dciAntennaPortBits(dmrsType, maxLength int64) int64 {
	switch {
	case dmrsType == 1 && maxLength == 1:
		return 4
	case dmrsType == 1 && maxLength == 2:
		return 5
	case dmrsType == 2 && maxLength == 1:
		return 5
	case dmrsType == 2 && maxLength == 2:
		return 6
	}
	return 0
}

// pdschDMRSSymbolMaskDouble is TS 38.211 Table 7.4.1.1.2-4, "PDSCH DM-RS
// positions l for double-symbol DM-RS", PDSCH mapping type A: each
// position l carries the symbols l and l+1 (l' = 0, 1 of 7.4.1.1.2), l0
// is dmrs-TypeA-Position, l_d counts from the first symbol of the slot
// to the last scheduled symbol. The table has columns for pos0 and pos1
// only: pos1 adds l = 8 for l_d 10..12 and l = 10 for l_d 13..14, nothing
// below.
func pdschDMRSSymbolMaskDouble(dmrsTypeAPosition uint8, start, count, addPos int64) (int64, bool) {
	ld := start + count
	if dmrsTypeAPosition > 1 || count < 1 || ld < 4 || ld > 14 || addPos < 0 || addPos > 1 {
		return 0, false
	}
	l0 := 2 + int64(dmrsTypeAPosition)
	positions := []int64{l0}
	if addPos == 1 {
		switch {
		case ld <= 9:
		case ld <= 12:
			positions = append(positions, 8)
		default:
			positions = append(positions, 10)
		}
	}
	var mask int64
	for _, l := range positions {
		mask |= int64(1)<<uint(l) | int64(1)<<uint(l+1)
	}
	return mask, true
}

// csiN1N2 is TS 38.214 Table 5.2.2.2.1-2, "Supported configurations of
// (N1, N2) and (O1, O2)" for the typeI-SinglePanel codebook: the (N1, N2)
// pairs per CSI-RS port count. O1 is 4 throughout; O2 is 4 when N2 > 1
// and 1 otherwise.
var csiN1N2 = map[int64][][2]int64{
	4:  {{2, 1}},
	8:  {{2, 2}, {4, 1}},
	12: {{3, 2}, {6, 1}},
	16: {{4, 2}, {8, 1}},
	24: {{4, 3}, {6, 2}, {12, 1}},
	32: {{4, 4}, {8, 2}, {16, 1}},
}

// csiPMIBits is the wideband PMI width of one rank for the
// typeI-SinglePanel codebook: TS 38.212 Table 6.3.1.1.2-1, the fields
// i1,1 / i1,2 (log2(N1 O1), log2(N2 O2), halved for codebookMode 2 at
// ranks 1 and 2 and for 16 or more ports at ranks 3 and 4), i1,3 (rank
// 2: 1 bit at 4 ports, 2 above; ranks 3-4: 2 bits above 4 ports) and
// i2 (2 bits at rank 1, 1 bit above, 4 and 3 for codebookMode 2 at
// ranks 1 and 2). i1,2 is "not reported if the value of N2 is 1"
// (TS 38.214 5.2.2.2.1).
func csiPMIBits(ports, rank, mode, n1, n2 int64) int64 {
	o2 := int64(1)
	if n2 > 1 {
		o2 = 4
	}
	l11 := ceilLog2(n1 * 4)
	h11 := ceilLog2(n1 * 4 / 2)
	l12, h12 := int64(0), int64(0)
	if n2 > 1 {
		l12 = ceilLog2(n2 * o2)
		h12 = ceilLog2(n2 * o2 / 2)
	}
	switch {
	case rank == 1:
		if mode == 2 {
			return h11 + h12 + 4
		}
		return l11 + l12 + 2
	case rank == 2:
		i13 := int64(2)
		if ports == 4 {
			i13 = 1
		}
		if mode == 2 {
			return h11 + h12 + i13 + 3
		}
		return l11 + l12 + i13 + 1
	case rank <= 4:
		switch {
		case ports == 4:
			return l11 + l12 + 1
		case ports < 16:
			return l11 + l12 + 2 + 1
		default:
			return h11 + l12 + 2 + 1
		}
	case rank <= 6:
		return l11 + l12 + 1
	default: // 7, 8
		switch {
		case n1 == 4 && n2 == 1:
			return h11 + l12 + 1
		case n1 > 2 && n2 == 2:
			return l11 + h12 + 1
		default:
			return l11 + l12 + 1
		}
	}
}

// csiWidths is the shape of the wideband CSI report the UE sends (TS
// 38.212 Table 6.3.1.1.2-7 order: CRI, RI, [LI], padding, PMI, wideband
// CQI for the first TB, wideband CQI for the second TB when RI > 4).
type csiWidths struct {
	cri, ri int64 // widths of the CRI and RI fields at the head
	maxRank int64 // the ranks the UE may report, 1..maxRank (ri-Restriction)
	total   int64 // the report width, which sizes the PUCCH (TS 38.213 9.2.5.2)
	// What of that width is CSI part 2 - the precoding matrix indicator
	// and, for ranks 5-8, the second codeword's CQI - which the PHY
	// decodes behind part 1 (TS 38.212 6.3.1.1.2). 0 at one or two
	// CSI-RS ports, where the report has no PMI to carry.
	part2 int64
}

// csiReportWidths derives the report shape from the CSI-RS port count,
// the resource count, maxMIMO-Layers and the codebook. Table 6.3.1.1.2-3:
// the RI is 0 bits at one port, min(1, ceil(log2 nRI)) at two,
// min(2, ceil(log2 nRI)) at four and ceil(log2 nRI) above, nRI the
// number of allowed rank values (TS 38.214 5.2.2.2.1, the ri-Restriction
// bitmap); the wideband CQI is 4 bits for the first TB and, for ranks
// 5-8, 4 more for the second. 6.3.1.1.2: the report is padded to the
// widest rank, N_max = max over the allowed ranks of the PMI + CQI
// widths. One and two ports carry no codebook (the two-port report is
// [RI][CQI], the shape verified on the reference cell); more need the
// typeI-SinglePanel (N1, N2) configuration of Table 5.2.2.2.1-2.
func csiReportWidths(cfg RRCSetupConfig) (csiWidths, error) {
	var w csiWidths
	if cfg.CSIRSNrofPorts < 0 || cfg.CSIRSNrofPorts >= int64(len(nrofPortsCount)) {
		return w, fmt.Errorf("csi_rs_nrof_ports index %d is outside TS 38.331 nrofPorts", cfg.CSIRSNrofPorts)
	}
	ports := nrofPortsCount[cfg.CSIRSNrofPorts]
	for k := int64(1); k < cfg.CSIRSNrofResources; k <<= 1 {
		w.cri++ // CRI is ceil(log2 K) over K resources
	}
	switch {
	case ports == 1:
		w.maxRank = 1
		w.total = w.cri + 4
	case ports == 2:
		w.maxRank = 2
		w.ri = 1
		w.total = w.cri + 1 + 4
	default:
		configs, ok := csiN1N2[ports]
		if !ok {
			return w, fmt.Errorf("%d CSI-RS ports have no typeI-SinglePanel (N1, N2) configuration (TS 38.214 Table 5.2.2.2.1-2)", ports)
		}
		valid := false
		for _, c := range configs {
			if c[0] == cfg.CSICodebookN1 && c[1] == cfg.CSICodebookN2 {
				valid = true
			}
		}
		if !valid {
			return w, fmt.Errorf("csi_codebook_n1/n2 = (%d, %d) is not a TS 38.214 Table 5.2.2.2.1-2 configuration for %d ports",
				cfg.CSICodebookN1, cfg.CSICodebookN2, ports)
		}
		if cfg.CSICodebookMode != 1 && cfg.CSICodebookMode != 2 {
			return w, fmt.Errorf("csi_codebook_mode=%d is outside codebookMode INTEGER (1..2)", cfg.CSICodebookMode)
		}
		l := cfg.DLMaxLayers
		if l > ports {
			l = ports
		}
		if l > 8 {
			l = 8
		}
		if l < 1 {
			l = 1
		}
		w.maxRank = l
		w.ri = ceilLog2(l)
		if ports == 4 && w.ri > 2 {
			w.ri = 2
		}
		nmax := int64(0)
		for r := int64(1); r <= l; r++ {
			b := csiPMIBits(ports, r, cfg.CSICodebookMode, cfg.CSICodebookN1, cfg.CSICodebookN2) + 4
			if r > 4 {
				b += 4
			}
			if b > nmax {
				nmax = b
			}
		}
		w.total = w.cri + w.ri + nmax
	}
	// Part 1 is the CRI, the rank indicator and the first codeword's
	// wideband CQI; the rest of the report is part 2.
	if part1 := w.cri + w.ri + 4; w.total > part1 {
		w.part2 = w.total - part1
	}
	return w, nil
}

// csiReportTotal is the report width alone, for messages.
func csiReportTotal(cfg RRCSetupConfig) int64 {
	w, _ := csiReportWidths(cfg)
	return w.total
}

// allOnesBitString is a BIT STRING of n bits, every one set (a codebook
// subset restriction that restricts nothing).
func allOnesBitString(n uint64) runtime.BitString {
	b := make([]byte, (n+7)/8)
	for i := range b {
		b[i] = 0xff
	}
	if r := n % 8; r != 0 {
		b[len(b)-1] = byte(0xff << (8 - r))
	}
	return runtime.BitString{Bytes: b, BitLength: n}
}

// csiCodebookConfig is the CodebookConfig of the CSI-ReportConfig for
// more than two CSI-RS ports (TS 38.331): typeI-SinglePanel with the
// configured (N1, N2), the n1-n2 restriction bit string of N1 O1 N2 O2
// bits unrestricted, codebookMode, and typeI-SinglePanel-ri-Restriction
// "r7, ..., r1, r0 where r0 is the LSB" (TS 38.214 5.2.2.2.1) allowing
// ranks 1..maxRank. nil for one or two ports.
func csiCodebookConfig(cfg RRCSetupConfig) (*rrcgen.CodebookConfig, error) {
	if cfg.CSIRSNrofPorts < 0 || cfg.CSIRSNrofPorts >= int64(len(nrofPortsCount)) ||
		nrofPortsCount[cfg.CSIRSNrofPorts] <= 2 {
		return nil, nil
	}
	w, err := csiReportWidths(cfg)
	if err != nil {
		return nil, err
	}
	n1, n2 := cfg.CSICodebookN1, cfg.CSICodebookN2
	o2 := int64(1)
	if n2 > 1 {
		o2 = 4
	}
	all := allOnesBitString(uint64(n1 * 4 * n2 * o2))
	var n1n2 rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2
	switch [2]int64{n1, n2} {
	case [2]int64{2, 1}:
		n1n2.Present = rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2PresentTwoOneTypeISinglePanelRestriction
		n1n2.TwoOneTypeISinglePanelRestriction = &all
	case [2]int64{2, 2}:
		n1n2.Present = rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2PresentTwoTwoTypeISinglePanelRestriction
		n1n2.TwoTwoTypeISinglePanelRestriction = &all
	case [2]int64{4, 1}:
		n1n2.Present = rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2PresentFourOneTypeISinglePanelRestriction
		n1n2.FourOneTypeISinglePanelRestriction = &all
	case [2]int64{3, 2}:
		n1n2.Present = rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2PresentThreeTwoTypeISinglePanelRestriction
		n1n2.ThreeTwoTypeISinglePanelRestriction = &all
	case [2]int64{6, 1}:
		n1n2.Present = rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2PresentSixOneTypeISinglePanelRestriction
		n1n2.SixOneTypeISinglePanelRestriction = &all
	case [2]int64{4, 2}:
		n1n2.Present = rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2PresentFourTwoTypeISinglePanelRestriction
		n1n2.FourTwoTypeISinglePanelRestriction = &all
	case [2]int64{8, 1}:
		n1n2.Present = rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2PresentEightOneTypeISinglePanelRestriction
		n1n2.EightOneTypeISinglePanelRestriction = &all
	case [2]int64{4, 3}:
		n1n2.Present = rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2PresentFourThreeTypeISinglePanelRestriction
		n1n2.FourThreeTypeISinglePanelRestriction = &all
	case [2]int64{6, 2}:
		n1n2.Present = rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2PresentSixTwoTypeISinglePanelRestriction
		n1n2.SixTwoTypeISinglePanelRestriction = &all
	case [2]int64{12, 1}:
		n1n2.Present = rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2PresentTwelveOneTypeISinglePanelRestriction
		n1n2.TwelveOneTypeISinglePanelRestriction = &all
	case [2]int64{4, 4}:
		n1n2.Present = rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2PresentFourFourTypeISinglePanelRestriction
		n1n2.FourFourTypeISinglePanelRestriction = &all
	case [2]int64{8, 2}:
		n1n2.Present = rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2PresentEightTwoTypeISinglePanelRestriction
		n1n2.EightTwoTypeISinglePanelRestriction = &all
	case [2]int64{16, 1}:
		n1n2.Present = rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2PresentSixteenOneTypeISinglePanelRestriction
		n1n2.SixteenOneTypeISinglePanelRestriction = &all
	default:
		return nil, fmt.Errorf("csi codebook (N1, N2) = (%d, %d) has no n1-n2 alternative (TS 38.331 CodebookConfig)", n1, n2)
	}
	// r_i = 1 allows nu = i + 1 layers; the LSB is r0.
	ri := bitString((uint64(1)<<uint(w.maxRank))-1, 8)
	return &rrcgen.CodebookConfig{
		CodebookType: rrcgen.CodebookConfigCodebookType{
			Present: rrcgen.CodebookConfigCodebookTypePresentType1,
			Type1: &struct {
				SubType      rrcgen.CodebookConfigCodebookTypeType1SubType
				CodebookMode int64 `aper:"valueLB:1,valueUB:2"`
			}{
				SubType: rrcgen.CodebookConfigCodebookTypeType1SubType{
					Present: rrcgen.CodebookConfigCodebookTypeType1SubTypePresentTypeISinglePanel,
					TypeISinglePanel: &struct {
						NrOfAntennaPorts              rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPorts
						TypeISinglePanelRiRestriction runtime.BitString `aper:"sizeLB:8,sizeUB:8"`
					}{
						NrOfAntennaPorts: rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPorts{
							Present: rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsPresentMoreThanTwo,
							MoreThanTwo: &struct {
								N1N2                                        rrcgen.CodebookConfigCodebookTypeType1SubTypeTypeISinglePanelNrOfAntennaPortsMoreThanTwoN1N2
								TypeISinglePanelCodebookSubsetRestrictionI2 *runtime.BitString `aper:"sizeLB:16,sizeUB:16,optional"`
							}{N1N2: n1n2},
						},
						TypeISinglePanelRiRestriction: ri,
					},
				},
				CodebookMode: cfg.CSICodebookMode,
			},
		},
	}, nil
}

// ulPrecodingBits is the width of the DCI 0_1 "Precoding information and
// number of layers" field (TS 38.212 7.3.1.1.2, txConfig codebook,
// transform precoder disabled, ul-FullPowerTransmission not configured):
// 0 bits for one SRS port; Table 7.3.1.1.2-5 for two ports at maxRank 1
// (3 bits fullyAndPartialAndNonCoherent, 1 nonCoherent), -4 at maxRank 2
// (4 / 2); Table 7.3.1.1.2-3 for four ports at maxRank 1 (5 / 4 / 2 by
// codebookSubset fully / partial / nonCoherent), -2 at maxRank 2..4
// (6 / 5 / 4). partialAndNonCoherent has no two-port table. The uplink
// stays one codeword (TS 38.211 6.3.1.3). codebookSubset is the TS
// 38.331 index: 0 fullyAndPartialAndNonCoherent, 1 partialAndNonCoherent,
// 2 nonCoherent.
func ulPrecodingBits(srsPorts, maxRank, subset int64) (int64, bool) {
	switch srsPorts {
	case 1:
		return 0, maxRank == 1
	case 2:
		switch {
		case maxRank == 1 && subset == 0:
			return 3, true
		case maxRank == 1 && subset == 2:
			return 1, true
		case maxRank == 2 && subset == 0:
			return 4, true
		case maxRank == 2 && subset == 2:
			return 2, true
		}
	case 4:
		switch {
		case maxRank == 1 && subset == 0:
			return 5, true
		case maxRank == 1 && subset == 1:
			return 4, true
		case maxRank == 1 && subset == 2:
			return 2, true
		case maxRank >= 2 && maxRank <= 4 && subset == 0:
			return 6, true
		case maxRank >= 2 && maxRank <= 4 && subset == 1:
			return 5, true
		case maxRank >= 2 && maxRank <= 4 && subset == 2:
			return 4, true
		}
	}
	return 0, false
}
