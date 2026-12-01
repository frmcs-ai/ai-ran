// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	slicelib "github.com/mmt/mmt-studio-gnb/libs/slice"
	"github.com/mmt/mmt-studio-gnb/smo/internal/radiocatalog"
)

// cellEditValues is the form payload from /gnb/{id}/cells/{target}/{cellid}/edit.
// Each field is the raw form string; empty means "operator left it
// blank" → skip from the patch so we don't overwrite a value with "".
type cellEditValues struct {
	UserLabel            string
	UserLabelSet         bool   // permits an explicit empty label
	AdminState           string // LOCKED | UNLOCKED (BasicAdministrativeState)
	NRPCI                string // 0..1007
	NRTAC                string
	ArfcnDL              string
	ArfcnUL              string
	BSChannelBwDL        string
	BSChannelBwUL        string
	SsbFrequency         string
	SsbSubCarrierSpacing string
}

// buildCellEditPatch compiles the form values into a minimal IETF-JSON
// patch addressed at exactly one NRCellDU/NRCellCU. The returned JSON
// is what gets handed to intent.Store.Put — the existing reconciler
// pushes it to the NE via <edit-config default-operation=replace>.
//
// Path skeleton:
//
//	ManagedElement[meID].GNB?Function[funcID].NRCell?[cellID].attributes
//
// Only fields the operator changed land in the payload; the empty
// ones are dropped so the merge/replace semantics on the NE side
// don't clobber unrelated attributes.
func buildCellEditPatch(
	meID, function, funcID, cellID string,
	currentDLARFCN string,
	catalog radiocatalog.Catalog,
	vals cellEditValues,
) (string, error) {
	if meID == "" || function == "" || funcID == "" || cellID == "" {
		return "", fmt.Errorf("cell-edit patch: missing meID/function/funcID/cellID")
	}
	funcModule, ok := gnbFunctionModule[function]
	if !ok {
		return "", fmt.Errorf("cell-edit patch: unsupported function %q", function)
	}
	cellListTag, cellModule, ok := cellListForFunction(function)
	if !ok {
		return "", fmt.Errorf("cell-edit patch: no cell list for %q", function)
	}

	attrs := map[string]any{}
	if vals.UserLabelSet {
		attrs["userLabel"] = vals.UserLabel
	}
	if vals.AdminState != "" {
		// _3gpp-common-managed-function.yang uses BasicAdministrativeState,
		// whose checked-in enum contains exactly LOCKED and UNLOCKED.
		if vals.AdminState != "LOCKED" && vals.AdminState != "UNLOCKED" {
			return "", fmt.Errorf("administrativeState must be LOCKED or UNLOCKED (BasicAdministrativeState YANG)")
		}
		attrs["administrativeState"] = vals.AdminState
	}
	if function != "GNBDUFunction" && hasDURadioEdit(vals) {
		// _3gpp-nr-nrm-nrcellcu.yang contains cellLocalId, pLMNInfoList and
		// common ManagedFunctionGrp fields, but none of the NRCellDU radio
		// leaves below. Reject rather than writing an invalid CU subtree.
		return "", fmt.Errorf("radio fields are writable only on GNBDUFunction/NRCellDU")
	}
	if vals.NRPCI != "" {
		v, err := strconv.Atoi(vals.NRPCI)
		if err != nil || v < 0 || v > 1007 {
			// Workspace-local _3gpp-nr-nrm-nrcelldu.yang declares nRPCI
			// mandatory with int32 range 0..1007. Do not cite a different
			// radio specification for the management-schema constraint.
			return "", fmt.Errorf("nRPCI must be an integer 0..1007 (NRCellDU YANG)")
		}
		attrs["nRPCI"] = v
	}
	if vals.NRTAC != "" {
		attrs["nRTAC"] = vals.NRTAC
	}
	if vals.ArfcnDL != "" {
		v, err := strconv.Atoi(vals.ArfcnDL)
		if err != nil {
			return "", fmt.Errorf("arfcnDL must be an integer")
		}
		if err := radiocatalog.ValidateGlobalARFCN(int64(v)); err != nil {
			return "", fmt.Errorf("arfcnDL: %w", err)
		}
		attrs["arfcnDL"] = v
	}
	if vals.ArfcnUL != "" {
		v, err := strconv.Atoi(vals.ArfcnUL)
		if err != nil {
			return "", fmt.Errorf("arfcnUL must be an integer")
		}
		if err := radiocatalog.ValidateGlobalARFCN(int64(v)); err != nil {
			return "", fmt.Errorf("arfcnUL: %w", err)
		}
		attrs["arfcnUL"] = v
	}

	var selectedBand radiocatalog.Band
	var frequencyRange string
	var rangePolicy radiocatalog.Range
	if vals.ArfcnDL != "" || vals.ArfcnUL != "" || vals.BSChannelBwDL != "" || vals.BSChannelBwUL != "" || vals.SsbSubCarrierSpacing != "" {
		var err error
		selectedBand, rangePolicy, err = configuredRadioRange(catalog, vals.ArfcnDL, currentDLARFCN)
		if err != nil {
			return "", err
		}
		frequencyRange = selectedBand.FrequencyRange
	}
	if vals.ArfcnUL != "" && strings.EqualFold(strings.TrimSpace(selectedBand.Duplex), "TDD") {
		ulARFCN, _ := strconv.ParseInt(vals.ArfcnUL, 10, 64) // syntax/range checked above
		rawDL := strings.TrimSpace(vals.ArfcnDL)
		if rawDL == "" {
			rawDL = strings.TrimSpace(currentDLARFCN)
		}
		dlARFCN, _ := parseDLARFCN(rawDL)
		if ulARFCN != dlARFCN {
			return "", fmt.Errorf("TDD band %s requires equal arfcnDL and arfcnUL; got %d/%d", selectedBand.Name, dlARFCN, ulARFCN)
		}
		ulBand, err := catalog.ResolveDLARFCN(ulARFCN)
		if err != nil {
			return "", fmt.Errorf("arfcnUL %d: %w", ulARFCN, err)
		}
		if !strings.EqualFold(ulBand.Name, selectedBand.Name) {
			return "", fmt.Errorf("arfcnUL %d resolves to %s, not selected TDD band %s", ulARFCN, ulBand.Name, selectedBand.Name)
		}
	}
	if vals.BSChannelBwDL != "" {
		v, err := strconv.Atoi(vals.BSChannelBwDL)
		if err != nil || !radiocatalog.Contains(rangePolicy.ChannelBandwidthsMHz, v) {
			return "", fmt.Errorf("bSChannelBwDL must be one of dashboard.radio_catalog.%s.channel_bandwidths_mhz: %v MHz",
				strings.ToLower(frequencyRange), rangePolicy.ChannelBandwidthsMHz)
		}
		attrs["bSChannelBwDL"] = v
	}
	if vals.BSChannelBwUL != "" {
		v, err := strconv.Atoi(vals.BSChannelBwUL)
		if err != nil || !radiocatalog.Contains(rangePolicy.ChannelBandwidthsMHz, v) {
			return "", fmt.Errorf("bSChannelBwUL must be one of dashboard.radio_catalog.%s.channel_bandwidths_mhz: %v MHz",
				strings.ToLower(frequencyRange), rangePolicy.ChannelBandwidthsMHz)
		}
		attrs["bSChannelBwUL"] = v
	}
	if vals.SsbFrequency != "" {
		v, err := strconv.Atoi(vals.SsbFrequency)
		if err != nil {
			return "", fmt.Errorf("ssbFrequency must be an integer")
		}
		if err := radiocatalog.ValidateGlobalARFCN(int64(v)); err != nil {
			return "", fmt.Errorf("ssbFrequency: %w", err)
		}
		attrs["ssbFrequency"] = v
	}
	if vals.SsbSubCarrierSpacing != "" {
		v, err := strconv.Atoi(vals.SsbSubCarrierSpacing)
		if err != nil || !radiocatalog.Contains(rangePolicy.SSBSubcarrierSpacingsKHz, v) {
			return "", fmt.Errorf("ssbSubCarrierSpacing must be one of dashboard.radio_catalog.%s.ssb_subcarrier_spacings_khz: %v",
				strings.ToLower(frequencyRange), rangePolicy.SSBSubcarrierSpacingsKHz)
		}
		attrs["ssbSubCarrierSpacing"] = v
	}
	if len(attrs) == 0 {
		return "", fmt.Errorf("no fields changed; submit at least one value")
	}

	cell := map[string]any{
		"id":                       cellID,
		cellModule + ":attributes": attrs,
	}
	fn := map[string]any{
		"id":                           funcID,
		cellModule + ":" + cellListTag: []any{cell},
	}
	me := map[string]any{
		"id":                        meID,
		funcModule + ":" + function: []any{fn},
	}
	root := map[string]any{
		"_3gpp-common-managed-element:ManagedElement": []any{me},
	}
	b, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func hasDURadioEdit(vals cellEditValues) bool {
	return vals.NRPCI != "" || vals.NRTAC != "" || vals.ArfcnDL != "" || vals.ArfcnUL != "" ||
		vals.BSChannelBwDL != "" || vals.BSChannelBwUL != "" || vals.SsbFrequency != "" ||
		vals.SsbSubCarrierSpacing != ""
}

func configuredRadioRange(
	catalog radiocatalog.Catalog,
	submittedDLARFCN, currentDLARFCN string,
) (radiocatalog.Band, radiocatalog.Range, error) {
	raw := strings.TrimSpace(submittedDLARFCN)
	if raw == "" {
		raw = strings.TrimSpace(currentDLARFCN)
	}
	arfcn, ok := parseDLARFCN(raw)
	if !ok {
		return radiocatalog.Band{}, radiocatalog.Range{}, fmt.Errorf(
			"radio edit requires a non-negative current or submitted arfcnDL",
		)
	}
	band, err := catalog.ResolveDLARFCN(arfcn)
	if err != nil {
		return radiocatalog.Band{}, radiocatalog.Range{}, err
	}
	rangePolicy, ok := catalog.Range(band.FrequencyRange)
	if !ok {
		return radiocatalog.Band{}, radiocatalog.Range{}, fmt.Errorf("band %q references unknown frequency range %q", band.Name, band.FrequencyRange)
	}
	return band, rangePolicy, nil
}

// slicePLMN is the dashboard's projection of one pLMNInfoList entry.
type slicePLMN struct {
	MCC, MNC, SST, SD string
}

// buildCellSliceListPatch emits an Add-flow patch that replaces the cell's
// pLMNInfoList wholesale. The caller supplies the complete new list; the NE
// applies it under default-operation=replace. Remove uses an explicit
// nc:operation="delete" on one list key instead.
//
// Validation is taken from the workspace-local
// _3gpp-common-yang-types.yang and _3gpp-5g-common-yang-types.yang:
//   - Mcc pattern is exactly three decimal digits;
//   - Mnc pattern is two or three decimal digits;
//   - local TS 23.501 v19.8.0 Table 5.15.2.2-1 defines standardized SST
//     values 1..7; TS 23.003 v19.7.0 clause 28.4.2 reserves 128..255 for
//     operator-specific SSTs and FFFFFF to encode absence of SD;
//   - a present SD is three octets. 000000 is valid; FFFFFF must be omitted.
func buildCellSliceListPatch(
	meID, function, funcID, cellID string,
	plmns []slicePLMN,
) (string, error) {
	if meID == "" || function == "" || funcID == "" || cellID == "" {
		return "", fmt.Errorf("slice patch: missing meID/function/funcID/cellID")
	}
	if len(plmns) == 0 {
		// Both checked-in NRCellCU and NRCellDU YANG modules set
		// pLMNInfoList min-elements 1.
		return "", fmt.Errorf("slice patch: pLMNInfoList requires at least one entry")
	}
	funcModule, ok := gnbFunctionModule[function]
	if !ok {
		return "", fmt.Errorf("slice patch: unsupported function %q", function)
	}
	cellListTag, cellModule, ok := cellListForFunction(function)
	if !ok {
		return "", fmt.Errorf("slice patch: no cell list for %q", function)
	}

	encoded := make([]any, 0, len(plmns))
	for _, p := range plmns {
		if !looksLikeDigits(p.MCC, 3, 3) {
			return "", fmt.Errorf("MCC must be exactly 3 decimal digits, got %q", p.MCC)
		}
		if !looksLikeDigits(p.MNC, 2, 3) {
			return "", fmt.Errorf("MNC must be 2..3 decimal digits, got %q", p.MNC)
		}
		sst, err := strconv.Atoi(p.SST)
		if err != nil || sst < 0 || sst > 255 {
			return "", fmt.Errorf("S-NSSAI sst must be an integer in its one-octet encoding, got %q", p.SST)
		}
		key := slicelib.Key{SST: uint8(sst)}
		if p.SD != "" {
			if !looksLikeHexColon(p.SD) {
				return "", fmt.Errorf("S-NSSAI sd must be omitted or HH:HH:HH hex, got %q", p.SD)
			}
			hexSD := strings.ReplaceAll(p.SD, ":", "")
			parsedSD, parseErr := strconv.ParseUint(hexSD, 16, 24)
			if parseErr != nil {
				return "", fmt.Errorf("S-NSSAI sd must be omitted or HH:HH:HH hex, got %q", p.SD)
			}
			key.SD, key.SDPresent = uint32(parsedSD), true
		}
		if err := key.Validate(); err != nil {
			return "", err
		}
		entry := map[string]any{
			"mcc": p.MCC,
			"mnc": p.MNC,
			"sst": sst,
		}
		if key.SDPresent {
			entry["sd"] = strings.ToUpper(p.SD)
		}
		encoded = append(encoded, entry)
	}

	attrs := map[string]any{
		"pLMNInfoList": encoded,
	}
	cell := map[string]any{
		"id":                       cellID,
		cellModule + ":attributes": attrs,
	}
	fn := map[string]any{
		"id":                           funcID,
		cellModule + ":" + cellListTag: []any{cell},
	}
	me := map[string]any{
		"id":                        meID,
		funcModule + ":" + function: []any{fn},
	}
	root := map[string]any{
		"_3gpp-common-managed-element:ManagedElement": []any{me},
	}
	b, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// looksLikeDigits reports whether s is between min and max decimal
// digits (inclusive) and contains no other characters.
func looksLikeDigits(s string, min, max int) bool {
	if len(s) < min || len(s) > max {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// looksLikeHexColon checks the workspace-local SNssai.sd
// yang:hex-string length-8 representation (six hex digits and two colons).
func looksLikeHexColon(s string) bool {
	if len(s) != 8 {
		return false
	}
	for i, c := range s {
		switch i {
		case 2, 5:
			if c != ':' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

// gnbFunctionModule maps the function tag to the YANG module name
// the IETF-JSON form requires as the namespace prefix.
var gnbFunctionModule = map[string]string{
	"GNBDUFunction":   "_3gpp-nr-nrm-gnbdufunction",
	"GNBCUCPFunction": "_3gpp-nr-nrm-gnbcucpfunction",
	"GNBCUUPFunction": "_3gpp-nr-nrm-gnbcuupfunction",
}

// cellListForFunction returns (cellListTag, cellModule, ok) for the
// NRCellDU / NRCellCU child list owned by `function`.
func cellListForFunction(function string) (string, string, bool) {
	switch function {
	case "GNBDUFunction":
		return "NRCellDU", "_3gpp-nr-nrm-nrcelldu", true
	case "GNBCUCPFunction":
		return "NRCellCU", "_3gpp-nr-nrm-nrcellcu", true
	}
	return "", "", false
}
