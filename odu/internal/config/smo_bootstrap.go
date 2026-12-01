// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"fmt"
	"strconv"
	"strings"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
	"github.com/mmt/mmt-studio-gnb/internal/o1scope"
)

const (
	nrCellIdentityBits = 36
	maxInitialBWPRBs   = 275
)

type nrmDU = o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction
type nrmCell = o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU
type nrmBWP = o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_BWP

// SMOBootstrapSource identifies the exact O1 objects selected for the
// single-cell runtime. IDs are returned for an auditable startup log.
type SMOBootstrapSource struct {
	ManagedElementID string
	GNBDUFunctionID  string
	NRCellDUID       string
	InitialDLBWPID   string
	InitialULBWPID   string
}

// ApplyO1Datastore builds the O1-managed part of cfg from the persisted
// O1 running datastore: the 3GPP attributes of the single GNBDUFunction,
// NRCellDU and its initial BWPs, the vendor augmentation containers
// (o1scope.go) and the RRMPolicyRatio slice budgets. It is deliberately
// strict: this runtime serves one cell, so an empty, incomplete, or
// ambiguous NRM tree is rejected before PHY, SIB, F1, or E2 state is
// constructed. The startup document contributes nothing to the cell.
func ApplyO1Datastore(cfg *Config, dev *o1nrm.Device) (SMOBootstrapSource, error) {
	var zero SMOBootstrapSource
	if cfg == nil {
		return zero, fmt.Errorf("SMO bootstrap: nil runtime configuration")
	}
	du, cell, source, err := oneNRCellDU(dev)
	if err != nil {
		return zero, err
	}
	if du.Attributes == nil {
		return zero, fmt.Errorf("SMO bootstrap: GNBDUFunction %q has no attributes", source.GNBDUFunctionID)
	}
	if cell.Attributes == nil {
		return zero, fmt.Errorf("SMO bootstrap: NRCellDU %q has no attributes", source.NRCellDUID)
	}
	if err := o1scope.MapSections(O1Module(), cfg, map[o1scope.Anchor]any{
		AnchorGNBDUFunction: du, AnchorNRCellDU: cell,
	}); err != nil {
		return zero, fmt.Errorf("O1 vendor augmentations: %w", err)
	}
	if err := applySliceBudgets(cfg, cell); err != nil {
		return zero, fmt.Errorf("NRCellDU %q RRMPolicyRatio: %w", source.NRCellDUID, err)
	}

	dlBWP, ulBWP, dlID, ulID, err := initialTDDCellBWPs(du, cell)
	if err != nil {
		return zero, fmt.Errorf("SMO bootstrap: GNBDUFunction %q: %w", source.GNBDUFunctionID, err)
	}
	source.InitialDLBWPID, source.InitialULBWPID = dlID, ulID
	dl := dlBWP.Attributes
	ul := ulBWP.Attributes
	if dl.StartRB == nil || dl.NumberOfRBs == nil || dl.SubCarrierSpacing == nil {
		return zero, fmt.Errorf("SMO bootstrap: initial DL BWP %q requires startRB, numberOfRBs, and subCarrierSpacing", dlID)
	}
	if ul.StartRB == nil || ul.NumberOfRBs == nil || ul.SubCarrierSpacing == nil {
		return zero, fmt.Errorf("SMO bootstrap: initial UL BWP %q requires startRB, numberOfRBs, and subCarrierSpacing", ulID)
	}
	if *dl.StartRB != *ul.StartRB || *dl.NumberOfRBs != *ul.NumberOfRBs ||
		*dl.SubCarrierSpacing != *ul.SubCarrierSpacing {
		return zero, fmt.Errorf("SMO bootstrap: the current TDD SIB/PHY model requires identical initial DL/UL BWP startRB, numberOfRBs, and subCarrierSpacing")
	}
	if dl.CyclicPrefix != o1nrm.X3GppNrNrmBwp_CyclicPrefix_NORMAL ||
		ul.CyclicPrefix != o1nrm.X3GppNrNrmBwp_CyclicPrefix_NORMAL {
		return zero, fmt.Errorf("SMO bootstrap: the current SIB/PHY path supports only NORMAL cyclicPrefix on the initial DL/UL BWPs")
	}
	// The full-grid implementation carries one grid: the SCF N_RB of the
	// PHY is the numberOfRBs of the initial BWP, and the SIB1
	// SCS-SpecificCarrier offsetToCarrier is its startRB (TS 28.541 BWP).
	if *dl.NumberOfRBs == 0 || *dl.NumberOfRBs > maxInitialBWPRBs {
		return zero, fmt.Errorf("SMO bootstrap: initial BWP %q numberOfRBs=%d is outside 1..%d", dlID, *dl.NumberOfRBs, maxInitialBWPRBs)
	}
	gridDL, gridUL := uint16(*dl.NumberOfRBs), uint16(*ul.NumberOfRBs)
	offsetToCarrier := int64(*dl.StartRB)
	cfg.Radio.DLGridSize, cfg.Radio.ULGridSize = &gridDL, &gridUL
	cfg.SIB1.OffsetToCarrier = &offsetToCarrier
	if err := applySliceRBAlloc(cfg, cell, offsetToCarrier, gridDL, gridUL); err != nil {
		return zero, fmt.Errorf("NRCellDU %q RRMPolicyRBAlloc: %w", source.NRCellDUID, err)
	}

	a := cell.Attributes
	// The checked-in _3gpp-nr-nrm-nrcelldu.yang defines a default of
	// LOCKED, but generated enum zero means the persisted datastore did not
	// materialize that default. Reject UNSET instead of silently unlocking.
	switch a.AdministrativeState {
	case o1nrm.X3GppNrNrmNrcelldu_AdministrativeState_LOCKED,
		o1nrm.X3GppNrNrmNrcelldu_AdministrativeState_UNLOCKED,
		o1nrm.X3GppNrNrmNrcelldu_AdministrativeState_SHUTTINGDOWN:
	default:
		return zero, fmt.Errorf("SMO bootstrap: NRCellDU %q administrativeState must be explicitly LOCKED, UNLOCKED, or SHUTTINGDOWN", source.NRCellDUID)
	}
	pci, err := requiredI32("NRPCI", a.NRPCI, 0, 1007)
	if err != nil {
		return zero, err
	}
	arfcnDL, err := requiredI32("ArfcnDL", a.ArfcnDL, 0, 3279165)
	if err != nil {
		return zero, err
	}
	arfcnUL, err := requiredI32("ArfcnUL", a.ArfcnUL, 0, 3279165)
	if err != nil {
		return zero, err
	}
	ssbFrequency, err := requiredI32("SsbFrequency", a.SsbFrequency, 0, 3279165)
	if err != nil {
		return zero, err
	}
	bwDL, err := requiredI32("BSChannelBwDL", a.BSChannelBwDL, 1, 65535)
	if err != nil {
		return zero, err
	}
	bwUL, err := requiredI32("BSChannelBwUL", a.BSChannelBwUL, 1, 65535)
	if err != nil {
		return zero, err
	}
	periodMS, err := requiredI32("SsbPeriodicity", a.SsbPeriodicity, 5, 160)
	if err != nil {
		return zero, err
	}
	periodEnum, err := ssbPeriodEnum(periodMS)
	if err != nil {
		return zero, err
	}
	ssbSCS, err := requiredI32("SsbSubCarrierSpacing", a.SsbSubCarrierSpacing, 15, 240)
	if err != nil {
		return zero, err
	}
	if !validSSBSCS(ssbSCS) {
		return zero, fmt.Errorf("SMO bootstrap: SsbSubCarrierSpacing=%d is not one of 15, 30, 120, or 240 kHz", ssbSCS)
	}
	mtcOffset, err := requiredI32("SsbOffset", a.SsbOffset, 0, 159)
	if err != nil {
		return zero, err
	}
	if mtcOffset >= periodMS {
		return zero, fmt.Errorf("SMO bootstrap: SsbOffset=%d must be smaller than SsbPeriodicity=%d", mtcOffset, periodMS)
	}
	mtcDuration, err := requiredI32("SsbDuration", a.SsbDuration, 1, 5)
	if err != nil {
		return zero, err
	}

	commonSCS, err := commonSCSEnum(*dl.SubCarrierSpacing)
	if err != nil {
		return zero, fmt.Errorf("SMO bootstrap: initial BWP %q: %w", dlID, err)
	}
	riv, err := initialBWPRIV(*dl.StartRB, *dl.NumberOfRBs)
	if err != nil {
		return zero, fmt.Errorf("SMO bootstrap: initial BWP %q: %w", dlID, err)
	}
	mcc, mnc, err := onePLMN(a)
	if err != nil {
		return zero, err
	}
	tac, err := parseNRTAC(a.NRTAC)
	if err != nil {
		return zero, err
	}
	nci, gnbID, gnbIDBits, duID, err := nrmIdentities(du.Attributes, a.CellLocalId)
	if err != nil {
		return zero, err
	}

	pci16 := uint16(pci)
	arfcnDL32, arfcnUL32 := uint32(arfcnDL), uint32(arfcnUL)
	ssbFrequency32 := uint32(ssbFrequency)
	bwDL16, bwUL16 := uint16(bwDL), uint16(bwUL)
	ssbSCS16 := uint16(ssbSCS)
	mtcOffset16, mtcDuration8 := uint16(mtcOffset), uint8(mtcDuration)
	carrierRBs, locationAndBandwidth := int64(*cfg.Radio.DLGridSize), int64(riv)
	sibSCS, sibPeriod := int64(commonSCS), int64(periodEnum)
	gnbBits8 := uint8(gnbIDBits)

	cfg.Cell.PCI = int(pci)
	cfg.Radio.PCI = &pci16
	cfg.Radio.ARFCNDL, cfg.Radio.ARFCNUL = &arfcnDL32, &arfcnUL32
	cfg.Radio.DLBandwidthMHz, cfg.Radio.ULBandwidthMHz = &bwDL16, &bwUL16
	cfg.Radio.SCSCommon = &commonSCS
	cfg.Radio.SSBSCSKHz = &ssbSCS16
	cfg.Radio.SSBPeriod = &periodEnum

	cfg.SIB1.MCC, cfg.SIB1.MNC = &mcc, &mnc
	cfg.SIB1.TAC, cfg.SIB1.CellIdentity = &tac, &nci
	cfg.SIB1.SubcarrierSpacing = &sibSCS
	cfg.SIB1.CarrierBandwidth = &carrierRBs
	cfg.SIB1.LocationAndBandwidth = &locationAndBandwidth
	cfg.SIB1.SSBPeriodicity = &sibPeriod

	cfg.Management.Protocols.F1.GNBDUID = duID
	if du.Attributes.GNBDUName != nil {
		cfg.Management.Protocols.F1.GNBDUName = *du.Attributes.GNBDUName
	}
	cfg.Management.Protocols.F1.MeasurementTimingCarrierARFCN = &ssbFrequency32
	cfg.Management.Protocols.F1.MeasurementTimingOffset = &mtcOffset16
	cfg.Management.Protocols.F1.MeasurementTimingDurationSubframes = &mtcDuration8
	cfg.Management.Protocols.E2.GNBIDBits = &gnbBits8
	cfg.Management.Protocols.E2.GlobalE2NodeID = fmt.Sprintf("%s%s/%d/%d", mcc, mnc, gnbID, duID)

	if err := cfg.ValidateRFFrequencyConsistency(); err != nil {
		return zero, fmt.Errorf("SMO bootstrap RF consistency: %w", err)
	}
	return source, nil
}

