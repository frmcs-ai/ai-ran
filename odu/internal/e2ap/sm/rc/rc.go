// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package rc implements the E2 RAN Control Service Model
// (E2SM-RC-R004 v09) as a ControlHandler that the E2AP Manager
// registers against a RAN-function ID.
//
// Supported control surfaces on an O-DU:
//
//   - Style 1 (Radio Bearer Control)   action 1 DRB QoS Configuration
//     (8.4.2.1) → SetDRBFiveQI
//   - Style 2 (Radio Resource Allocation Control)
//     action 6 Slice-level PRB quota (8.4.3.6) → SetSlicePRBQuota
//   - Style 3 (Connected Mode Mobility Control)
//     action 1 → PrepareHandover
//
// Control Header Format 1 is used (the spec's default per §7.4.5.1).
// Control Message Format 1 (flat list of RAN parameter id ↔ value)
// is decoded; nested STRUCTURE/LIST value types (§9.3.13) are
// recursed into so scalar leaves nested inside them reach the
// Dispatcher by their RAN Parameter ID (see flattenParams).
//
// Reference: O-RAN.WG3.TS.E2SM-RC-R004-v09.00 §7.4.x.
package rc

import (
	"errors"
	"fmt"

	rcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2sm-rc"
)

// SlicePRBQuota is one RRM Policy Member of a Slice-level PRB quota
// control (O-RAN E2SM-RC 8.4.3.6) with its group's ratios: TS 28.541
// rRMPolicyMinRatio / rRMPolicyMaxRatio / rRMPolicyDedicatedRatio, in
// percent. An absent ratio takes its YANG default (min 0, max 100,
// dedicated 0, _3gpp-nr-nrm-rrmpolicy).
type SlicePRBQuota struct {
	SST                          uint8
	SDPresent                    bool
	SD                           uint32
	MinPct, MaxPct, DedicatedPct uint8
}

// Dispatcher is the host interface RC drives.
type Dispatcher interface {
	// SetDRBFiveQI applies a DRB's 5QI (DRB QoS Configuration) to the
	// scheduler through the configured 5QI to logical-channel policy.
	SetDRBFiveQI(ueID uint32, drbID uint8, fiveQI uint8) error
	// SetSlicePRBQuota amends the scheduler's slice policy (resourceType
	// PRB: both directions).
	SetSlicePRBQuota(quotas []SlicePRBQuota) error
	PrepareHandover(ueID uint32, targetCellID uint64) error
	// Style 4: Radio Access Control — admit/release/maxUE knob.
	SetAdmissionPolicy(maxUEs uint32) error
	// Style 5: Dual Connectivity Control — bind a UE to a secondary
	// node group. Optional; missing on a single-RAT DU build the call
	// can return ErrUnsupportedStyle and the RIC will get a Failure.
	SetDualConnectivity(ueID uint32, scgID uint32) error
}

// Handler implements e2ap.ControlHandler.
type Handler struct {
	d Dispatcher
}

// New constructs a Handler.
func New(d Dispatcher) *Handler { return &Handler{d: d} }

// RAN Parameter IDs of O-RAN.WG3.TS.E2SM-RC-R005-v10.00 (specs/oran/wg3/e2).
const (
	// 8.4.2.1 DRB QoS Configuration.
	RanPIDDRBID  = uint32(1) // DRB ID IE in TS 37.483 9.3.1.16 (key)
	RanPIDFiveQI = uint32(2) // 5QI IE in TS 37.483 9.3.1.27 / 9.3.1.28

	// 8.4.3.6 Slice-level PRB quota.
	RanPIDRRMPolicyRatioList   = uint32(1)  // LIST of RRM Policy Ratio Group (2)
	RanPIDRRMPolicy            = uint32(3)  // STRUCTURE
	RanPIDRRMPolicyMemberList  = uint32(5)  // LIST of RRM Policy Member (6)
	RanPIDSliceSST             = uint32(9)  // SST IE in TS 38.473 9.3.1.38
	RanPIDSliceSD              = uint32(10) // SD IE in TS 38.473 9.3.1.38
	RanPIDMinPRBPolicyRatio    = uint32(11) // rRMPolicyMinRatio, INTEGER (0..100)
	RanPIDMaxPRBPolicyRatio    = uint32(12) // rRMPolicyMaxRatio, INTEGER (0..100)
	RanPIDDedicatedPolicyRatio = uint32(13) // rRMPolicyDedicatedRatio, INTEGER (0..100)
)

// RAN Parameter IDs of this implementation for the styles whose local
// parameter tables it does not follow (3, 4, 5).
const (
	RanPIDUEID         = uint32(3) // 32-bit RNTI / DU UE ID
	RanPIDTargetCellID = uint32(20)
)

