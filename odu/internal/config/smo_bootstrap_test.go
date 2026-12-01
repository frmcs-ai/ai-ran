// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
)

func TestApplyO1DatastoreMapsSingleCell(t *testing.T) {
	cfg, dev := validSMOBootstrapFixture(t)

	source, err := ApplyO1Datastore(cfg, dev)
	if err != nil {
		t.Fatalf("ApplyO1Datastore() error = %v", err)
	}
	if want := (SMOBootstrapSource{
		ManagedElementID: "o-du-1",
		GNBDUFunctionID:  "1",
		NRCellDUID:       "NRCellDU-1",
		InitialDLBWPID:   "initial-dl",
		InitialULBWPID:   "initial-ul",
	}); source != want {
		t.Fatalf("source = %+v, want %+v", source, want)
	}

	if cfg.Cell.PCI != 321 {
		t.Errorf("cell.pci = %d, want 321", cfg.Cell.PCI)
	}
	requireBootstrapPtrValue(t, "radio.pci", cfg.Radio.PCI, uint16(321))
	requireBootstrapPtrValue(t, "radio.arfcn_dl", cfg.Radio.ARFCNDL, uint32(640572))
	requireBootstrapPtrValue(t, "radio.arfcn_ul", cfg.Radio.ARFCNUL, uint32(640572))
	requireBootstrapPtrValue(t, "radio.dl_bandwidth_mhz", cfg.Radio.DLBandwidthMHz, uint16(100))
	requireBootstrapPtrValue(t, "radio.ul_bandwidth_mhz", cfg.Radio.ULBandwidthMHz, uint16(100))
	// The PHY grid and the SIB1 carrier offset are the initial BWP's.
	requireBootstrapPtrValue(t, "radio.dl_grid_size", cfg.Radio.DLGridSize, uint16(273))
	requireBootstrapPtrValue(t, "radio.ul_grid_size", cfg.Radio.ULGridSize, uint16(273))
	requireBootstrapPtrValue(t, "sib1.offset_to_carrier", cfg.SIB1.OffsetToCarrier, int64(0))
	// Vendor containers: every former startup section is filled from the tree.
	requireBootstrapPtrValue(t, "mmtCellRadio.channelRasterKhz", cfg.Radio.ChannelRasterKHz, uint16(30))
	requireBootstrapPtrValue(t, "mmtSchedulerPolicy.dlMaxLayers", cfg.Scheduler.DLMaxLayers, uint8(2))
	requireBootstrapPtrValue(t, "mmtSchedulerPolicy.maxUesPerSlotDl", cfg.Scheduler.MaxUEsPerSlotDL, uint8(3))
	requireBootstrapPtrValue(t, "mmtMib.coreset0Index", cfg.MIB.Coreset0Index, uint8(0))
	requireBootstrapPtrValue(t, "mmtSib1.t300", cfg.SIB1.T300, int64(5))
	requireBootstrapPtrValue(t, "mmtRrcDedicated.srPrb", cfg.RRCDedicated.SRPRB, int64(17))
	requireBootstrapPtrValue(t, "mmtDrbLogicalChannel.lcidOffset", cfg.Access.DRBLogicalChannel.LCIDOffset, uint8(3))
	if cfg.Cell.MaxUEs != 64 || cfg.Cell.DRBBudget != 16 || cfg.Cell.PRBCeiling != 273 {
		t.Errorf("mmtCellCapacity = %d/%d/%d, want 64/16/273", cfg.Cell.MaxUEs, cfg.Cell.DRBBudget, cfg.Cell.PRBCeiling)
	}
	if cfg.SliceAdmission.UnknownSlicePolicy != "reject" || len(cfg.SliceAdmission.SliceBudgets) != 0 {
		t.Errorf("mmtSliceAdmission = %q/%d budgets, want reject/0", cfg.SliceAdmission.UnknownSlicePolicy, len(cfg.SliceAdmission.SliceBudgets))
	}
	if cfg.SIB.OtherSI == nil || len(*cfg.SIB.OtherSI) != 3 || (*cfg.SIB.OtherSI)[2].PeriodicityRF != 512 {
		t.Errorf("mmtSiSchedule = %v, want the SIB2/SIB3/SIB4 schedule", cfg.SIB.OtherSI)
	}
	if cfg.SIB1.PDSCHTimeDomainAlloc == nil || len(*cfg.SIB1.PDSCHTimeDomainAlloc) != 3 || (*cfg.SIB1.PDSCHTimeDomainAlloc)[1].StartSymbolAndLength != 67 {
		t.Errorf("mmtSib1.pdschTimeDomainAllocations = %v, want the three ordered rows", cfg.SIB1.PDSCHTimeDomainAlloc)
	}
	if cfg.OtherSI.SIB4Carriers == nil || len(*cfg.OtherSI.SIB4Carriers) != 2 ||
		(*cfg.OtherSI.SIB4Carriers)[0].ARFCN != 620250 || (*cfg.OtherSI.SIB4Carriers)[1].ARFCN != 637536 ||
		len((*cfg.OtherSI.SIB4Carriers)[0].Neighbours) != 1 {
		t.Errorf("mmtOtherSi.sib4InterFreqCarriers = %v, want the two captured carriers with their neighbours", cfg.OtherSI.SIB4Carriers)
	}
	if cfg.OtherSI.SIB5Carriers == nil || len(*cfg.OtherSI.SIB5Carriers) != 3 || (*cfg.OtherSI.SIB5Carriers)[0].CarrierFreq != 38100 {
		t.Errorf("mmtOtherSi.sib5EutraCarriers = %v, want the three captured E-UTRA carriers", cfg.OtherSI.SIB5Carriers)
	}
	if cfg.OtherSI.SIB19EpochSFN != nil {
		t.Errorf("mmtOtherSi.sib19EpochSfn = %v, want absent", *cfg.OtherSI.SIB19EpochSFN)
	}

	// The checked-in BWP YANG permits 15/30/60/120 kHz, while NRCellDU
	// ssbSubCarrierSpacing permits 15/30/120/240 kHz. They are independent.
	requireBootstrapPtrValue(t, "radio.scs_common", cfg.Radio.SCSCommon, uint8(1))
	requireBootstrapPtrValue(t, "radio.ssb_scs_khz", cfg.Radio.SSBSCSKHz, uint16(30))
	requireBootstrapPtrValue(t, "radio.ssb_period", cfg.Radio.SSBPeriod, uint8(2))

	requireBootstrapPtrValue(t, "sib1.mcc", cfg.SIB1.MCC, "001")
	requireBootstrapPtrValue(t, "sib1.mnc", cfg.SIB1.MNC, "01")
	requireBootstrapPtrValue(t, "sib1.tac", cfg.SIB1.TAC, uint32(0x0001a2))
	// Local NRM text defines NCI as a 36-bit identity formed from the gNB
	// identifier and cellLocalId; gNBIdLength determines their bit boundary.
	wantNCI := uint64(0x34567)<<14 | uint64(0x123)
	requireBootstrapPtrValue(t, "sib1.cell_identity", cfg.SIB1.CellIdentity, wantNCI)
	requireBootstrapPtrValue(t, "sib1.subcarrier_spacing", cfg.SIB1.SubcarrierSpacing, int64(1))
	requireBootstrapPtrValue(t, "sib1.carrier_bandwidth", cfg.SIB1.CarrierBandwidth, int64(273))
	requireBootstrapPtrValue(t, "sib1.location_and_bandwidth", cfg.SIB1.LocationAndBandwidth, int64(1099))
	requireBootstrapPtrValue(t, "sib1.ssb_periodicity", cfg.SIB1.SSBPeriodicity, int64(2))

	if cfg.Management.Protocols.F1.GNBDUID != 42 || cfg.Management.Protocols.F1.GNBDUName != "du-alpha" {
		t.Errorf("F1 DU identity = %d/%q, want 42/%q", cfg.Management.Protocols.F1.GNBDUID, cfg.Management.Protocols.F1.GNBDUName, "du-alpha")
	}
	// NRCellDU.ssbFrequency is the cell-defining SSB NR-ARFCN; it must not
	// be substituted with arfcnDL when forming MeasurementTimingConfiguration.
	requireBootstrapPtrValue(t, "f1.measurement_timing_carrier_arfcn", cfg.Management.Protocols.F1.MeasurementTimingCarrierARFCN, uint32(637536))
	requireBootstrapPtrValue(t, "f1.measurement_timing_offset", cfg.Management.Protocols.F1.MeasurementTimingOffset, uint16(7))
	requireBootstrapPtrValue(t, "f1.measurement_timing_duration_subframes", cfg.Management.Protocols.F1.MeasurementTimingDurationSubframes, uint8(3))
	requireBootstrapPtrValue(t, "e2.gnb_id_bits", cfg.Management.Protocols.E2.GNBIDBits, uint8(22))
	if want := fmt.Sprintf("00101/%d/42", 0x34567); cfg.Management.Protocols.E2.GlobalE2NodeID != want {
		t.Errorf("e2.global_e2_node_id = %q, want %q", cfg.Management.Protocols.E2.GlobalE2NodeID, want)
	}

	// The local NRCellDU YANG defines ssbOffset in subframes as a measurement
	// window offset. It is not either frequency-domain offsetToPointA value.
	requireBootstrapPtrValue(t, "radio.ssb_offset_point_a", cfg.Radio.SSBOffsetPointA, uint16(0))
	requireBootstrapPtrValue(t, "sib1.offset_to_point_a", cfg.SIB1.OffsetToPointA, int64(0))
}