func oneNRCellDU(dev *o1nrm.Device) (*nrmDU, *nrmCell, SMOBootstrapSource, error) {
	var source SMOBootstrapSource
	if dev == nil {
		return nil, nil, source, fmt.Errorf("SMO bootstrap: nil O1 running datastore")
	}
	var selectedDU *nrmDU
	var selectedCell *nrmCell
	count := 0
	for meID, me := range dev.ManagedElement {
		if me == nil {
			return nil, nil, source, fmt.Errorf("SMO bootstrap: ManagedElement %q is nil", meID)
		}
		for duID, du := range me.GNBDUFunction {
			if du == nil {
				return nil, nil, source, fmt.Errorf("SMO bootstrap: GNBDUFunction %q is nil", duID)
			}
			for cellID, cell := range du.NRCellDU {
				if cell == nil {
					return nil, nil, source, fmt.Errorf("SMO bootstrap: NRCellDU %q is nil", cellID)
				}
				count++
				selectedDU, selectedCell = du, cell
				source.ManagedElementID = meID
				source.GNBDUFunctionID = duID
				source.NRCellDUID = cellID
			}
		}
	}
	if count != 1 {
		return nil, nil, source, fmt.Errorf("SMO bootstrap: single-cell runtime requires exactly one NRCellDU, found %d", count)
	}
	return selectedDU, selectedCell, source, nil
}

