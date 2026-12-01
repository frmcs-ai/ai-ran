// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package nfapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/codecs/gen/nfapi/oaiwire"
	"github.com/mmt/mmt-studio-gnb/codecs/gen/nfapi/transport"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
)

type emptyAfterLadderLink struct {
	response []byte
}

func (l *emptyAfterLadderLink) Send(frame []byte) error {
	h, _, err := oaiwire.DecodeP5(frame)
	if err != nil {
		return err
	}
	rsp := map[uint16]uint16{
		oaiwire.WirePNFParamReq:  oaiwire.WirePNFParamRsp,
		oaiwire.WirePNFConfigReq: oaiwire.WirePNFConfigRsp,
		oaiwire.WirePNFStartReq:  oaiwire.WirePNFStartRsp,
		oaiwire.WireParamReq:     oaiwire.WireParamRsp,
		oaiwire.WireConfigReq:    oaiwire.WireConfigRsp,
		oaiwire.WireStartReq:     oaiwire.WireStartRsp,
	}
	l.response = oaiwire.EncodeP5(h.PhyID, rsp[h.MsgID], nil)
	return nil
}

func (l *emptyAfterLadderLink) Recv(context.Context) ([]byte, error) {
	if len(l.response) == 0 {
		return nil, nil
	}
	frame := l.response
	l.response = nil
	return frame, nil
}

func (*emptyAfterLadderLink) Close() error { return nil }

func TestRunSessionRejectsEmptyFrameAfterStart(t *testing.T) {
	m, err := New(testManagerConfig(), testLogger())
	if err != nil {
		t.Fatal(err)
	}
	err = m.runSession(context.Background(), &emptyAfterLadderLink{})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("runSession empty post-start frame error = %v, want unexpected EOF", err)
	}
}

func testLogger() logpkg.Logger {
	return logpkg.Discard()
}

func testResolvedCell() cell.Params {
	periodDir := []uint8{
		cell.SlotDL, cell.SlotDL, cell.SlotDL, cell.SlotDL, cell.SlotDL,
		cell.SlotDL, cell.SlotDL, cell.SlotFlexible, cell.SlotUL, cell.SlotUL,
	}
	periodSymbols := make([]uint8, len(periodDir)*cell.SymbolsPerSlot)
	for slot, direction := range periodDir {
		for symbol := 0; symbol < cell.SymbolsPerSlot; symbol++ {
			value := direction
			if direction == cell.SlotFlexible {
				switch {
				case symbol < 6:
					value = cell.SlotDL
				case symbol < 10:
					value = cell.SlotFlexible
				default:
					value = cell.SlotUL
				}
			}
			periodSymbols[slot*cell.SymbolsPerSlot+symbol] = value
		}
	}
	slotConfig := make([]uint8, cell.MaxSlots*cell.SymbolsPerSlot)
	for slot := 0; slot < cell.MaxSlots; slot++ {
		sourceSlot := slot % len(periodDir)
		copy(slotConfig[slot*cell.SymbolsPerSlot:], periodSymbols[sourceSlot*cell.SymbolsPerSlot:(sourceSlot+1)*cell.SymbolsPerSlot])
	}
	unusedRoots := make([]uint16, 122)
	for i := range unusedRoots {
		unusedRoots[i] = uint16((17 + i) % 138)
	}

	return cell.Params{
		PhysCellID: 321, SCSCommon: 1, FrameDuplexType: 1,
		DLBandwidthMHz: 40, DLFrequencyKHz: 3600120, DLK0: 11,
		DLGridSize: 106, NumTxAnt: 2,
		ULBandwidthMHz: 40, ULFrequencyKHz: 3600120, ULK0: 22,
		ULGridSize: 106, NumRxAnt: 2,
		SSBOffsetPointA: 86, SSBSubcarrierOffset: 3, SSBPeriod: 2,
		BetaPSS: 1, SSPBCHPower: -25, SSBMask: [2]uint32{0x80000000, 0},
		PRACHSequenceLength: 1, PRACHSubCSpacing: 1, RestrictedSetConfig: 0,
		NumPRACHFdOccasions: 1, PRACHConfigIndex: 98,
		PRACHRootSequenceIndex: 1, NumRootSequences: 16,
		UnusedRootSequences: unusedRoots,
		PRACHZeroCorrConf:   13, SSBPerRACH: 3, PRACHK1: 7,
		TDDPeriod: 6, SlotsPerPeriod: uint8(len(periodDir)), SlotsPerFrame: 20,
		SlotDir: periodDir, SlotConfig: slotConfig,
		PUCCHHoppingID: 321, CORESET0BWPStart: 0, CORESET0BWPSize: 48,
		CORESET0Index: 12, SSBSCSKHz: 30,
	}
}