// RIC Control Style Types (E2SM-RC §7.4.x).
const (
	StyleRadioBearerControl      = 1
	StyleRadioResourceAllocation = 2
	StyleConnectedModeMobility   = 3
	StyleRadioAccessControl      = 4
	StyleDualConnectivityControl = 5
)

// Action IDs we map.
const (
	ActionRBC_DRBQoSConfiguration = 1
	ActionRRA_SliceLevelPRBQuota  = 6
	ActionCMM_HandoverControl     = 1
	ActionRAC_AdmissionControl    = 1
	ActionDCC_SecondaryNodeSelect = 1
)

// Extra RAN parameter IDs for Styles 4 and 5.
const (
	RanPIDMaxUEs = uint32(40)
	RanPIDSCGID  = uint32(50)
)

// Handle decodes the RC Control PDU's Header + Message OCTET STRINGs,
// extracts the requested style / format / action, and dispatches to
// the right Dispatcher method. Returns the (empty) Control Outcome
// payload on success, or an error which becomes RIC Control Failure.
func (h *Handler) Handle(callProcessID, header, message []byte) (outcome []byte, err error) {
	_ = callProcessID

	// ── Decode Control Header (Format 1).
	hf := &rcgen.E2SMRCControlHeaderFormat1{}
	if err := hf.UnmarshalAPER(header); err != nil {
		return nil, fmt.Errorf("rc: decode ControlHeader Format1: %w", err)
	}
	style := int64(hf.RicStyleType)
	action := int64(hf.RicControlActionID)
	ueID, hasDUID := extractDuUEID(&hf.UeID)

	// ── Decode Control Message (Format 1).
	mf := &rcgen.E2SMRCControlMessageFormat1{}
	if err := mf.UnmarshalAPER(message); err != nil {
		return nil, fmt.Errorf("rc: decode ControlMessage Format1: %w", err)
	}
	params := flattenParams(mf.RanPList)

	// ── Dispatch.
	switch style {
	case StyleRadioBearerControl:
		switch action {
		case ActionRBC_DRBQoSConfiguration:
			// 8.4.2.1: "If the DRB ID is missing in the RIC Control Request
			// message, the E2 node will send a RIC Control Failure." The
			// scheduler takes the DRB's 5QI; the other parameters of the
			// table have no scheduler counterpart here and are refused, not
			// dropped.
			if !hasDUID {
				return nil, fmt.Errorf("rc: style 1 requires UEID-GNB-DU")
			}
			for id := range params {
				if id != RanPIDDRBID && id != RanPIDFiveQI {
					return nil, fmt.Errorf("rc: DRB QoS Configuration parameter %d is not supported (DRB ID and 5QI are)", id)
				}
			}
			drbValue, err := requireParamInt(params, RanPIDDRBID, 1, 32)
			if err != nil {
				return nil, err
			}
			fiveQIValue, err := requireParamInt(params, RanPIDFiveQI, 0, 255)
			if err != nil {
				return nil, err
			}
			if err := h.d.SetDRBFiveQI(ueID, uint8(drbValue), uint8(fiveQIValue)); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("rc: unsupported style 1 action %d", action)
		}

	case StyleRadioResourceAllocation:
		switch action {
		case ActionRRA_SliceLevelPRBQuota:
			quotas, err := slicePRBQuotas(mf.RanPList)
			if err != nil {
				return nil, err
			}
			if err := h.d.SetSlicePRBQuota(quotas); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("rc: unsupported style 2 action %d", action)
		}

	case StyleConnectedModeMobility:
		switch action {
		case ActionCMM_HandoverControl:
			if !hasDUID {
				return nil, fmt.Errorf("rc: style 3 requires UEID-GNB-DU")
			}
			targetValue, err := requireParamInt(params, RanPIDTargetCellID, 1, int64(^uint64(0)>>1))
			if err != nil {
				return nil, err
			}
			target := uint64(targetValue)
			if err := h.d.PrepareHandover(ueID, target); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("rc: unsupported style 3 action %d", action)
		}

	case StyleRadioAccessControl:
		switch action {
		case ActionRAC_AdmissionControl:
			maxUEValue, err := requireParamInt(params, RanPIDMaxUEs, 1, int64(^uint32(0)>>1))
			if err != nil {
				return nil, err
			}
			maxUEs := uint32(maxUEValue)
			if err := h.d.SetAdmissionPolicy(maxUEs); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("rc: unsupported style 4 action %d", action)
		}

	case StyleDualConnectivityControl:
		switch action {
		case ActionDCC_SecondaryNodeSelect:
			if !hasDUID {
				return nil, fmt.Errorf("rc: style 5 requires UEID-GNB-DU")
			}
			scgValue, err := requireParamInt(params, RanPIDSCGID, 1, int64(^uint32(0)))
			if err != nil {
				return nil, err
			}
			scg := uint32(scgValue)
			if err := h.d.SetDualConnectivity(ueID, scg); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("rc: unsupported style 5 action %d", action)
		}

	default:
		return nil, fmt.Errorf("rc: unsupported control style %d", style)
	}

	// We have no per-action outcome payload to return; an empty
	// OCTET STRING is valid per §9.2.1 (the RICcontrolOutcome IE is
	// optional in the Acknowledge PDU).
	return nil, nil
}