func initialTDDCellBWPs(du *nrmDU, cell *nrmCell) (*nrmBWP, *nrmBWP, string, string, error) {
	var dl, ul *nrmBWP
	var dlID, ulID string
	for id, bwp := range du.BWP {
		if bwp == nil {
			return nil, nil, "", "", fmt.Errorf("BWP %q is nil", id)
		}
		a := bwp.Attributes
		if a == nil || a.IsInitialBwp != o1nrm.X3GppNrNrmBwp_IsInitialBwp_INITIAL {
			continue
		}
		switch a.BwpContext {
		case o1nrm.X3GppNrNrmBwp_BwpContext_DL:
			if dl != nil {
				return nil, nil, "", "", fmt.Errorf("multiple INITIAL/DL BWPs (%q and %q)", dlID, id)
			}
			dl, dlID = bwp, id
		case o1nrm.X3GppNrNrmBwp_BwpContext_UL:
			if ul != nil {
				return nil, nil, "", "", fmt.Errorf("multiple INITIAL/UL BWPs (%q and %q)", ulID, id)
			}
			ul, ulID = bwp, id
		}
	}
	if dl == nil || ul == nil {
		return nil, nil, "", "", fmt.Errorf("exactly one INITIAL/DL and one INITIAL/UL BWP are required")
	}
	if cell.Attributes != nil && len(cell.Attributes.BWPRef) != 0 {
		if !referencesBWP(cell.Attributes.BWPRef, dlID) || !referencesBWP(cell.Attributes.BWPRef, ulID) {
			return nil, nil, "", "", fmt.Errorf("NRCellDU bWPRef must reference selected initial DL %q and UL %q BWPs", dlID, ulID)
		}
	}
	return dl, ul, dlID, ulID, nil
}

