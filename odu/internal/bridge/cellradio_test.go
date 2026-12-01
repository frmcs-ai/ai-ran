// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

import (
	"reflect"
	"testing"

	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
)

func TestCellRadioProjectsEveryCField(t *testing.T) {
	if err := Init(testBridgeConfig(64, 64)); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(Shutdown)

	p := cell.Params{
		PhysCellID: 777, SCSCommon: 1, FrameDuplexType: 1,
		DLBandwidthMHz: 40, DLFrequencyKHz: 3600120, DLGridSize: 106, NumTxAnt: 2,
		ULBandwidthMHz: 40, ULFrequencyKHz: 3600150, ULGridSize: 106, NumRxAnt: 3,
		SSBOffsetPointA: 86, SSBSubcarrierOffset: 7, SSBPeriod: 2,
		BetaPSS: 1, SSPBCHPower: -25, SSBMask: [2]uint32{0x80000000, 0},
		PRACHSequenceLength: 1, PRACHSubCSpacing: 1, RestrictedSetConfig: 0,
		NumPRACHFdOccasions: 1, PRACHConfigIndex: 98,
		PRACHRootSequenceIndex: 17, NumRootSequences: 16,
		PRACHZeroCorrConf: 13, SSBPerRACH: 3, PRACHK1: 9,
		TDDPeriod: 6, SlotsPerPeriod: 10,
		SlotDir: []uint8{cell.SlotDL, cell.SlotDL, cell.SlotDL, cell.SlotFlexible,
			cell.SlotUL, cell.SlotUL, cell.SlotDL, cell.SlotDL, cell.SlotDL, cell.SlotDL},
		PUCCHHoppingID: 42, CORESET0BWPStart: 27, CORESET0BWPSize: 48,
		CORESET0Index: 12, SSBSCSKHz: 30,
	}
	if err := CellRadio(uint32(p.PhysCellID), p); err != nil {
		t.Fatalf("CellRadio: %v", err)
	}
	got, valid, ok := activeCellParamsForTest()
	if !ok {
		t.Fatal("C cell was not installed")
	}
	if valid != 1 {
		t.Fatalf("active C cell valid=%d, want 1 after boundary validation", valid)
	}

	want := p
	want.SlotDir = make([]uint8, cell.MaxSlots)
	for i := range want.SlotDir {
		want.SlotDir[i] = p.SlotDir[i%len(p.SlotDir)]
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("active C projection mismatch:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestCellRadioRejectsIncompleteTDDProjection(t *testing.T) {
	p := cell.Params{SlotsPerPeriod: 2, SlotDir: []uint8{cell.SlotDL}}
	if err := CellRadio(1, p); err == nil {
		t.Fatal("CellRadio accepted a truncated resolved TDD pattern")
	}
}
