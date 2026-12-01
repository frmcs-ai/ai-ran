// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// RRC radio bearer configuration assembly (TS 38.331 §5.3.5.6). Builds
// a RadioBearerConfig for an RRCReconfiguration: the SRB/DRB set the CU
// establishes for a UE, the PDCP config per bearer, and the AS security
// algorithm selection.
//
// A RadioBearerConfig carries three things the UE needs to bring up
// user-plane and signalling bearers (§6.3.2 RadioBearerConfig):
//   - SRB-ToAddModList — signalling radio bearers (SRB1/SRB2), each
//     with a PDCP config.
//   - DRB-ToAddModList — data radio bearers, each binding a
//     cnAssociation (the SDAP config carrying pdu-session + QoS-flow
//     mapping, §6.3.2 SDAP-Config), a drb-Identity, and a PDCP config.
//   - SecurityConfig — the ciphering + integrity algorithms the UE
//     applies to these bearers (§6.3.2 SecurityConfig).
//
// The drb-Identity field was previously dropped by an ASN.1 extraction
// defect (a "-- Cond DRBSetup" comment swallowed the field onto its
// line). The checked-in TS 38.331 ASN.1 model now encodes the field and
// its SDAP/PDCP inline CHOICE values into the on-air UPER payload.
package rrc