func referencesBWP(refs []string, id string) bool {
	want := "BWP=" + id
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == id || ref == want || strings.HasSuffix(ref, ","+want) || strings.HasSuffix(ref, "/"+want) {
			return true
		}
	}
	return false
}

func onePLMN(a *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_NRCellDU_Attributes) (string, string, error) {
	if a.PLMNInfoList == nil || a.PLMNInfoList.Len() == 0 {
		return "", "", fmt.Errorf("SMO bootstrap: PLMNInfoList requires at least one entry")
	}
	var mcc, mnc string
	for _, item := range a.PLMNInfoList.Values() {
		if item == nil || item.Mcc == nil || item.Mnc == nil {
			return "", "", fmt.Errorf("SMO bootstrap: PLMNInfoList contains an incomplete entry")
		}
		cmcc, cmnc := strings.TrimSpace(*item.Mcc), strings.TrimSpace(*item.Mnc)
		if len(cmcc) != 3 || !decimalDigits(cmcc) || (len(cmnc) != 2 && len(cmnc) != 3) || !decimalDigits(cmnc) {
			return "", "", fmt.Errorf("SMO bootstrap: invalid PLMN MCC/MNC %q/%q", cmcc, cmnc)
		}
		if mcc == "" {
			mcc, mnc = cmcc, cmnc
		} else if mcc != cmcc || mnc != cmnc {
			return "", "", fmt.Errorf("SMO bootstrap: single-cell runtime cannot select between PLMNs %s/%s and %s/%s", mcc, mnc, cmcc, cmnc)
		}
	}
	return mcc, mnc, nil
}

func decimalDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func parseNRTAC(value *string) (uint32, error) {
	if value == nil {
		return 0, fmt.Errorf("SMO bootstrap: NRTAC is required")
	}
	s := strings.TrimSpace(*value)
	if len(s) < 1 || len(s) > 6 {
		return 0, fmt.Errorf("SMO bootstrap: NRTAC %q must contain 1..6 hexadecimal digits for the 24-bit TAC", s)
	}
	v, err := strconv.ParseUint(s, 16, 24)
	if err != nil {
		return 0, fmt.Errorf("SMO bootstrap: NRTAC %q is not a 24-bit hexadecimal value", s)
	}
	return uint32(v), nil
}