func TestApplyO1DatastoreRejectsOffRasterN78(t *testing.T) {
	cfg, dev := validSMOBootstrapFixture(t)
	// mmtCellRadio.channelRasterKhz=30 and mmtSib1.freqBandIndicatorNr=78 are
	// the package's; an ARFCN off the n78 30 kHz raster must be refused.
	bootstrapCell(dev).Attributes.ArfcnDL = bootstrapPtr(int32(623333))
	bootstrapCell(dev).Attributes.ArfcnUL = bootstrapPtr(int32(623333))
	if _, err := ApplyO1Datastore(cfg, dev); err == nil || !strings.Contains(err.Error(), "n78 30 kHz raster") {
		t.Fatalf("ApplyO1Datastore() error = %v, want an n78 raster rejection", err)
	}
}

func TestNRMIdentitiesBuilds36BitNCI(t *testing.T) {
	a := &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_Attributes{
		GNBId:       bootstrapPtr(int64(0xabcde)),
		GNBIdLength: bootstrapPtr(int32(28)),
		GNBDUId:     bootstrapPtr(int64(0x12345)),
	}
	cellLocalID := int32(0x5a)

	nci, gnbID, bits, duID, err := nrmIdentities(a, &cellLocalID)
	if err != nil {
		t.Fatalf("nrmIdentities() error = %v", err)
	}
	if want := uint64(0xabcde)<<8 | uint64(0x5a); nci != want {
		t.Errorf("NCI = %#x, want %#x", nci, want)
	}
	if gnbID != 0xabcde || bits != 28 || duID != 0x12345 {
		t.Errorf("identity parts = gNB %#x/%d bits, DU %#x", gnbID, bits, duID)
	}
}

