// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package sib

// Configuration flows one way: the deployment's YAML is the source, and
// what the cell broadcasts is derived from it.
//
// This file exists because the previous arrangement -- a handful of
// `if cfg.Radio.X != nil` lines at the call site -- reached only three
// of the radio fields. The rest went to the PHY through CONFIG.request
// and never into SIB1, so a deployment could set prach_zero_corr_conf,
// have the PHY reconfigured, and leave the UE being told the old value.
// Random access then fails completely and silently.
//
// One mapping function, in the package that owns the target struct,
// makes "which fields propagate" a question with a single answer a test
// can check. Adding a radio field and forgetting to map it is now
// visible here rather than invisible across two packages.

// RadioOverrides is the subset of the deployment's radio configuration
// that also appears in broadcast signalling.
//
// Pointers throughout: nil means "not configured, keep the reference
// value", which is different from a configured zero. msg1-FrequencyStart
// of 0 is a legitimate setting, and a plain int64 could not distinguish
// a deployment that chose it from one that left the field out.
type RadioOverrides struct {
	// SSBPeriod is the SAME value the PHY gets in the CONFIG.request
	// SSB_PERIOD TLV. Both enumerations are ms5/ms10/ms20/..., so the
	// index carries across unchanged.
	SSBPeriod         *uint8
	SCSCommon         *uint8
	DLGridSize        *uint16
	SSBOffsetPointA   *uint16
	SSBSubcarrierOff  *uint8
	PRACHConfigIndex  *uint8
	PRACHRootSeqIndex *uint16
	PRACHZeroCorrConf *uint8
	PUCCHHoppingID    *uint16
}

// ApplyRadio maps the deployment's radio configuration onto SIB1.
//
// Every field here is one the PHY ALSO receives through CONFIG.request.
// That is the point: these are the values where two copies exist, and
// where a copy left behind is a cell that cannot admit UEs. Fields only
// the PHY consumes are deliberately absent -- they are not signalled,
// so there is nothing to keep in step.
func (c Config) ApplyRadio(r RadioOverrides) Config {
	if r.SSBPeriod != nil {
		c.SSBPeriodicity = int64(*r.SSBPeriod)
	}
	if r.SCSCommon != nil {
		c.SCS = int64(*r.SCSCommon)
	}
	if r.DLGridSize != nil {
		c.CarrierBandwidth = int64(*r.DLGridSize)
	}
	if r.SSBOffsetPointA != nil {
		c.OffsetToPointA = int64(*r.SSBOffsetPointA)
	}
	if r.PRACHConfigIndex != nil {
		c.PrachConfigIndex = int64(*r.PRACHConfigIndex)
	}
	// The two that reached the PHY and not SIB1.
	if r.PRACHRootSeqIndex != nil {
		c.PrachRootSeqL139 = int64(*r.PRACHRootSeqIndex)
	}
	if r.PRACHZeroCorrConf != nil {
		c.ZeroCorrZoneConfig = int64(*r.PRACHZeroCorrConf)
	}
	if r.PUCCHHoppingID != nil {
		c.PucchHoppingID = i64(int64(*r.PUCCHHoppingID))
	}
	return c
}

// ApplyRadio maps the deployment configuration onto the MIB.
//
// The MIB carries the subcarrier spacing and the CORESET#0 pointer a UE
// needs before it can read SIB1 at all, so a mismatch here does not
// degrade the cell, it makes it undiscoverable.
func (m MIBConfig) ApplyRadio(r RadioOverrides) MIBConfig {
	if r.SCSCommon != nil {
		m.SCSCommon = int64(*r.SCSCommon)
	}
	if r.SSBSubcarrierOff != nil {
		m.SSBSubcarrierOffset = int64(*r.SSBSubcarrierOff)
	}
	return m
}