// ───── decoders ──────────────────────────────────────────────────

// slicePRBQuotas reads a Slice-level PRB quota control (8.4.3.6): every
// RRM Policy Member of every RRM Policy Ratio Group, with that group's
// ratios. "If the S-NSSAI is missing in the RIC Control Request message,
// the E2 node will send a RIC Control Failure."
func slicePRBQuotas(items []rcgen.E2SMRCControlMessageFormat1Item) ([]SlicePRBQuota, error) {
	var out []SlicePRBQuota
	for i := range items {
		it := &items[i]
		if uint32(it.RanParameterID) != RanPIDRRMPolicyRatioList {
			return nil, fmt.Errorf("rc: Slice-level PRB quota parameter %d is not the RRM Policy Ratio List", it.RanParameterID)
		}
		v := &it.RanParameterValueType
		if v.Present != rcgen.RANParameterValueTypePresentRanPChoiceList || v.RanPChoiceList == nil {
			return nil, fmt.Errorf("rc: RRM Policy Ratio List is not a LIST")
		}
		for g := range v.RanPChoiceList.RanParameterList.ListOfRanParameter {
			q, err := ratioGroup(&v.RanPChoiceList.RanParameterList.ListOfRanParameter[g])
			if err != nil {
				return nil, err
			}
			out = append(out, q...)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("rc: Slice-level PRB quota names no S-NSSAI")
	}
	return out, nil
}

// ratioGroup reads one RRM Policy Ratio Group: its members' S-NSSAIs and
// the group's ratios (YANG defaults when absent).
func ratioGroup(st *rcgen.RANParameterSTRUCTURE) ([]SlicePRBQuota, error) {
	ratios := map[uint32]uint8{RanPIDMinPRBPolicyRatio: 0, RanPIDMaxPRBPolicyRatio: 100, RanPIDDedicatedPolicyRatio: 0}
	var members []*rcgen.RANParameterSTRUCTURE
	var walk func(st *rcgen.RANParameterSTRUCTURE) error
	walk = func(st *rcgen.RANParameterSTRUCTURE) error {
		for i := range st.SequenceOfRanParameters {
			it := &st.SequenceOfRanParameters[i]
			id, v := uint32(it.RanParameterID), &it.RanParameterValueType
			switch {
			case id == RanPIDMinPRBPolicyRatio || id == RanPIDMaxPRBPolicyRatio || id == RanPIDDedicatedPolicyRatio:
				flat := map[uint32]rcgen.RANParameterValue{}
				foldValueType(id, v, flat)
				r, err := requireParamInt(flat, id, 0, 100)
				if err != nil {
					return err
				}
				ratios[id] = uint8(r)
			case id == RanPIDRRMPolicyMemberList && v.Present == rcgen.RANParameterValueTypePresentRanPChoiceList && v.RanPChoiceList != nil:
				for m := range v.RanPChoiceList.RanParameterList.ListOfRanParameter {
					members = append(members, &v.RanPChoiceList.RanParameterList.ListOfRanParameter[m])
				}
			case v.Present == rcgen.RANParameterValueTypePresentRanPChoiceStructure && v.RanPChoiceStructure != nil:
				if err := walk(&v.RanPChoiceStructure.RanParameterStructure); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(st); err != nil {
		return nil, err
	}
	out := make([]SlicePRBQuota, 0, len(members))
	for _, m := range members {
		flat := map[uint32]rcgen.RANParameterValue{}
		foldStructure(m, flat)
		sst, err := requireParamInt(flat, RanPIDSliceSST, 0, 255)
		if err != nil {
			return nil, fmt.Errorf("rc: RRM Policy Member without an S-NSSAI: %w", err)
		}
		q := SlicePRBQuota{SST: uint8(sst), MinPct: ratios[RanPIDMinPRBPolicyRatio],
			MaxPct: ratios[RanPIDMaxPRBPolicyRatio], DedicatedPct: ratios[RanPIDDedicatedPolicyRatio]}
		if _, ok := flat[RanPIDSliceSD]; ok {
			sd, err := requireParamInt(flat, RanPIDSliceSD, 0, 0xFFFFFE)
			if err != nil {
				return nil, err
			}
			q.SDPresent, q.SD = true, uint32(sd)
		}
		out = append(out, q)
	}
	return out, nil
}

// flattenParams walks the Format-1 items into a map keyed by
// RANParameterID. STRUCTURE (§9.3.13 RAN Parameter Value Type CHOICE
// alternative 3) and LIST (alternative 4) are recursed into so the
// scalar leaves nested inside them are reachable by their own
// RANParameterID — previously they were dropped, so a control action
// whose parameters lived one level down (e.g. a slice tuple wrapped
// in a STRUCTURE) silently no-op'd. E2SM-RC assigns RAN Parameter IDs
// uniquely within a control action's definition, so folding nested
// scalars into the flat map by ID is unambiguous; for a LIST of
// repeated structures the last entry wins (list-multiplicity-aware
// actions would use parseParamTree instead).
func flattenParams(items []rcgen.E2SMRCControlMessageFormat1Item) map[uint32]rcgen.RANParameterValue {
	out := make(map[uint32]rcgen.RANParameterValue, len(items))
	for i := range items {
		foldValueType(uint32(items[i].RanParameterID),
			&items[i].RanParameterValueType, out)
	}
	return out
}

// foldValueType folds one (id, value-type) pair into out, recursing
// through STRUCTURE and LIST so every scalar leaf lands in the flat
// map keyed by its RANParameterID (TS/O-RAN E2SM-RC §9.3.13).
func foldValueType(id uint32, v *rcgen.RANParameterValueType,
	out map[uint32]rcgen.RANParameterValue) {
	switch v.Present {
	case rcgen.RANParameterValueTypePresentRanPChoiceElementTrue:
		if v.RanPChoiceElementTrue != nil {
			out[id] = v.RanPChoiceElementTrue.RanParameterValue
		}
	case rcgen.RANParameterValueTypePresentRanPChoiceElementFalse:
		if v.RanPChoiceElementFalse != nil && v.RanPChoiceElementFalse.RanParameterValue != nil {
			out[id] = *v.RanPChoiceElementFalse.RanParameterValue
		}
	case rcgen.RANParameterValueTypePresentRanPChoiceStructure:
		if v.RanPChoiceStructure != nil {
			foldStructure(&v.RanPChoiceStructure.RanParameterStructure, out)
		}
	case rcgen.RANParameterValueTypePresentRanPChoiceList:
		if v.RanPChoiceList != nil {
			for i := range v.RanPChoiceList.RanParameterList.ListOfRanParameter {
				foldStructure(&v.RanPChoiceList.RanParameterList.ListOfRanParameter[i], out)
			}
		}
	}
}

// foldStructure recurses over the items of one RAN Parameter
// STRUCTURE.
func foldStructure(st *rcgen.RANParameterSTRUCTURE,
	out map[uint32]rcgen.RANParameterValue) {
	for i := range st.SequenceOfRanParameters {
		it := &st.SequenceOfRanParameters[i]
		foldValueType(uint32(it.RanParameterID), &it.RanParameterValueType, out)
	}
}

// paramInt returns a parameter as int64, or 0 if absent or non-integer.
func paramInt(params map[uint32]rcgen.RANParameterValue, id uint32) int64 {
	v, ok := params[id]
	if !ok {
		return 0
	}
	switch v.Present {
	case rcgen.RANParameterValuePresentValueInt:
		if v.ValueInt != nil {
			return *v.ValueInt
		}
	case rcgen.RANParameterValuePresentValueReal:
		if v.ValueReal != nil {
			return int64(*v.ValueReal)
		}
	case rcgen.RANParameterValuePresentValueBoolean:
		if v.ValueBoolean != nil && *v.ValueBoolean {
			return 1
		}
	}
	return 0
}

func requireParamInt(params map[uint32]rcgen.RANParameterValue, id uint32, min, max int64) (int64, error) {
	v, ok := params[id]
	if !ok || v.Present != rcgen.RANParameterValuePresentValueInt || v.ValueInt == nil {
		return 0, fmt.Errorf("rc: integer RAN parameter %d is required", id)
	}
	value := *v.ValueInt
	if value < min || value > max {
		return 0, fmt.Errorf("rc: RAN parameter %d=%d outside [%d,%d]", id, value, min, max)
	}
	return value, nil
}

// extractDuUEID pulls the 32-bit gNB-DU UE F1AP ID out of the
// E2SM-RC UEID CHOICE. We prefer GNBDUUEID since that's what an O-DU
// can act on directly. Other UEID CHOICE arms are rejected rather than
// selecting an arbitrary F1AP ID from a list.
func extractDuUEID(id *rcgen.UEID) (uint32, bool) {
	if id == nil {
		return 0, false
	}
	switch id.Present {
	case rcgen.UEIDPresentGNBDUUEID:
		if id.GNBDUUEID != nil {
			return uint32(int64(id.GNBDUUEID.GNBCUUEF1APID)), true
		}
	}
	return 0, false
}

// ErrUnknownStyle is exported so callers can match via errors.Is.
var ErrUnknownStyle = errors.New("rc: unsupported control style")