import (
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// DRBParams describes one data radio bearer to establish.
type DRBParams struct {
	DrbID uint8 // drb-Identity, 1..32; required

	// PduSessionID is the SDAP pdu-session this DRB carries (0..255).
	PduSessionID uint8
	// QFIs are the QoS flow identifiers mapped onto this DRB (0..63).
	// At least one is required for a well-formed SDAP config.
	QFIs []uint8
	// DefaultDRB marks this DRB as the default for the PDU session
	// (§6.3.2 SDAP-Config defaultDRB).
	DefaultDRB   bool
	SDAPHeaderUL bool
	SDAPHeaderDL bool

	// DiscardTimer is the PDCP discardTimer enum index (0..15,
	// §6.3.2 PDCP-Config). TS 38.331 declares it ENUMERATED {ms10,
	// ms20, ms30, ms40, ms50, ms60, ms75, ms100, ms150, ms200, ms250,
	// ms300, ms500, ms750, ms1500, infinity}, so ms100 is index 7 —
	// index 6 is ms75. The caller must supply the selected value.
	DiscardTimer int64
	// PdcpSNSize selects the 18-bit SN when true, else 12-bit, for
	// both UL and DL (§6.3.2 PDCP-Config pdcp-SN-SizeUL/DL: len12=0,
	// len18=1).
	PdcpSN18 bool
	// IntegrityProtection sets the PDCP-Config integrityProtection field
	// of this DRB. Local TS 38.331 v19.3.0 PDCP-Config field descriptions:
	// "integrityProtection: Indicates whether or not integrity protection is
	// configured for this radio bearer. The network configures all DRBs with
	// the same PDU-session ID with same value for this field. The value for
	// this field cannot be changed after the DRB is set up." The algorithm
	// in securityAlgorithmConfig alone does not switch a DRB's integrity on:
	// the UE's PDCP entity is configured per bearer from this field (the OAI
	// UE reads exactly it), so without it the UE sent PDUs without a MAC-I
	// while the CU-UP entity, established with NIA2 by E1, discarded every
	// one of them (rig run of 2026-10-03).
	IntegrityProtection bool
}

// RadioBearerParams parameterises a RadioBearerConfig.
type RadioBearerParams struct {
	// SRBs lists the signalling radio bearer identities to add (1..3).
	// Empty means no SRB is configured by this RadioBearerConfig. Callers
	// must select SRBs explicitly; a DRB-only setup must not silently
	// reconfigure SRB1/SRB2 or apply the DRB security policy to them.
	SRBs []uint8

	// DRBs lists the data radio bearers to add. May be empty (an
	// SRB-only reconfiguration).
	DRBs []DRBParams

	// Ciphering / Integrity select the AS security algorithms. Ciphering
	// value zero is the explicit nea0 enum member; a nil Integrity
	// means integrity protection is not configured for DRBs (SRBs are
	// integrity protected by the algorithm when present). No
	// SecurityConfig is emitted at all unless IncludeSecurity is set.
	IncludeSecurity bool
	Ciphering       rrcgen.CipheringAlgorithm
	Integrity       *rrcgen.IntegrityProtAlgorithm
}

// BuildRadioBearerConfig assembles a RadioBearerConfig for the given
// SRBs, DRBs and security selection (TS 38.331 §5.3.5.6).
// APER indices of TS 38.331 sdap-HeaderDL / sdap-HeaderUL,
// ENUMERATED {present, absent}: declaration order, so present is 0.
const (
	sdapHeaderPresent = 0
	sdapHeaderAbsent  = 1
)

// drbDiscardTimerMs100 is the APER index of ms100 in TS 38.331
// PDCP-Config discardTimer, ENUMERATED {ms10, ms20, ms30, ms40, ms50,
// ms60, ms75, ms100, ...}: counting from zero, ms100 is 7. The builder
// wrote 6 under the comment "ms100", which is ms75 — every DRB was
// given a discard timer a quarter shorter than the one documented, and
// the O-CU-UP's own PDCP discardTimer (ocu/c/src/pdcp/pdcp_entity.c,
// discard_timer_ms) has to be set from the same number or the two
// halves of one bearer drop SDUs at different deadlines.
const drbDiscardTimerMs100 = 7

func BuildRadioBearerConfig(params RadioBearerParams) *rrcgen.RadioBearerConfig {
	rbc := &rrcgen.RadioBearerConfig{}

	// ── SRB-ToAddModList. ──
	srbs := params.SRBs
	if len(srbs) > 0 {
		list := make(rrcgen.SRBToAddModList, 0, len(srbs))
		for _, id := range srbs {
			list = append(list, rrcgen.SRBToAddMod{
				SrbIdentity: rrcgen.SRBIdentity(int64(id)),
				PdcpConfig:  srbPDCPConfig(),
			})
		}
		rbc.SrbToAddModList = &list
	}

	// ── DRB-ToAddModList. ──
	if len(params.DRBs) > 0 {
		list := make(rrcgen.DRBToAddModList, 0, len(params.DRBs))
		for _, d := range params.DRBs {
			list = append(list, buildDRB(d))
		}
		rbc.DrbToAddModList = &list
	}

	// ── SecurityConfig. ──
	if params.IncludeSecurity {
		// The caller supplies the same selected algorithm that the
		// SecurityModeCommand activated; no algorithm fallback is applied.
		ciph := params.Ciphering
		// TS 38.331 declares keyToUse ENUMERATED{master, secondary}, so
		// the APER index 0 is MASTER and 1 is SECONDARY. This read 1.
		// The clause on the field: "Indicates if the bearers configured
		// with the list in this IE RadioBearerConfig are using the
		// master key or the secondary key for deriving ciphering and/or
		// integrity protection keys", and §5.3.1.2 AS Security: "For a
		// UE provided with an sk-counter, keyToUse indicates whether
		// the UE uses the master key (KgNB) or the secondary key
		// (S-KeNB or S-KgNB) for a particular DRB. The secondary key is
		// derived from the master key and sk-Counter". This gNB
		// terminates every bearer itself and never sends an sk-Counter,
		// so no S-KgNB exists at the UE: telling it to key SRB1/SRB2
		// and the DRBs from one is telling it to protect them with a
		// key neither side has. Derived, not a parameter — there is no
		// secondary node to choose between.
		// TS 38.331 keyToUse ENUMERATED {master, secondary}: master is
		// member 0. Derived from the topology, not chosen.
		keyToUse := int64(0)
		rbc.SecurityConfig = &rrcgen.SecurityConfig{
			SecurityAlgorithmConfig: &rrcgen.SecurityAlgorithmConfig{
				CipheringAlgorithm:     ciph,
				IntegrityProtAlgorithm: params.Integrity,
			},
			KeyToUse: &keyToUse,
		}
	}

	return rbc
}

// srbPDCPConfig returns the minimal SRB PDCP config: no explicit DRB
// section (SRBs use the moreThanOneRLC-less default), header
// compression not applicable. An empty PDCP-Config with all-optional
// fields absent is valid on air.
func srbPDCPConfig() *rrcgen.PDCPConfig {
	return &rrcgen.PDCPConfig{}
}

// buildDRB assembles one DRB-ToAddMod: cnAssociation (SDAP config),
// drb-Identity, and PDCP config (TS 38.331 §6.3.2 DRB-ToAddMod).
func buildDRB(d DRBParams) rrcgen.DRBToAddMod {
	// cnAssociation → sdap-Config (§6.3.2 SDAP-Config). SDAP header
	// present in both directions once a QoS-flow mapping is configured
	// -- see the index note below for why that is 0, not 1.
	qfis := make([]rrcgen.QFI, 0, len(d.QFIs))
	for _, q := range d.QFIs {
		qfis = append(qfis, rrcgen.QFI(int64(q)))
	}
	sdap := &rrcgen.SDAPConfig{
		PduSession: rrcgen.PDUSessionID(int64(d.PduSessionID)),
		// TS 38.331: sdap-HeaderDL and sdap-HeaderUL are
		// ENUMERATED {present, absent}, so the APER index 0 is PRESENT
		// and 1 is ABSENT. These read 1 with the comment "present",
		// which told every UE the header was absent while l2_worker.c
		// adds one (TS 37.324 6.2.2.2) for any DRB carrying a QFI --
		// the UE would take the SDAP header octet as user data.
		SdapHeaderDL: func() int64 {
			if d.SDAPHeaderDL {
				return sdapHeaderPresent
			}
			return sdapHeaderAbsent
		}(),
		SdapHeaderUL: func() int64 {
			if d.SDAPHeaderUL {
				return sdapHeaderPresent
			}
			return sdapHeaderAbsent
		}(),
		DefaultDRB: d.DefaultDRB,
	}
	if len(qfis) > 0 {
		sdap.MappedQoSFlowsToAdd = qfis
	}

	drb := rrcgen.DRBToAddMod{
		CnAssociation: &rrcgen.DRBToAddModCnAssociation{
			Present:    rrcgen.DRBToAddModCnAssociationPresentSdapConfig,
			SdapConfig: sdap,
		},
		DrbIdentity: rrcgen.DRBIdentity(int64(d.DrbID)),
		PdcpConfig:  drbPDCPConfig(d),
	}
	return drb
}

// drbPDCPConfig builds the per-DRB PDCP config: discardTimer, SN sizes,
// and headerCompression = notUsed (ROHC left unconfigured; the O-CU-UP
// ROHC compressor is negotiated separately). TS 38.331 §6.3.2
// PDCP-Config.
func drbPDCPConfig(d DRBParams) *rrcgen.PDCPConfig {
	discard := d.DiscardTimer
	// TS 38.331 "pdcp-SN-SizeUL ENUMERATED {len12bits, len18bits}" and
	// the same for pdcp-SN-SizeDL: len12bits is member 0 and len18bits
	// member 1. The enumerant positions are the specification's; WHICH
	// of the two a bearer uses is the deployment's, and arrives as
	// DRBParams.PdcpSN18.
	const (
		pdcpSNSizeLen12 = 0
		pdcpSNSizeLen18 = 1
	)
	sn := int64(pdcpSNSizeLen12)
	if d.PdcpSN18 {
		sn = pdcpSNSizeLen18
	}
	// TS 38.331 "integrityProtection ENUMERATED { enabled } OPTIONAL":
	// the only enumerant is index 0; absent means not configured.
	const pdcpIntegrityEnabled = int64(0)
	var integrity *int64
	if d.IntegrityProtection {
		enabled := pdcpIntegrityEnabled
		integrity = &enabled
	}
	cfg := &rrcgen.PDCPConfig{}
	cfg.Drb = &struct {
		DiscardTimer         *int64 `aper:"valueLB:0,valueUB:15,optional"`
		PdcpSNSizeUL         *int64 `aper:"valueLB:0,valueUB:1,optional"`
		PdcpSNSizeDL         *int64 `aper:"valueLB:0,valueUB:1,optional"`
		HeaderCompression    rrcgen.PDCPConfigDrbHeaderCompression
		IntegrityProtection  *int64 `aper:"valueLB:0,valueUB:0,optional"`
		StatusReportRequired *int64 `aper:"valueLB:0,valueUB:0,optional"`
		OutOfOrderDelivery   *int64 `aper:"valueLB:0,valueUB:0,optional"`
	}{
		DiscardTimer: &discard,
		PdcpSNSizeUL: &sn,
		PdcpSNSizeDL: &sn,
		HeaderCompression: rrcgen.PDCPConfigDrbHeaderCompression{
			Present: rrcgen.PDCPConfigDrbHeaderCompressionPresentNotUsed,
			NotUsed: &struct{}{},
		},
		IntegrityProtection: integrity,
	}
	return cfg
}
