// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package nfapi

import (
	"encoding/binary"
	"reflect"
	"testing"
)

func TestCellParamsFromMapsCompleteResolvedCell(t *testing.T) {
	resolved := testResolvedCell()
	resolved.SSBMask[1] = 0x01020304 // exercise both SCF mask words
	wantSlots := append([]uint8(nil), resolved.SlotConfig...)
	got, err := CellParamsFrom(resolved)
	if err != nil {
		t.Fatal(err)
	}
	want := CellParams{
		// Point A of the 106-RB, 30 kHz carrier centred at 3600120 kHz:
		// 3600120 - 53*12*30 (TS 38.104 clause 5.4.2.2 inverse).
		DLBandwidthMHz: 40, DLFrequencyKHz: 3581040, DLK0: 11,
		DLGridSize: 106, NumTxAnt: 2,
		ULBandwidthMHz: 40, ULFrequencyKHz: 3581040, ULK0: 22,
		ULGridSize: 106, NumRxAnt: 2,
		PhysCellID: 321, FrameDuplexType: 1, SSPBCHPower: -25,
		SCSCommon:           1,
		PRACHSequenceLength: 1, PRACHSubCSpacing: 1,
		RestrictedSetConfig: 0, NumPRACHFdOccasions: 1,
		PRACHConfigIndex: 98, PRACHRootSequenceIndex: 1,
		NumRootSequences: 16, PRACHK1: 7, PRACHZeroCorrConf: 13,
		NumUnusedRootSequences:       uint16(len(resolved.UnusedRootSequences)),
		UnusedRootSequences:          append([]uint16(nil), resolved.UnusedRootSequences...),
		SSBPerRACH:                   3,
		PRACHMultipleCarriersInABand: 0,
		SSBOffsetPointA:              86, BetaPSS: 1, SSBPeriod: 2,
		SSBSubcarrierOffset: 3,
		SSBMask:             []uint32{0x80000000, 0x01020304},
		TDDPeriod:           6, SlotConfig: wantSlots,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CellParamsFrom() mismatch:\n got: %#v\nwant: %#v", got, want)
	}

	// The wire projection owns its slice: a later mutation of the source
	// resolved cell must not alter a CONFIG.request already being built.
	resolved.SlotConfig[0] = 2
	if got.SlotConfig[0] != wantSlots[0] {
		t.Fatal("CellParamsFrom retained the source SlotConfig backing array")
	}
}

func TestGeneratedConfigRequestCarriesFullSCFTDDTable(t *testing.T) {
	resolved := testResolvedCell()
	params, err := CellParamsFrom(resolved)
	if err != nil {
		t.Fatal(err)
	}
	params.P7VNFAddr = "127.0.0.1"
	params.BCHPayloadFlag = 1
	params.MIB = 0
	params.BeamIDs = []uint8{7, 11}
	params.RSSIMeasurement = 1
	params.VendorTagF002 = 0x11223344
	params.VendorTagA002 = 0x5a
	params.P7VNFPort = 50011
	params.TimingWindow = 30
	params.TimingInfoMode = 3
	params.TimingInfoPeriod = 10

	body := BuildConfigRequest(params)
	if body[0] != 134 {
		t.Fatalf("num_tlv = %d, want 134 after beta-PSS was added", body[0])
	}
	tlvs := parseConfigTLVs(t, body)

	assertU8TLV(t, tlvs, 0x101e, resolved.BetaPSS)
	assertU8TLV(t, tlvs, 0x1014, resolved.NumPRACHFdOccasions)
	assertU8TLV(t, tlvs, 0x1016, resolved.NumRootSequences)
	assertU8TLV(t, tlvs, 0x101b, resolved.SSBPerRACH)
	assertU16TLV(t, tlvs, 0x1017, resolved.PRACHK1)
	assertU16TLV(t, tlvs, 0x1019, uint16(len(resolved.UnusedRootSequences)))
	unusedRoots := valuesForTag(tlvs, 0x101a)
	if len(unusedRoots) != len(resolved.UnusedRootSequences) {
		t.Fatalf("unused-root TLV count = %d, want %d", len(unusedRoots), len(resolved.UnusedRootSequences))
	}
	for i, raw := range unusedRoots {
		if len(raw) != 2 || binary.BigEndian.Uint16(raw) != resolved.UnusedRootSequences[i] {
			t.Fatalf("unused root %d = %x, want %d", i, raw, resolved.UnusedRootSequences[i])
		}
	}

	power := valuesForTag(tlvs, 0x100e)
	if len(power) != 1 || len(power[0]) != 4 || int32(binary.BigEndian.Uint32(power[0])) != resolved.SSPBCHPower {
		t.Fatalf("ss-PBCH power TLV = %x, want %d", power, resolved.SSPBCHPower)
	}
	masks := valuesForTag(tlvs, 0x1022)
	if len(masks) != 2 || binary.BigEndian.Uint32(masks[0]) != resolved.SSBMask[0] || binary.BigEndian.Uint32(masks[1]) != resolved.SSBMask[1] {
		t.Fatalf("SSB mask TLVs = %x, want [%08x %08x]", masks, resolved.SSBMask[0], resolved.SSBMask[1])
	}
	beams := valuesForTag(tlvs, 0x1023)
	if len(beams) != 64 {
		t.Fatalf("beam ID TLV count = %d, want 64", len(beams))
	}
	for i, beam := range beams {
		want := uint8(0)
		if i < len(params.BeamIDs) {
			want = params.BeamIDs[i]
		}
		if len(beam) != 1 || beam[0] != want {
			t.Fatalf("beam ID %d = %x, want %d", i, beam, want)
		}
	}
	assertU32TLV(t, tlvs, 0xf002, params.VendorTagF002)
	assertU8TLV(t, tlvs, 0xa002, params.VendorTagA002)

	slots := valuesForTag(tlvs, 0x1027)
	if len(slots) != 80*14 {
		t.Fatalf("slotConfig TLV count = %d, want 1120", len(slots))
	}
	for i, value := range slots {
		if len(value) != 1 || value[0] != resolved.SlotConfig[i] {
			t.Fatalf("slotConfig symbol %d = %x, want %d", i, value, resolved.SlotConfig[i])
		}
	}
}

