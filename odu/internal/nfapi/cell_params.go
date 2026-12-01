// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package nfapi

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/internal/nrrf"
	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
)

// CellParamsFrom projects the one resolved physical-cell model into the
// OAI-PNF CONFIG.request model. It deliberately has no defaults: every
// deployment-dependent value comes from cell.Resolve.
//
// The resolved cell carries the carrier centre (radio.dl_frequency_khz, the
// TS 38.104 F_REF the O1 arfcnDL names). SCF 222.10 Table 3.3.2.4-1 defines
// dl-Frequency / ul-Frequency as the "Absolute frequency of DL in KHz ...
// Interpreted as PointA or f0, depending on the PHY capability TLV
// meaningOfCarrierFrequency"; the OAI PNF reads it as Point A
// (openair1/PHY/INIT/nr_init.c: dl_CarrierFreq = (dl_bw_khz/2 +
// dl_frequency)*1000), so the TLVs carry Point A = centre - half the carrier
// grid (TS 38.104 clause 5.4.2.2 inverse, nrrf.PointAFrequencyKHz). Sending
// the centre put the on-air carrier and SSB half a carrier above what the
// MIB, SIB1 and the O1 ssbFrequency describe.
func CellParamsFrom(c cell.Params) (CellParams, error) {
	scsKHz := uint32(15) << c.SCSCommon // TS 38.211 Table 4.2-1: 2^mu x 15 kHz
	dlPointA, err := nrrf.PointAFrequencyKHz(uint64(c.DLFrequencyKHz), c.DLGridSize, scsKHz)
	if err != nil {
		return CellParams{}, fmt.Errorf("downlink Point A from the carrier centre: %w", err)
	}
	ulPointA, err := nrrf.PointAFrequencyKHz(uint64(c.ULFrequencyKHz), c.ULGridSize, scsKHz)
	if err != nil {
		return CellParams{}, fmt.Errorf("uplink Point A from the carrier centre: %w", err)
	}
	unusedRoots := append([]uint16(nil), c.UnusedRootSequences...)
	return CellParams{
		DLBandwidthMHz: c.DLBandwidthMHz, DLFrequencyKHz: uint32(dlPointA),
		DLK0: c.DLK0, DLGridSize: c.DLGridSize, NumTxAnt: uint16(c.NumTxAnt),
		ULBandwidthMHz: c.ULBandwidthMHz, ULFrequencyKHz: uint32(ulPointA),
		ULK0: c.ULK0, ULGridSize: c.ULGridSize, NumRxAnt: uint16(c.NumRxAnt),
		PhysCellID: c.PhysCellID, FrameDuplexType: c.FrameDuplexType,
		SSPBCHPower: c.SSPBCHPower,

		SCSCommon:              c.SCSCommon,
		PRACHSequenceLength:    c.PRACHSequenceLength,
		PRACHSubCSpacing:       c.PRACHSubCSpacing,
		RestrictedSetConfig:    c.RestrictedSetConfig,
		NumPRACHFdOccasions:    c.NumPRACHFdOccasions,
		PRACHConfigIndex:       c.PRACHConfigIndex,
		PRACHRootSequenceIndex: c.PRACHRootSequenceIndex,
		NumRootSequences:       c.NumRootSequences,
		PRACHK1:                c.PRACHK1,
		PRACHZeroCorrConf:      c.PRACHZeroCorrConf,

		// SCF 222.10 Table 3.3.2.4-6 requires one or more unused roots per
		// FD occasion for noise estimation. The count follows the resolved
		// complementary L139 list so the two cannot diverge.
		NumUnusedRootSequences: uint16(len(unusedRoots)),
		UnusedRootSequences:    unusedRoots,
		SSBPerRACH:             c.SSBPerRACH,

		// The resolved deployment profile is one NR carrier.
		PRACHMultipleCarriersInABand: 0,

		SSBOffsetPointA:     c.SSBOffsetPointA,
		BetaPSS:             c.BetaPSS,
		SSBPeriod:           c.SSBPeriod,
		SSBSubcarrierOffset: c.SSBSubcarrierOffset,
		SSBMask:             []uint32{c.SSBMask[0], c.SSBMask[1]},

		TDDPeriod:  c.TDDPeriod,
		SlotConfig: append([]uint8(nil), c.SlotConfig...),
	}, nil
}
