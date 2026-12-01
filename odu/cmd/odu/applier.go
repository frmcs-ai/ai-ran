// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"fmt"
	"github.com/mmt/mmt-studio-gnb/odu/internal/bridge"
	"strconv"
	"strings"
	"sync"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
	"github.com/mmt/mmt-studio-gnb/odu/internal/rrm"
)

// cmApplier is the webservice.CMApplier implementation used by the
// boot path. Today: log + audit only — the YANG-typed apply path
// lives in the netconf Datastore.Applier hook, which the webservice
// route handlers reach indirectly by writing into the candidate
// datastore.
//
// Keeping the implementation here means the webservice package stays
// decoupled from the C bridge.
// applyLogger is the narrow interface cmApplier uses — satisfied
// by libs/logger.Logger directly.
type applyLogger interface {
	Infof(format string, args ...any)
}

type cmApplier struct {
	log         applyLogger
	cell        *rrm.Cell
	prbCapacity int

	// applyRadio re-runs cell configuration from the updated values:
	// CONFIG.request to the PHY, then MIB and SIB1 rebuilt and
	// re-broadcast. Supplied by the boot path, which owns those pieces.
	//
	// Nil means the boot path did not offer one, and radio attributes
	// are then refused rather than accepted into a datastore the cell
	// will never read.
	applyRadio func(smoRadio) error

	// locked mirrors administrativeState. Radio reconfiguration is
	// refused while the cell is unlocked per the checked-in NRCellDU YANG;
	// the ARFCN under live traffic drops every UE.
	locked bool

	mu sync.Mutex
}

// smoRadio carries the SMO-owned radio attributes of one write. Pointer
// fields so that "this write did not mention it" stays distinct from
// "set to zero" -- ssbOffset 0 is a legitimate value.
type smoRadio struct {
	PCI          *uint16
	TAC          *uint32
	CellLocalId  *uint64
	ArfcnDL      *uint32
	ArfcnUL      *uint32
	BwDLMHz      *uint16
	BwULMHz      *uint16
	SsbPeriod    *uint8
	SsbSCS       *uint16
	SsbOffset    *uint16
	SsbFrequency *uint32
	SsbDuration  *uint8
}

// ApplyCM routes webservice MOC writes onto the running system.
// Supported writers:
//
//	NRCellDU.administrativeState     -> admission lock
//	NRCellDU.maxUEs (vendor extension) -> RRM MaxUEs
//	RRMPolicyRatio.rRMPolicyMaxRatio -> PRB ceiling (% of configured grid)
//
// The administrative-state meaning comes from the checked-in
// _3gpp-nr-nrm-nrcelldu.yang, not a runtime default.
// That module has no maxUEs leaf; accepting maxUEs here preserves the existing
// vendor-extension surface and is not a 3GPP NRM conformance claim.
// Unknown attributes stay accept-and-audit so the dashboard can
// write model fields whose writers land later.
func (a *cmApplier) ApplyCM(moc, dn, attr string, value any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.log.Infof("[cm] apply moc=%s dn=%s attr=%s value=%v", moc, dn, attr, value)
	if moc == "" || attr == "" {
		return fmt.Errorf("cm: moc and attr required")
	}
	// Only an NRM/SMO-owned attribute may enter through this path. Local
	// values come from the validated node file; derived values (such as the
	// SCF tdd_period enum) are computed from their configured source fields.
	// Accepting either here creates two sources of truth.
	if owner, known := config.OwnerOf(cmAttrParam(attr)); known && owner != config.OwnerSMO {
		if owner == config.OwnerDerived {
			return fmt.Errorf("cm: %s is derived local configuration and cannot be set directly; the SMO must configure its modelled source fields", attr)
		}
		return fmt.Errorf("cm: %s is CU/DU local configuration, not modelled "+
			"in the NRM; the SMO is not authoritative for it", attr)
	}

	// Radio attributes need the cell locked, and a path to push them.
	if r, isRadio := smoRadioFrom(attr, value); isRadio {
		if a.applyRadio == nil {
			return fmt.Errorf("cm: %s cannot be applied: this build has no "+
				"cell reconfiguration path", attr)
		}
		if !a.locked {
			return fmt.Errorf("cm: %s requires administrativeState LOCKED "+
				"per the checked-in NRCellDU YANG; reconfiguring the radio under live traffic "+
				"drops every UE on the cell", attr)
		}
		return a.applyRadio(r)
	}

	// Only now does a missing cell matter: the rules above are about
	// what the SMO may write at all, which does not depend on whether
	// this build has a cell to apply it to.
	if a.cell == nil {
		return nil
	}
	switch attr {
	case "administrativeState":
		if s, ok := value.(string); ok {
			a.locked = strings.EqualFold(s, "LOCKED")
			a.cell.SetAdminLocked(a.locked)
		}
	case "maxUEs":
		if n, ok := asInt(value); ok && n > 0 {
			a.cell.Reconfigure(rrm.CellConfig{MaxUEs: int32(n)})
			// The data path's tables must follow the same value, or
			// admission says yes to a UE the MAC entity table drops.
			if got := bridge.SetMaxUEs(int32(n)); got != int32(n) {
				return fmt.Errorf("cm: maxUEs %d exceeds what this build "+
					"was sized for; the data path holds %d", n, got)
			}
		}
	case "rRMPolicyMaxRatio":
		if n, ok := asInt(value); ok && n > 0 && n <= 100 {
			if a.prbCapacity <= 0 {
				return fmt.Errorf("cm: configured PRB capacity is required to apply rRMPolicyMaxRatio")
			}
			a.cell.ReconfigurePRBCeiling(int(n) * a.prbCapacity / 100)
		}
	}
	return nil
}