func testManagerConfig() Config {
	return Config{
		ListenAddr:           "unused:0",
		P7VNFAddr:            "127.0.0.1",
		P7VNFPort:            50011,
		PhyID:                1,
		PNFPhyID:             0,
		PNFPhyConfig:         []byte{0x00, 0x02, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
		Cell:                 testResolvedCell(),
		TimingWindow:         30,
		TimingInfoMode:       3,
		TimingInfoPeriod:     10,
		ResponseTimeout:      2 * time.Second,
		StartResponseTimeout: 2 * time.Second,
		BCHPayloadFlag:       1,
		MIB:                  0,
		BeamIDs:              []uint8{0},
		RSSIMeasurement:      1,
		VendorTagF002:        2016,
		VendorTagA002:        2,
	}
}

// fakePNF answers the ladder like OAI's PNF: each request gets its
func TestNewRejectsReservedTimingInfoModeBits(t *testing.T) {
	cfg := testManagerConfig()
	cfg.TimingInfoMode = 4

	_, err := New(cfg, nil)
	if err == nil || !strings.Contains(err.Error(), "reserved bits") {
		t.Fatalf("New timing_info_mode=4 error = %v, want reserved-bits rejection", err)
	}
}

// response id; START.request is answered with the vendor 0x0108.
func fakePNF(t *testing.T, l transport.Link, sawPNFConfig, sawConfig *[]byte) {
	rsp := map[uint16]uint16{
		oaiwire.WirePNFParamReq:  oaiwire.WirePNFParamRsp,
		oaiwire.WirePNFConfigReq: oaiwire.WirePNFConfigRsp,
		oaiwire.WirePNFStartReq:  oaiwire.WirePNFStartRsp,
		oaiwire.WireParamReq:     oaiwire.WireParamRsp,
		oaiwire.WireConfigReq:    oaiwire.WireConfigRsp,
		oaiwire.WireStartReq:     oaiwire.WireStartRsp,
	}
	ctx := context.Background()
	for {
		frame, err := l.Recv(ctx)
		if err != nil {
			return
		}
		h, body, err := oaiwire.DecodeP5(frame)
		if err != nil {
			t.Errorf("fake pnf: %v", err)
			return
		}
		switch h.MsgID {
		case oaiwire.WirePNFConfigReq:
			if sawPNFConfig != nil {
				*sawPNFConfig = append([]byte(nil), body...)
			}
		case oaiwire.WireConfigReq:
			if sawConfig != nil {
				*sawConfig = append([]byte(nil), body...)
			}
		}
		id, ok := rsp[h.MsgID]
		if !ok {
			t.Errorf("fake pnf: unexpected msg 0x%04x", h.MsgID)
			return
		}
		if err := l.Send(oaiwire.EncodeP5(h.PhyID, id, nil)); err != nil {
			return
		}
	}
}

// TestLadder runs the full session ladder against the fake PNF and
// checks the RUNNING callback fires and CONFIG carried our endpoint.
func TestLadder(t *testing.T) {
	vnfEnd, pnfEnd := transport.NewPair()
	var gotPNFConfig []byte
	var gotConfig []byte
	go fakePNF(t, pnfEnd, &gotPNFConfig, &gotConfig)

	cfg := testManagerConfig()
	m, err := New(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	running := make(chan struct{})
	m.OnRunning(func() { close(running) })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sessionDone := make(chan error, 1)
	go func() { sessionDone <- m.runSession(ctx, vnfEnd) }()

	select {
	case <-running:
	case err := <-sessionDone:
		t.Fatalf("session ended before RUNNING: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("ladder did not reach RUNNING")
	}

	if len(gotConfig) == 0 {
		t.Error("PNF saw an empty CONFIG.request")
	}
	phyValues := valuesForTag(parseConfigTLVs(t, gotPNFConfig), 0x1003)
	if len(phyValues) != 1 || !bytes.Equal(phyValues[0], cfg.PNFPhyConfig) {
		t.Errorf("PNF_CONFIG.request PHY bytes = %x, want %x", phyValues, cfg.PNFPhyConfig)
	}
	cancel()
	vnfEnd.Close()
	<-sessionDone
}

func TestNewRejectsIncompleteResolvedCell(t *testing.T) {
	resolved := testResolvedCell()
	resolved.SlotConfig = resolved.SlotConfig[:len(resolved.SlotConfig)-1]
	_, err := New(Config{ListenAddr: "unused:0", Cell: resolved}, testLogger())
	if err == nil {
		t.Fatal("New accepted an incomplete SCF slotConfig table")
	}
}

func TestNewRejectsUnsupportedMultiplePRACHFDOccasions(t *testing.T) {
	resolved := testResolvedCell()
	resolved.NumPRACHFdOccasions = 2
	_, err := New(Config{ListenAddr: "unused:0", Cell: resolved}, testLogger())
	if err == nil {
		t.Fatal("New accepted multiple PRACH FD occasions without repeated per-occasion groups")
	}
}

func TestValidateResolvedCellRejectsInvalidUnusedRootLists(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*cell.Params)
	}{
		{"missing", func(c *cell.Params) { c.UnusedRootSequences = nil }},
		{"truncated", func(c *cell.Params) { c.UnusedRootSequences = c.UnusedRootSequences[:len(c.UnusedRootSequences)-1] }},
		{"used root", func(c *cell.Params) { c.UnusedRootSequences[0] = c.PRACHRootSequenceIndex }},
		{"out of range", func(c *cell.Params) { c.UnusedRootSequences[0] = 138 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolved := testResolvedCell()
			tt.mutate(&resolved)
			if err := validateResolvedCell(resolved); err == nil {
				t.Fatal("validateResolvedCell accepted an invalid SCF unused-root list")
			}
		})
	}
}

func TestBuildConfigBodyAddsOnlyManagerOwnedFields(t *testing.T) {
	resolved := testResolvedCell()
	m := &Manager{cfg: Config{
		Cell: resolved, P7VNFAddr: "127.0.0.9", P7VNFPort: 50123,
		TimingWindow: 17, TimingInfoMode: 2, TimingInfoPeriod: 9,
	}}
	body, err := m.buildConfigBody()
	if err != nil {
		t.Fatal(err)
	}
	tlvs := parseConfigTLVs(t, body)
	address := valuesForTag(tlvs, 0x0100)
	if len(address) != 1 || len(address[0]) != 4 || address[0][0] != 127 || address[0][1] != 0 || address[0][2] != 0 || address[0][3] != 9 {
		t.Fatalf("P7 address TLV = %v", address)
	}
	assertU16TLV(t, tlvs, 0x0102, 50123)
	assertU8TLV(t, tlvs, 0x011e, 17)
	assertU8TLV(t, tlvs, 0x011f, 2)
	assertU8TLV(t, tlvs, 0x0120, 9)
	if got := mustCellParams(t, m); got.P7VNFAddr != "" || got.P7VNFPort != 0 || got.TimingWindow != 0 || got.TimingInfoMode != 0 || got.TimingInfoPeriod != 0 {
		t.Fatalf("manager-owned fields leaked into CellParams(): %#v", got)
	}
}
