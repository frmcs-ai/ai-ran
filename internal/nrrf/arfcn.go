// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package nrrf contains integer-only NR radio-frequency mappings taken from
// the checked-in 3GPP base-station RF specification.
package nrrf

import "fmt"

const (
	// TS 38.104 v19.5.0 Table 5.4.2.1-1 upper endpoint of the
	// global NR-ARFCN raster.
	MaxNRARFCN uint32 = 3279165

	// TS 38.104 v19.5.0 Table 5.4.2.1-1 global frequency raster.
	globalRasterRange1LastARFCN  uint32 = 599999
	globalRasterRange2FirstARFCN uint32 = 600000
	globalRasterRange2LastARFCN  uint32 = 2016666
	globalRasterRange3FirstARFCN uint32 = 2016667
	globalRasterRange1StepKHz    uint64 = 5
	globalRasterRange2StepKHz    uint64 = 15
	globalRasterRange3StepKHz    uint64 = 60
	globalRasterRange2OffsetKHz  uint64 = 3000000
	globalRasterRange3OffsetKHz  uint64 = 24250080

	// TS 38.104 v19.5.0 clause 5.4.2.2 locates the channel reference
	// at subcarrier 0 for an even grid and subcarrier 6 for an odd grid.
	subcarriersPerResourceBlock uint64 = 12
	oddGridReferenceSubcarrier uint64 = 6

	// TS 38.104 v19.5.0 Table 5.4.2.3-1, band n78, 30 kHz channel raster:
	// first NR-ARFCN 620000, step size 2, last NR-ARFCN 653332.
	N78Raster30KHzFirst uint32 = 620000
	N78Raster30KHzStep  uint32 = 2
	N78Raster30KHzLast  uint32 = 653332
)

// ARFCNToFrequencyKHz applies TS 38.104 v19.5.0 clause 5.4.2.1:
//
//	F_REF = F_REF-Offs + DeltaF_Global * (N_REF - N_REF-Offs)
//
// Table 5.4.2.1-1 defines the exact rows implemented below:
//   - 0..599999: DeltaF_Global=5 kHz, F_REF-Offs=0 MHz, N_REF-Offs=0;
//   - 600000..2016666: 15 kHz, 3000 MHz, 600000;
//   - 2016667..3279165: 60 kHz, 24250.08 MHz, 2016667.
//
// Frequencies are kept in kHz so every offset and step is integral.
func ARFCNToFrequencyKHz(arfcn uint32) (uint64, error) {
	switch {
	case arfcn <= globalRasterRange1LastARFCN:
		return uint64(arfcn) * globalRasterRange1StepKHz, nil
	case arfcn <= globalRasterRange2LastARFCN:
		return globalRasterRange2OffsetKHz + uint64(arfcn-globalRasterRange2FirstARFCN)*globalRasterRange2StepKHz, nil
	case arfcn <= MaxNRARFCN:
		return globalRasterRange3OffsetKHz + uint64(arfcn-globalRasterRange3FirstARFCN)*globalRasterRange3StepKHz, nil
	default:
		return 0, fmt.Errorf("NR-ARFCN %d is outside TS 38.104 clause 5.4.2.1 range 0..%d", arfcn, MaxNRARFCN)
	}
}

// ValidateN78Raster30KHz rejects values outside, or between points of, the
// band-n78 30 kHz channel raster in TS 38.104 v19.5.0 Table 5.4.2.3-1.
func ValidateN78Raster30KHz(arfcn uint32) error {
	if arfcn < N78Raster30KHzFirst || arfcn > N78Raster30KHzLast ||
		(arfcn-N78Raster30KHzFirst)%N78Raster30KHzStep != 0 {
		return fmt.Errorf(
			"NR-ARFCN %d is not on TS 38.104 Table 5.4.2.3-1 band n78 30 kHz raster %d..<%d>..%d",
			arfcn, N78Raster30KHzFirst, N78Raster30KHzStep, N78Raster30KHzLast,
		)
	}
	return nil
}

// ChannelReferenceFrequencyKHz applies TS 38.104 v19.5.0 clause 5.4.2.2.
// For N_RB mod 2 = 0 the RF reference is k=0 of PRB floor(N_RB/2); for
// N_RB mod 2 = 1 it is k=6 of that PRB. pointAKHz is the center of subcarrier
// 0 of common resource block 0, as defined by local TS 38.211 clause 4.4.4.3.
func ChannelReferenceFrequencyKHz(pointAKHz uint64, nRB uint16, scsKHz uint32) (uint64, error) {
	if nRB == 0 {
		return 0, fmt.Errorf("channel grid N_RB must be greater than zero")
	}
	if scsKHz == 0 {
		return 0, fmt.Errorf("channel grid subcarrier spacing must be greater than zero")
	}
	k := uint64(0)
	if nRB%2 != 0 {
		k = oddGridReferenceSubcarrier
	}
	subcarrier := uint64(nRB/2)*subcarriersPerResourceBlock + k
	return pointAKHz + subcarrier*uint64(scsKHz), nil
}

// PointAFrequencyKHz is the inverse location calculation for clause 5.4.2.2:
// it recovers Point A from the RF reference frequency and configured grid.
func PointAFrequencyKHz(referenceKHz uint64, nRB uint16, scsKHz uint32) (uint64, error) {
	if nRB == 0 {
		return 0, fmt.Errorf("channel grid N_RB must be greater than zero")
	}
	if scsKHz == 0 {
		return 0, fmt.Errorf("channel grid subcarrier spacing must be greater than zero")
	}
	k := uint64(0)
	if nRB%2 != 0 {
		k = oddGridReferenceSubcarrier
	}
	offsetKHz := (uint64(nRB/2)*subcarriersPerResourceBlock + k) * uint64(scsKHz)
	if referenceKHz < offsetKHz {
		return 0, fmt.Errorf("RF reference frequency %d kHz is below the %d kHz grid-center offset", referenceKHz, offsetKHz)
	}
	return referenceKHz - offsetKHz, nil
}

// SSBReferenceFrequencyKHzFR1KSSBZero derives the frequency identified by
// NRCellDU.ssbFrequency for the shipped kSSB=0 FR1 profile. Local TS 38.211
// clause 4.4.4.2 defines offsetToPointA in 15 kHz resource blocks for FR1;
// the checked-in NRCellDU YANG defines ssbFrequency as RE 0/subcarrier 0 of
// RB 10 of the cell-defining SS/PBCH block. Non-zero kSSB is deliberately not
// accepted here because that additional offset is outside this local formula.
func SSBReferenceFrequencyKHzFR1KSSBZero(pointAKHz uint64, offsetToPointA uint16, ssbSCSKHz uint32) (uint64, error) {
	if ssbSCSKHz == 0 {
		return 0, fmt.Errorf("SSB subcarrier spacing must be greater than zero")
	}
	const (
		fr1ReferenceSCSKHz = uint64(15)
		subcarriersPerRB   = uint64(12)
		ssbReferenceRB     = uint64(10)
	)
	firstSSBRBKHz := pointAKHz + uint64(offsetToPointA)*subcarriersPerRB*fr1ReferenceSCSKHz
	return firstSSBRBKHz + ssbReferenceRB*subcarriersPerRB*uint64(ssbSCSKHz), nil
}