func TestInitialBWPRIVUsesBothLocalSpecBranches(t *testing.T) {
	// Local TS 38.214 v19.4.0 clause 5.1.2.2.2 defines the two RIV
	// branches; local TS 38.331 v19.3.0 fixes N_BWP_size to 275 here.
	tests := []struct {
		name                       string
		startRB, numberOfRBs, want uint32
	}{
		{name: "short allocation", startRB: 10, numberOfRBs: 20, want: 275*19 + 10},
		{name: "long allocation", startRB: 5, numberOfRBs: 200, want: 275*76 + 269},
		{name: "full initial BWP", startRB: 0, numberOfRBs: 273, want: 1099},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := initialBWPRIV(tc.startRB, tc.numberOfRBs)
			if err != nil {
				t.Fatalf("initialBWPRIV(%d, %d) error = %v", tc.startRB, tc.numberOfRBs, err)
			}
			if got != tc.want {
				t.Errorf("initialBWPRIV(%d, %d) = %d, want %d", tc.startRB, tc.numberOfRBs, got, tc.want)
			}
		})
	}

	for _, tc := range []struct {
		startRB, numberOfRBs uint32
	}{
		{startRB: 0, numberOfRBs: 0},
		{startRB: 275, numberOfRBs: 1},
		{startRB: 274, numberOfRBs: 2},
		{startRB: 0, numberOfRBs: 276},
	} {
		if _, err := initialBWPRIV(tc.startRB, tc.numberOfRBs); err == nil {
			t.Errorf("initialBWPRIV(%d, %d) accepted an invalid 275-RB domain", tc.startRB, tc.numberOfRBs)
		}
	}
}