// asInt tolerates the JSON/typed forms webservice writes arrive in.
func asInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case uint32:
		return int64(n), true
	case uint64:
		return int64(n), true
	case float64:
		return int64(n), true
	case string:
		i, err := strconv.ParseInt(n, 10, 64)
		return i, err == nil
	}
	return 0, false
}

// applyO1Device applies the committed DU-relevant O1 state. The checked-in
// _3gpp-nr-nrm-nrcelldu.yang defines administrativeState as permission or
// prohibition to use the cell. RRMPolicyRatio controls the PRB ceiling using
// the resolved configured cell grid rather than a built-in size.
func applyO1Device(dev *o1nrm.Device, cell *rrm.Cell, log applyLogger) {
	if dev == nil || cell == nil {
		return
	}
	for _, me := range dev.ManagedElement {
		if me == nil {
			continue
		}
		for _, du := range me.GNBDUFunction {
			if du == nil {
				continue
			}
			for id, c := range du.NRCellDU {
				if c == nil || c.Attributes == nil {
					continue
				}
				locked := c.Attributes.AdministrativeState !=
					o1nrm.X3GppNrNrmNrcelldu_AdministrativeState_UNLOCKED
				cell.SetAdminLocked(locked)
				log.Infof("[netconf] NRCellDU=%s administrativeState locked=%t", id, locked)
			}
		}
	}
}

// cmAttrParam maps an NRM attribute name onto the registry's parameter
// name, so ownership is decided by the registry rather than by a second
// list here that could drift from it.
func cmAttrParam(attr string) string {
	switch strings.ToLower(attr) {
	case "nrpci":
		return "pci"
	case "nrtac":
		return "tac"
	case "celllocalid":
		return "cell_identity"
	case "arfcndl":
		return "arfcn_dl"
	case "arfcnul":
		return "arfcn_ul"
	case "bschannelbwdl":
		return "dl_bandwidth_mhz"
	case "bschannelbwul":
		return "ul_bandwidth_mhz"
	case "ssbperiodicity":
		return "ssb_period"
	case "ssbsubcarrierspacing":
		return "ssb_scs_khz"
	case "ssboffset":
		return "measurement_timing_offset"
	case "ssbfrequency":
		return "measurement_timing_carrier_arfcn"
	case "ssbduration":
		return "measurement_timing_duration_subframes"
	case "administrativestate":
		return "admin_state"
	}
	// prach-*, pucch-*, the RLC and RLF timers: not NRM attributes, so
	// they arrive under their own names and the registry marks them
	// local.
	return strings.ToLower(attr)
}

// smoRadioFrom converts one attribute write into a radio change.
// Reports false for anything that is not a radio attribute.
func smoRadioFrom(attr string, value any) (smoRadio, bool) {
	var r smoRadio
	n, numeric := asInt(value)
	if !numeric {
		return r, false
	}
	switch strings.ToLower(attr) {
	case "nrpci":
		v := uint16(n)
		r.PCI = &v
	case "nrtac":
		v := uint32(n)
		r.TAC = &v
	case "celllocalid":
		v := uint64(n)
		r.CellLocalId = &v
	case "arfcndl":
		v := uint32(n)
		r.ArfcnDL = &v
	case "arfcnul":
		v := uint32(n)
		r.ArfcnUL = &v
	case "bschannelbwdl":
		v := uint16(n)
		r.BwDLMHz = &v
	case "bschannelbwul":
		v := uint16(n)
		r.BwULMHz = &v
	case "ssbperiodicity":
		v := uint8(n)
		r.SsbPeriod = &v
	case "ssbsubcarrierspacing":
		v := uint16(n)
		r.SsbSCS = &v
	case "ssboffset":
		v := uint16(n)
		r.SsbOffset = &v
	case "ssbfrequency":
		v := uint32(n)
		r.SsbFrequency = &v
	case "ssbduration":
		v := uint8(n)
		r.SsbDuration = &v
	default:
		return r, false
	}
	return r, true
}
