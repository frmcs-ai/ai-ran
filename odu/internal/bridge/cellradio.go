// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

/*
#cgo CFLAGS: -I${SRCDIR}/../../c/include
#include "gnb_cell.h"
#include "up_api.h"

static int gnb_cell_snapshot(struct gnb_cell_params *out) {
    const struct gnb_cell_params *c = gnb_up_cell();
    if (!c || !out) return 0;
    *out = *c;
    return 1;
}
*/
import "C"

import (
	"fmt"
	"unsafe"

	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
)

// CellRadio projects the already resolved physical-cell configuration into
// the C scheduler/encoder model. There is intentionally no partial overlay and
// no default: cell.Resolve is the sole constructor of operational values.
// valid remains clear here; the C trust boundary validates the candidate,
// derives fields such as CORESET#0 width, and marks it active atomically.
// Every field below is an ABI projection, not a second derivation point:
// TS 38.331/38.211/38.213 translations remain in cell.Resolve and its helpers.
// valid is activation state rather than a 3GPP or SMO configuration value, so
// it stays clear until the C boundary accepts the complete candidate.
func CellRadio(cellID uint32, p cell.Params) error {
	if p.SlotsPerPeriod == 0 || int(p.SlotsPerPeriod) != len(p.SlotDir) {
		return fmt.Errorf("bridge: resolved TDD pattern has %d directions, want slots_per_period=%d",
			len(p.SlotDir), p.SlotsPerPeriod)
	}
	if len(p.SlotDir) > cell.MaxSlots {
		return fmt.Errorf("bridge: resolved TDD pattern has %d slots, maximum is %d",
			len(p.SlotDir), cell.MaxSlots)
	}

	var cp C.struct_gnb_cell_params
	C.gnb_cell_params_reset(&cp)
	cp.phys_cell_id = C.uint16_t(p.PhysCellID)
	cp.scs_common = C.uint8_t(p.SCSCommon)
	cp.frame_duplex_type = C.uint8_t(p.FrameDuplexType)

	cp.dl_bandwidth_mhz = C.uint16_t(p.DLBandwidthMHz)
	cp.dl_frequency_khz = C.uint32_t(p.DLFrequencyKHz)
	cp.dl_grid_size = C.uint16_t(p.DLGridSize)
	cp.dl_bwp_start = C.uint16_t(p.DLBWPStart)
	cp.dl_bwp_size = C.uint16_t(p.DLBWPSize)
	cp.ul_bwp_start = C.uint16_t(p.ULBWPStart)
	cp.ul_bwp_size = C.uint16_t(p.ULBWPSize)
	cp.ul_bwp2_start = C.uint16_t(p.ULBWP2Start)
	cp.ul_bwp2_size = C.uint16_t(p.ULBWP2Size)
	cp.ul_bwp_id = C.uint8_t(p.ULBWPId)
	cp.ul_bwp2_id = C.uint8_t(p.ULBWP2Id)
	cp.num_tx_ant = C.uint8_t(p.NumTxAnt)
	cp.ul_bandwidth_mhz = C.uint16_t(p.ULBandwidthMHz)
	cp.ul_frequency_khz = C.uint32_t(p.ULFrequencyKHz)
	cp.ul_grid_size = C.uint16_t(p.ULGridSize)
	cp.num_rx_ant = C.uint8_t(p.NumRxAnt)

	cp.ssb_offset_point_a = C.uint16_t(p.SSBOffsetPointA)
	cp.ssb_subcarrier_offset = C.uint8_t(p.SSBSubcarrierOffset)
	cp.ssb_period = C.uint8_t(p.SSBPeriod)
	cp.beta_pss = C.uint8_t(p.BetaPSS)
	cp.ss_pbch_power = C.int32_t(p.SSPBCHPower)
	cp.n_ta_offset = C.uint32_t(p.NTAOffset)
	cp.ntn_koffset_cell = C.uint16_t(p.NTNKoffsetCell)
	cp.ntn_kmac = C.uint16_t(p.NTNKmac)
	if p.NTN {
		cp.ntn = 1
	}
	cp.ssb_mask[0] = C.uint32_t(p.SSBMask[0])
	cp.ssb_mask[1] = C.uint32_t(p.SSBMask[1])

	cp.prach_sequence_length = C.uint8_t(p.PRACHSequenceLength)
	cp.prach_sub_c_spacing = C.uint8_t(p.PRACHSubCSpacing)
	cp.restricted_set_config = C.uint8_t(p.RestrictedSetConfig)
	cp.num_prach_fd_occasions = C.uint8_t(p.NumPRACHFdOccasions)
	cp.prach_config_index = C.uint8_t(p.PRACHConfigIndex)
	cp.prach_root_sequence_index = C.uint16_t(p.PRACHRootSequenceIndex)
	cp.num_root_sequences = C.uint8_t(p.NumRootSequences)
	cp.prach_zero_corr_conf = C.uint8_t(p.PRACHZeroCorrConf)
	cp.ssb_per_rach = C.uint8_t(p.SSBPerRACH)
	cp.prach_k1 = C.uint16_t(p.PRACHK1)

	cp.tdd_period = C.uint8_t(p.TDDPeriod)
	cp.slots_per_period = C.uint8_t(p.SlotsPerPeriod)
	for i := 0; i < cell.MaxSlots; i++ {
		cp.slot_dir[i] = C.uint8_t(p.SlotDir[i%len(p.SlotDir)])
	}
	// The special slot's leading downlink symbols (TS 38.213 11.1); the C
	// side derives the full downlink and uplink slots itself.
	dlSymbols := p.SlotDLSymbols
	if len(dlSymbols) != len(p.SlotDir) {
		dlSymbols = cell.DLSymbolsPerSlot(p.SlotConfig, len(p.SlotDir))
	}
	for i := 0; i < cell.MaxSlots; i++ {
		cp.slot_dl_symbols[i] = C.uint8_t(dlSymbols[i%len(dlSymbols)])
	}
	// ... and its trailing uplink symbols, which a Type-1 HARQ-ACK codebook
	// counts (TS 38.213 9.1.2.1: a row with a symbol "configured as UL by
	// tdd-UL-DL-ConfigurationCommon" is no occasion).
	ulSymbols := cell.ULSymbolsPerSlot(p.SlotConfig, len(p.SlotDir))
	for i := 0; i < cell.MaxSlots; i++ {
		cp.slot_ul_symbols[i] = C.uint8_t(ulSymbols[i%len(ulSymbols)])
	}

	cp.pucch_hopping_id = C.uint16_t(p.PUCCHHoppingID)
	cp.coreset0_bwp_start = C.uint16_t(p.CORESET0BWPStart)
	cp.coreset0_bwp_size = C.uint16_t(p.CORESET0BWPSize)
	cp.coreset0_index = C.uint8_t(p.CORESET0Index)
	if p.CORESET0Tables40MHz {
		cp.coreset0_tables_40mhz = 1
	}
	cp.ssb_scs_khz = C.uint16_t(p.SSBSCSKHz)
	if p.FR2 {
		cp.fr2 = 1
	}
	cp.valid = 0

	rc := C.gnb_up_cell_config(C.uint32_t(cellID), unsafe.Pointer(&cp),
		C.size_t(unsafe.Sizeof(cp)))
	if rc != 0 {
		return fmt.Errorf("gnb_up_cell_config(radio): rc=%d", int(rc))
	}
	return nil
}