func TestGeneratedConfigRequestRejectsIncompleteTDDTable(t *testing.T) {
	params, err := CellParamsFrom(testResolvedCell())
	if err != nil {
		t.Fatal(err)
	}
	params.SlotConfig = params.SlotConfig[:len(params.SlotConfig)-1]
	defer func() {
		if recover() == nil {
			t.Fatal("BuildConfigRequest accepted fewer than 80 x 14 slotConfig symbols")
		}
	}()
	BuildConfigRequest(params)
}

func TestGeneratedPNFConfigRequestCarriesConfiguredPHYBytes(t *testing.T) {
	want := []byte{0x00, 0x02, 0x00, 0x01, 0xaa, 0xbb, 0xcc}
	body := BuildPNFConfigRequest(PNFConfigParams{PHYConfig: want})
	values := valuesForTag(parseConfigTLVs(t, body), 0x1003)
	if len(values) != 1 || !reflect.DeepEqual(values[0], want) {
		t.Fatalf("PNF PHY config TLV = %x, want %x", values, want)
	}
}

func TestGeneratedPNFConfigRequestAllowsEmptyConfiguredPHYBytes(t *testing.T) {
	body := BuildPNFConfigRequest(PNFConfigParams{})
	values := valuesForTag(parseConfigTLVs(t, body), 0x1003)
	if len(values) != 1 || len(values[0]) != 0 {
		t.Fatalf("empty PNF PHY config TLV = %x, want one zero-length value", values)
	}
}

type wireTLV struct {
	tag   uint16
	value []byte
}

func parseConfigTLVs(t *testing.T, body []byte) []wireTLV {
	t.Helper()
	if len(body) < 1 {
		t.Fatal("empty CONFIG.request body")
	}
	var out []wireTLV
	for offset := 1; offset < len(body); {
		if offset+4 > len(body) {
			t.Fatalf("truncated TLV header at byte %d", offset)
		}
		tag := binary.BigEndian.Uint16(body[offset:])
		length := int(binary.BigEndian.Uint16(body[offset+2:]))
		valueStart := offset + 4
		valueEnd := valueStart + length
		if valueEnd > len(body) {
			t.Fatalf("tag %#04x length %d exceeds body", tag, length)
		}
		out = append(out, wireTLV{tag: tag, value: append([]byte(nil), body[valueStart:valueEnd]...)})
		offset = valueEnd + (4-length%4)%4
	}
	return out
}

func valuesForTag(tlvs []wireTLV, tag uint16) [][]byte {
	var out [][]byte
	for _, tlv := range tlvs {
		if tlv.tag == tag {
			out = append(out, tlv.value)
		}
	}
	return out
}

func assertU8TLV(t *testing.T, tlvs []wireTLV, tag uint16, want uint8) {
	t.Helper()
	got := valuesForTag(tlvs, tag)
	if len(got) != 1 || len(got[0]) != 1 || got[0][0] != want {
		t.Fatalf("tag %#04x = %x, want u8 %d", tag, got, want)
	}
}

func assertU16TLV(t *testing.T, tlvs []wireTLV, tag uint16, want uint16) {
	t.Helper()
	got := valuesForTag(tlvs, tag)
	if len(got) != 1 || len(got[0]) != 2 || binary.BigEndian.Uint16(got[0]) != want {
		t.Fatalf("tag %#04x = %x, want u16 %d", tag, got, want)
	}
}

func assertU32TLV(t *testing.T, tlvs []wireTLV, tag uint16, want uint32) {
	t.Helper()
	got := valuesForTag(tlvs, tag)
	if len(got) != 1 || len(got[0]) != 4 || binary.BigEndian.Uint32(got[0]) != want {
		t.Fatalf("tag %#04x = %x, want u32 %d", tag, got, want)
	}
}

func mustCellParams(t *testing.T, m *Manager) CellParams {
	t.Helper()
	c, err := m.CellParams()
	if err != nil {
		t.Fatal(err)
	}
	return c
}