func nrmIdentities(a *o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_Attributes, cellLocalID *int32) (uint64, uint64, int32, uint64, error) {
	if a.GNBId == nil || a.GNBIdLength == nil || a.GNBDUId == nil || cellLocalID == nil {
		return 0, 0, 0, 0, fmt.Errorf("SMO bootstrap: GNBId, GNBIdLength, GNBDUId, and CellLocalId are required")
	}
	bits := *a.GNBIdLength
	if bits < 22 || bits > 32 {
		return 0, 0, 0, 0, fmt.Errorf("SMO bootstrap: GNBIdLength=%d is outside 22..32", bits)
	}
	if *a.GNBId < 0 || uint64(*a.GNBId) >= uint64(1)<<uint(bits) {
		return 0, 0, 0, 0, fmt.Errorf("SMO bootstrap: GNBId=%d does not fit GNBIdLength=%d", *a.GNBId, bits)
	}
	cellBits := nrCellIdentityBits - bits
	if *cellLocalID < 0 || uint64(*cellLocalID) >= uint64(1)<<uint(cellBits) {
		return 0, 0, 0, 0, fmt.Errorf("SMO bootstrap: CellLocalId=%d does not fit the %d NCI cell bits left by GNBIdLength=%d", *cellLocalID, cellBits, bits)
	}
	if *a.GNBDUId < 0 || uint64(*a.GNBDUId) >= uint64(1)<<36 {
		return 0, 0, 0, 0, fmt.Errorf("SMO bootstrap: GNBDUId=%d is outside the 36-bit range", *a.GNBDUId)
	}
	gnbID, duID := uint64(*a.GNBId), uint64(*a.GNBDUId)
	nci := gnbID<<uint(cellBits) | uint64(*cellLocalID)
	return nci, gnbID, bits, duID, nil
}

func requiredI32(name string, value *int32, min, max int64) (int64, error) {
	if value == nil {
		return 0, fmt.Errorf("SMO bootstrap: %s is required", name)
	}
	v := int64(*value)
	if v < min || v > max {
		return 0, fmt.Errorf("SMO bootstrap: %s=%d is outside %d..%d", name, v, min, max)
	}
	return v, nil
}

func ssbPeriodEnum(ms int64) (uint8, error) {
	for i, value := range [...]int64{5, 10, 20, 40, 80, 160} {
		if ms == value {
			return uint8(i), nil
		}
	}
	return 0, fmt.Errorf("SMO bootstrap: SsbPeriodicity=%d is not one of 5, 10, 20, 40, 80, or 160 ms", ms)
}

func validSSBSCS(kHz int64) bool {
	return kHz == 15 || kHz == 30 || kHz == 120 || kHz == 240
}

func commonSCSEnum(kHz uint32) (uint8, error) {
	switch kHz {
	case 15:
		return 0, nil
	case 30:
		return 1, nil
	case 60:
		return 2, nil
	case 120:
		return 3, nil
	default:
		return 0, fmt.Errorf("BWP.SubCarrierSpacing=%d is not one of 15, 30, 60, or 120 kHz", kHz)
	}
}

// initialBWPRIV implements the two RIV branches in checked-in TS 38.214
// v19.4.0 clause 5.1.2.2.2. Checked-in TS 38.331 v19.3.0 says the BWP
// locationAndBandwidth field uses N_BWP_size=275 for this interpretation.
func initialBWPRIV(startRB, numberOfRBs uint32) (uint32, error) {
	const n = uint32(maxInitialBWPRBs)
	if numberOfRBs == 0 || numberOfRBs > n || startRB >= n || startRB+numberOfRBs > n {
		return 0, fmt.Errorf("startRB=%d and numberOfRBs=%d do not fit the 275-RB initial-BWP domain", startRB, numberOfRBs)
	}
	if numberOfRBs-1 <= n/2 {
		return n*(numberOfRBs-1) + startRB, nil
	}
	return n*(n-numberOfRBs+1) + (n - 1 - startRB), nil
}
