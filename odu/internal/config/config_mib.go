// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package config

// The mib: block — what a UE is told before it can find anything else.
//
// The MIB is 24 bits and a UE reads it before SIB1 exists to it, so a
// wrong value here does not degrade the cell, it makes the cell
// undiscoverable. That is precisely why none of these values may live
// in the builder: a compiled-in default is indistinguishable at runtime
// from a value an operator chose, so a cell that nobody configured
// looks exactly like a cell that somebody did.
//
// So every field below is REQUIRED. Missing() names the ones absent and
// the O-DU refuses to bring the cell up rather than broadcasting a
// value out of Go source.
//
// Every field is a POINTER because absence must be distinguishable from
// zero: cell_barred = 0 means BARRED, intra_freq_reselection = 0 means
// ALLOWED and dmrs_type_a_position = 0 means pos2. All three are real
// settings, and a plain uint8 could not tell "the operator chose 0"
// from "the operator wrote nothing".

// MIBParams is the deployment's mib: block: the operator-owned values
// of the MIB (TS 38.331 §6.2.2 MIB). The MIB's other two values are not
// here because nothing may set them — systemFrameNumber is the live SFN
// and spare is fixed by the ASN.1 — see ownership_mib.go.
//
// The Go field names match sib.MIBConfig, which is what the builder
// encodes: one name for one value, across the file, the schema and the
// builder.
type MIBParams struct {
	// SCSCommon is subCarrierSpacingCommon: "Subcarrier spacing for
	// SIB1, Msg.2/4 and MsgB for initial access, paging and broadcast
	// SI-messages" (TS 38.331 §6.2.2). 0 = scs15or60, 1 = scs30or120.
	//
	// It carries NO yaml tag deliberately: it is not a mib: key. It is
	// the cell's SSB subcarrier spacing, which the NRM models as
	// SsbSubCarrierSpacing (registered as scs_common, SMO-owned) and
	// which the PHY also receives through CONFIG.request. It is
	// therefore configured exactly once, as radio.scs_common, and this
	// field is filled from there by Config.MIBBlock. A mib: copy would
	// let a local file silently shadow an O1 write — the failure the
	// ownership registry exists to prevent.
	SCSCommon *uint8 `yaml:"-"`

	// SSBSubcarrierOffset is ssb-SubcarrierOffset, INTEGER (0..15):
	// "Corresponds to kSSB ..., which is the frequency domain offset
	// between SSB and the overall resource block grid in number of
	// subcarriers" (TS 38.331 §6.2.2). It follows from where the SSB
	// was placed on the raster, so it is a deployment value.
	SSBSubcarrierOffset *uint8 `yaml:"ssb_subcarrier_offset"`

	// DMRSTypeAPosition is dmrs-TypeA-Position, ENUMERATED {pos2,
	// pos3}: "Position of (first) DM-RS for downlink ... and uplink"
	// (TS 38.331 §6.2.2). 0 = pos2, 1 = pos3.
	DMRSTypeAPosition *uint8 `yaml:"dmrs_type_a_position"`

	// Coreset0Index is pdcch-ConfigSIB1.controlResourceSetZero:
	// "Determines a common ControlResourceSet (CORESET) with ID #0,
	// see TS 38.213, clause 13" (TS 38.331 §6.2.2). The index selects a
	// row of TS 38.213 Tables 13-0 through 13-10 — how many resource
	// blocks and symbols CORESET#0 occupies and where — which is a
	// bandwidth and coverage choice, not something 3GPP fixes.
	Coreset0Index *uint8 `yaml:"coreset0_index"`

	// SearchSpace0 is pdcch-ConfigSIB1.searchSpaceZero: "Determines a
	// common search space with ID #0, see TS 38.213, clause 13"
	// (TS 38.331 §6.2.2) — a row of TS 38.213 Tables 13-11 through
	// 13-15, i.e. when the UE monitors for SIB1.
	SearchSpace0 *uint8 `yaml:"search_space0"`

	// CellBarred is cellBarred, ENUMERATED {barred, notBarred}: "Value
	// barred means that the cell is barred, as defined in TS 38.304"
	// (TS 38.331 §6.2.2). 0 = barred, 1 = notBarred. Barring a cell is
	// an operator act — it is how a cell is taken out of service
	// without taking the radio down.
	CellBarred *uint8 `yaml:"cell_barred"`

	// IntraFreqReselection is intraFreqReselection, ENUMERATED
	// {allowed, notAllowed}: "Controls cell selection/reselection to
	// intra-frequency cells when the highest ranked cell is barred, or
	// treated as barred by the UE" (TS 38.331 §6.2.2). 0 = allowed,
	// 1 = notAllowed. Whether a neighbour exists to reselect to is a
	// property of the deployment, so this is an operator choice.
	IntraFreqReselection *uint8 `yaml:"intra_freq_reselection"`
}

// Missing returns the configuration names of every MIB value the
// deployment did not set, in the order they appear in the MIB.
//
// Names are given with their block ("mib.cell_barred") so the failure
// tells an operator where to write, and scs_common is named at its one
// real home, radio.scs_common, rather than at a mib: key that does not
// exist.
//
// An empty result is the only condition under which the cell may be
// brought up: see sib.MIBFromParams, which is the single door into the
// builder.
func (c MIBParams) Missing() []string {
	var miss []string
	if c.SCSCommon == nil {
		miss = append(miss, "radio.scs_common")
	}
	if c.SSBSubcarrierOffset == nil {
		miss = append(miss, "mib.ssb_subcarrier_offset")
	}
	if c.DMRSTypeAPosition == nil {
		miss = append(miss, "mib.dmrs_type_a_position")
	}
	if c.Coreset0Index == nil {
		miss = append(miss, "mib.coreset0_index")
	}
	if c.SearchSpace0 == nil {
		miss = append(miss, "mib.search_space0")
	}
	if c.CellBarred == nil {
		miss = append(miss, "mib.cell_barred")
	}
	if c.IntraFreqReselection == nil {
		miss = append(miss, "mib.intra_freq_reselection")
	}
	return miss
}

// MIBBlock gathers the MIB's values from the loaded configuration.
//
// One field, one source. subCarrierSpacingCommon comes from
// radio.scs_common, which is where the SMO writes the cell's SSB
// subcarrier spacing (see the O1 applier in cmd/odu) and where the PHY
// reads it: giving the MIB its own copy would let the local file
// override an O1 write.
//
// ssb-SubcarrierOffset has two spellings in the current file —
// mib.ssb_subcarrier_offset and radio.ssb_subcarrier_off — and this
// preserves the precedence the O-DU has always applied (the mib: block
// wins) rather than quietly changing which one a running deployment
// obeys. It is one parameter with two keys and one of them should go;
// that removal belongs to whoever owns RadioConfig.
func (c Config) MIBBlock() MIBParams {
	p := MIBParams{
		SCSCommon:            c.Radio.SCSCommon,
		SSBSubcarrierOffset:  c.MIB.SSBSubcarrierOffset,
		DMRSTypeAPosition:    c.MIB.DMRSTypeAPosition,
		Coreset0Index:        c.MIB.Coreset0Index,
		SearchSpace0:         c.MIB.SearchSpace0,
		CellBarred:           c.MIB.CellBarred,
		IntraFreqReselection: c.MIB.IntraFreqReselection,
	}
	if p.SSBSubcarrierOffset == nil {
		p.SSBSubcarrierOffset = c.Radio.SSBSubcarrierOff
	}
	return p
}
