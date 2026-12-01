// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"bytes"
	"strings"
	"testing"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

func TestBuildMeasurementTimingConfigurationRoundTrip(t *testing.T) {
	wire, err := BuildMeasurementTimingConfiguration(623333, 1, 2, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	var decoded rrcgen.MeasurementTimingConfiguration
	if err := decoded.UnmarshalUPER(wire); err != nil {
		t.Fatalf("decode MeasurementTimingConfiguration: %v", err)
	}
	c1 := decoded.CriticalExtensions.C1
	if decoded.CriticalExtensions.Present != rrcgen.MeasurementTimingConfigurationCriticalExtensionsPresentC1 ||
		c1 == nil || c1.MeasTimingConf == nil || c1.MeasTimingConf.MeasTiming == nil ||
		len(*c1.MeasTimingConf.MeasTiming) != 1 {
		t.Fatalf("decoded criticalExtensions/measTiming is incomplete: %+v", decoded)
	}
	ft := (*c1.MeasTimingConf.MeasTiming)[0].FrequencyAndTiming
	if ft == nil {
		t.Fatal("frequencyAndTiming is absent")
	}
	if got := int64(ft.CarrierFreq); got != 623333 {
		t.Fatalf("carrierFreq = %d, want configured 623333", got)
	}
	if got := int64(ft.SsbSubcarrierSpacing); got != 1 {
		t.Fatalf("ssbSubcarrierSpacing = %d, want configured enum 1", got)
	}
	mtc := ft.SsbMeasurementTimingConfiguration
	if mtc.PeriodicityAndOffset.Present != rrcgen.SSBMTCPeriodicityAndOffsetPresentSf20 ||
		mtc.PeriodicityAndOffset.Sf20 == nil || *mtc.PeriodicityAndOffset.Sf20 != 0 {
		t.Fatalf("periodicityAndOffset = %+v, want sf20 offset 0", mtc.PeriodicityAndOffset)
	}
	if mtc.Duration != 1 {
		t.Fatalf("duration enum = %d, want sf2 (enum 1)", mtc.Duration)
	}
}

func TestBuildServedCellsUsesExactConfiguredValues(t *testing.T) {
	mtc, err := BuildMeasurementTimingConfiguration(623333, 1, 2, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	mib := []byte{0x11, 0x22, 0x33}
	sib1 := []byte{0x44, 0x55, 0x66, 0x77}
	cells, err := BuildServedCells(ServedCellConfig{
		MCC: "001", MNC: "01", NRCellIdentity: 1473, PCI: 1, TAC: 1,
		DLNRARFCN: 623333, ULNRARFCN: 623333, NRBand: 78,
		SCS: 1, Duplex: 1, DLNRBs: 273, ULNRBs: 273,
		MeasurementTimingConfiguration: mtc, MIB: mib, SIB1: sib1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cells == nil || len(*cells) != 1 {
		t.Fatalf("served-cell list = %#v, want one cell", cells)
	}
	item := (*cells)[0].Value.GNBDUServedCellsItem
	if item == nil {
		t.Fatal("served-cell item is nil")
	}
	info := item.ServedCellInformation
	if got, want := []byte(info.NRCGI.PLMNIdentity), []byte{0x00, 0xf1, 0x10}; !bytes.Equal(got, want) {
		t.Fatalf("PLMNIdentity = %x, want %x", got, want)
	}
	wantNCI := bitStringFromConfiguredUint(1473, 36)
	if info.NRCGI.NRCellIdentity.BitLength != wantNCI.BitLength ||
		!bytes.Equal(info.NRCGI.NRCellIdentity.Bytes, wantNCI.Bytes) {
		t.Fatalf("NRCellIdentity = %x/%d, want %x/%d",
			info.NRCGI.NRCellIdentity.Bytes, info.NRCGI.NRCellIdentity.BitLength,
			wantNCI.Bytes, wantNCI.BitLength)
	}
	if info.NRPCI != 1 || info.FiveGSTAC == nil ||
		!bytes.Equal([]byte(*info.FiveGSTAC), []byte{0, 0, 1}) {
		t.Fatalf("PCI/TAC = %d/%x, want 1/000001", info.NRPCI, []byte(*info.FiveGSTAC))
	}
	if info.NRModeInfo.Present != f1apgen.NRModeInfoPresentTDD ||
		info.NRModeInfo.TDD == nil ||
		info.NRModeInfo.TDD.NRFreqInfo.NRARFCN != 623333 ||
		info.NRModeInfo.TDD.TransmissionBandwidth.NRNRB != f1apgen.NRNRB_Nrb273 {
		t.Fatalf("TDD frequency/bandwidth did not preserve config: %+v", info.NRModeInfo)
	}
	if item.GNBDUSystemInformation == nil ||
		!bytes.Equal([]byte(item.GNBDUSystemInformation.MIBMessage), mib) ||
		!bytes.Equal([]byte(item.GNBDUSystemInformation.SIB1Message), sib1) {
		t.Fatalf("system information did not preserve configured bytes: %+v", item.GNBDUSystemInformation)
	}
}

func TestBuildServedCellsRejectsMissingOrUnsupportedInputs(t *testing.T) {
	_, err := BuildServedCells(ServedCellConfig{
		MCC: "001", MNC: "01", PCI: 1, TAC: 1,
		DLNRARFCN: 623333, ULNRARFCN: 623333, NRBand: 78,
		SCS: 1, Duplex: 1, DLNRBs: 273, ULNRBs: 273,
		MIB: []byte{1}, SIB1: []byte{2},
	})
	if err == nil || !strings.Contains(err.Error(), "MeasurementTimingConfiguration") {
		t.Fatalf("missing timing error = %v", err)
	}
	_, err = nrNRBForRBCount(999)
	if err == nil || !strings.Contains(err.Error(), "local F1AP ASN.1") {
		t.Fatalf("unsupported RB error = %v", err)
	}
}

func TestF1SetupCarriesConfiguredEnhancedRRCVersion(t *testing.T) {
	mtc, err := BuildMeasurementTimingConfiguration(623333, 1, 2, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	cells, err := BuildServedCells(ServedCellConfig{
		MCC: "001", MNC: "01", NRCellIdentity: 1473, PCI: 1, TAC: 1,
		DLNRARFCN: 623333, ULNRARFCN: 623333, NRBand: 78,
		SCS: 1, Duplex: 1, DLNRBs: 273, ULNRBs: 273,
		MeasurementTimingConfiguration: mtc, MIB: []byte{1}, SIB1: []byte{2},
	})
	if err != nil {
		t.Fatal(err)
	}
	req := newF1SetupRequest(7, 1, "du", cells, []uint8{19, 3, 0})
	wire, err := req.MarshalAPER()
	if err != nil {
		t.Fatalf("encode F1 Setup Request: %v", err)
	}
	var decoded f1apgen.F1SetupRequest
	if err := decoded.UnmarshalAPER(wire); err != nil {
		t.Fatalf("decode F1 Setup Request: %v", err)
	}
	for _, ie := range decoded.ProtocolIEs {
		if int64(ie.Id) != int64(f1apgen.IdGNBDURRCVersion) {
			continue
		}
		version := ie.Value.RRCVersion
		if version == nil {
			t.Fatal("RRCVersion IE has nil value")
		}
		if version.LatestRRCVersion.BitLength != 3 ||
			!bytes.Equal(version.LatestRRCVersion.Bytes, []byte{0}) {
			t.Fatalf("legacy LatestRRCVersion = %x/%d, want unused zero/3",
				version.LatestRRCVersion.Bytes, version.LatestRRCVersion.BitLength)
		}
		if version.IEExtensions == nil || len(*version.IEExtensions) != 1 {
			t.Fatalf("RRCVersion extensions = %#v, want one enhanced version", version.IEExtensions)
		}
		ext := (*version.IEExtensions)[0].Value.LatestRRCVersionEnhanced
		if ext == nil || !bytes.Equal([]byte(*ext), []byte{19, 3, 0}) {
			t.Fatalf("enhanced RRC version = %#v, want [19 3 0]", ext)
		}
		return
	}
	t.Fatal("F1 Setup Request is missing mandatory GNBDURRCVersion IE")
}