// activeCellParamsForTest snapshots every C cell field after installation.
// It is kept private: production code consumes the resolved Go object rather
// than reading configuration back from C and creating a second authority.
func activeCellParamsForTest() (cell.Params, uint8, bool) {
	var cp C.struct_gnb_cell_params
	if C.gnb_cell_snapshot(&cp) == 0 {
		return cell.Params{}, 0, false
	}
	p := cell.Params{
		PhysCellID: uint16(cp.phys_cell_id), SCSCommon: uint8(cp.scs_common),
		FrameDuplexType: uint8(cp.frame_duplex_type),
		DLBandwidthMHz:  uint16(cp.dl_bandwidth_mhz),
		DLFrequencyKHz:  uint32(cp.dl_frequency_khz), DLGridSize: uint16(cp.dl_grid_size),
		DLBWPStart: uint16(cp.dl_bwp_start), DLBWPSize: uint16(cp.dl_bwp_size),
		ULBWPStart: uint16(cp.ul_bwp_start), ULBWPSize: uint16(cp.ul_bwp_size),
		ULBWP2Start: uint16(cp.ul_bwp2_start), ULBWP2Size: uint16(cp.ul_bwp2_size),
		ULBWPId: uint8(cp.ul_bwp_id), ULBWP2Id: uint8(cp.ul_bwp2_id),
		NumTxAnt: uint8(cp.num_tx_ant), ULBandwidthMHz: uint16(cp.ul_bandwidth_mhz),
		ULFrequencyKHz: uint32(cp.ul_frequency_khz), ULGridSize: uint16(cp.ul_grid_size),
		NumRxAnt:            uint8(cp.num_rx_ant),
		SSBOffsetPointA:     uint16(cp.ssb_offset_point_a),
		SSBSubcarrierOffset: uint8(cp.ssb_subcarrier_offset), SSBPeriod: uint8(cp.ssb_period),
		BetaPSS: uint8(cp.beta_pss), SSPBCHPower: int32(cp.ss_pbch_power), NTAOffset: uint32(cp.n_ta_offset),
		NTNKoffsetCell: uint16(cp.ntn_koffset_cell), NTNKmac: uint16(cp.ntn_kmac), NTN: cp.ntn != 0,
		SSBMask:                [2]uint32{uint32(cp.ssb_mask[0]), uint32(cp.ssb_mask[1])},
		PRACHSequenceLength:    uint8(cp.prach_sequence_length),
		PRACHSubCSpacing:       uint8(cp.prach_sub_c_spacing),
		RestrictedSetConfig:    uint8(cp.restricted_set_config),
		NumPRACHFdOccasions:    uint8(cp.num_prach_fd_occasions),
		PRACHConfigIndex:       uint8(cp.prach_config_index),
		PRACHRootSequenceIndex: uint16(cp.prach_root_sequence_index),
		NumRootSequences:       uint8(cp.num_root_sequences),
		PRACHZeroCorrConf:      uint8(cp.prach_zero_corr_conf),
		SSBPerRACH:             uint8(cp.ssb_per_rach), PRACHK1: uint16(cp.prach_k1),
		TDDPeriod: uint8(cp.tdd_period), SlotsPerPeriod: uint8(cp.slots_per_period),
		PUCCHHoppingID:   uint16(cp.pucch_hopping_id),
		CORESET0BWPStart: uint16(cp.coreset0_bwp_start),
		CORESET0BWPSize:  uint16(cp.coreset0_bwp_size),
		CORESET0Index:    uint8(cp.coreset0_index), CORESET0Tables40MHz: cp.coreset0_tables_40mhz != 0,
		SSBSCSKHz: uint16(cp.ssb_scs_khz), FR2: cp.fr2 != 0,
	}
	p.SlotDir = make([]uint8, cell.MaxSlots)
	for i := range p.SlotDir {
		p.SlotDir[i] = uint8(cp.slot_dir[i])
	}
	return p, uint8(cp.valid), true
}