func TestApplyO1DatastoreRejectsInvalidOrAmbiguousTree(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*testing.T, *Config, *o1nrm.Device)
		want   string
	}{
		{
			name: "multiple cells",
			mutate: func(t *testing.T, _ *Config, dev *o1nrm.Device) {
				du := bootstrapDU(dev)
				if _, err := du.NewNRCellDU("cell-2"); err != nil {
					t.Fatal(err)
				}
			},
			want: "exactly one NRCellDU, found 2",
		},
		{
			name: "multiple initial downlink BWPs",
			mutate: func(t *testing.T, _ *Config, dev *o1nrm.Device) {
				mustAddBootstrapBWP(t, bootstrapDU(dev), "initial-dl-2", o1nrm.X3GppNrNrmBwp_BwpContext_DL)
			},
			want: "multiple INITIAL/DL BWPs",
		},
		{
			name: "missing initial uplink BWP",
			mutate: func(_ *testing.T, _ *Config, dev *o1nrm.Device) {
				bootstrapDU(dev).BWP["initial-ul"].Attributes.IsInitialBwp = o1nrm.X3GppNrNrmBwp_IsInitialBwp_OTHER
			},
			want: "exactly one INITIAL/DL and one INITIAL/UL BWP",
		},
		{
			name: "initial BWP mismatch",
			mutate: func(_ *testing.T, _ *Config, dev *o1nrm.Device) {
				bootstrapDU(dev).BWP["initial-ul"].Attributes.SubCarrierSpacing = bootstrapPtr(uint32(60))
			},
			want: "requires identical initial DL/UL BWP",
		},
		{
			name: "cell BWP references exclude selected uplink",
			mutate: func(_ *testing.T, _ *Config, dev *o1nrm.Device) {
				bootstrapCell(dev).Attributes.BWPRef = []string{"BWP=initial-dl", "BWP=other-ul"}
			},
			want: "bWPRef must reference selected initial DL",
		},
		{
			name: "missing required cell leaf",
			mutate: func(_ *testing.T, _ *Config, dev *o1nrm.Device) {
				bootstrapCell(dev).Attributes.NRPCI = nil
			},
			want: "NRPCI is required",
		},
		{
			name: "unset administrative state",
			mutate: func(_ *testing.T, _ *Config, dev *o1nrm.Device) {
				bootstrapCell(dev).Attributes.AdministrativeState = o1nrm.X3GppNrNrmNrcelldu_AdministrativeState_UNSET
			},
			want: "administrativeState",
		},
		{
			name: "extended cyclic prefix",
			mutate: func(_ *testing.T, _ *Config, dev *o1nrm.Device) {
				bootstrapDU(dev).BWP["initial-dl"].Attributes.CyclicPrefix = o1nrm.X3GppNrNrmBwp_CyclicPrefix_EXTENDED
			},
			want: "cyclicPrefix",
		},
		{
			name: "invalid measurement offset",
			mutate: func(_ *testing.T, _ *Config, dev *o1nrm.Device) {
				bootstrapCell(dev).Attributes.SsbOffset = bootstrapPtr(int32(20))
			},
			want: "must be smaller than SsbPeriodicity",
		},
		{
			name: "invalid SSB SCS",
			mutate: func(_ *testing.T, _ *Config, dev *o1nrm.Device) {
				bootstrapCell(dev).Attributes.SsbSubCarrierSpacing = bootstrapPtr(int32(60))
			},
			want: "not one of 15, 30, 120, or 240 kHz",
		},
		{
			name: "ambiguous PLMN",
			mutate: func(t *testing.T, _ *Config, dev *o1nrm.Device) {
				if _, err := bootstrapCell(dev).Attributes.AppendNewPLMNInfoList("999", "99", "112233", 1); err != nil {
					t.Fatal(err)
				}
			},
			want: "cannot select between PLMNs",
		},
		{
			name: "gNB ID exceeds configured width",
			mutate: func(_ *testing.T, _ *Config, dev *o1nrm.Device) {
				bootstrapDU(dev).Attributes.GNBId = bootstrapPtr(int64(1 << 22))
			},
			want: "does not fit GNBIdLength=22",
		},
		{
			name: "cell local ID exceeds remaining NCI width",
			mutate: func(_ *testing.T, _ *Config, dev *o1nrm.Device) {
				bootstrapCell(dev).Attributes.CellLocalId = bootstrapPtr(int32(1 << 14))
			},
			want: "does not fit the 14 NCI cell bits",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, dev := validSMOBootstrapFixture(t)
			tc.mutate(t, cfg, dev)
			_, err := ApplyO1Datastore(cfg, dev)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ApplyO1Datastore() error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestApplyO1DatastoreRejectsMissingTree(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  *Config
		dev  *o1nrm.Device
		want string
	}{
		{name: "nil config", dev: &o1nrm.Device{}, want: "nil runtime configuration"},
		{name: "nil datastore", cfg: &Config{}, want: "nil O1 running datastore"},
		{name: "empty datastore", cfg: &Config{}, dev: &o1nrm.Device{}, want: "exactly one NRCellDU, found 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ApplyO1Datastore(tc.cfg, tc.dev)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ApplyO1Datastore() error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

// validSMOBootstrapFixture is the shipped O-DU package datastore (its
// vendor containers and BWPs) with the 3GPP identities of the cell and
// function replaced by the values the tests check.
func validSMOBootstrapFixture(t *testing.T) (*Config, *o1nrm.Device) {
	t.Helper()
	dev, err := LoadO1Datastore(filepath.Join("..", "..", "..", "deployments", "oai-pnf",
		"nf-deployment-packages", "aws-oai-rfsim-2x2", "o-du-1", "o1-datastore.json"))
	if err != nil {
		t.Fatal(err)
	}
	du := bootstrapDU(dev)
	du.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_Attributes{
		GNBId:       bootstrapPtr(int64(0x34567)),
		GNBIdLength: bootstrapPtr(int32(22)),
		GNBDUId:     bootstrapPtr(int64(42)),
		GNBDUName:   bootstrapPtr("du-alpha"),
	}
	cell := bootstrapCell(dev)
	a := cell.Attributes
	a.CellLocalId = bootstrapPtr(int32(0x123))
	a.NRPCI = bootstrapPtr(int32(321))
	a.NRTAC = bootstrapPtr("0001A2")
	a.SsbDuration = bootstrapPtr(int32(3))
	a.SsbOffset = bootstrapPtr(int32(7))
	a.SsbPeriodicity = bootstrapPtr(int32(20))
	a.PLMNInfoList = nil
	if _, err := a.AppendNewPLMNInfoList("001", "01", "010203", 1); err != nil {
		t.Fatal(err)
	}
	return &Config{}, dev
}

func mustAddBootstrapBWP(t *testing.T, du *nrmDU, id string, context o1nrm.E_X3GppNrNrmBwp_BwpContext) *nrmBWP {
	t.Helper()
	bwp, err := du.NewBWP(id)
	if err != nil {
		t.Fatal(err)
	}
	bwp.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_BWP_Attributes{
		BwpContext:        context,
		CyclicPrefix:      o1nrm.X3GppNrNrmBwp_CyclicPrefix_NORMAL,
		IsInitialBwp:      o1nrm.X3GppNrNrmBwp_IsInitialBwp_INITIAL,
		NumberOfRBs:       bootstrapPtr(uint32(273)),
		StartRB:           bootstrapPtr(uint32(0)),
		SubCarrierSpacing: bootstrapPtr(uint32(30)),
	}
	return bwp
}

func bootstrapDU(dev *o1nrm.Device) *nrmDU {
	return dev.ManagedElement["o-du-1"].GNBDUFunction["1"]
}

func bootstrapCell(dev *o1nrm.Device) *nrmCell {
	return bootstrapDU(dev).NRCellDU["NRCellDU-1"]
}

func bootstrapPtr[T any](v T) *T {
	return &v
}

func requireBootstrapPtrValue[T comparable](t *testing.T, field string, got *T, want T) {
	t.Helper()
	if got == nil {
		t.Errorf("%s is nil, want %v", field, want)
		return
	}
	if *got != want {
		t.Errorf("%s = %v, want %v", field, *got, want)
	}
}
