// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package config

// Who owns each value in the MIB.
//
// The MIB has eight fields and this accounts for all eight, because the
// question the registry answers ("who may set this?") has no useful
// answer for six of them if the other two are left out.
//
// Registered here rather than in ownership.go so the MIB's classi-
// fication travels with the MIB's schema: a value added to MIBParams
// with no entry here is a value with no declared owner, which is how a
// second copy comes to exist.
//
// scs_common is deliberately ABSENT: it is already registered in
// ownership.go as SMO-owned (NRM SsbSubCarrierSpacing) because the PHY
// and SIB1 consume it too. Registering it again would be two answers to
// one question — cfgowner.Validate rejects the duplicate, which is the
// registry proving the point rather than being trusted about it.
func init() {
	Registry = append(Registry,
		// ---- Local: the NRM models none of these -------------------
		// Checked against the generated NRM (codecs/gen/o1/
		// o1-data-models): NRCellDU carries ssbSubCarrierSpacing,
		// ssbOffset, the ARFCNs and the bandwidths, and carries NOTHING
		// for kSSB, the DM-RS type-A position, CORESET#0, search
		// space #0, cell barring or intra-frequency reselection. An
		// SMO has no attribute to write, so these are the local file's.
		Param{Name: "ssb_subcarrier_offset", Owner: OwnerLocal,
			Why: "MIB ssb-SubcarrierOffset = kSSB (38.331 6.2.2); the NRM " +
				"models ssbOffset (offsetToPointA), not kSSB"},
		Param{Name: "dmrs_type_a_position", Owner: OwnerLocal,
			Why: "MIB dmrs-TypeA-Position (38.331 6.2.2); not an NRM attribute"},
		Param{Name: "coreset0_index", Owner: OwnerLocal,
			Why: "pdcch-ConfigSIB1 controlResourceSetZero (38.331 6.2.2), a row " +
				"of 38.213 Tables 13-0..13-10; the NRM does not model the " +
				"CORESET layout"},
		Param{Name: "search_space0", Owner: OwnerLocal,
			Why: "pdcch-ConfigSIB1 searchSpaceZero (38.331 6.2.2), a row of " +
				"38.213 Tables 13-11..13-15; not an NRM attribute"},
		Param{Name: "cell_barred", Owner: OwnerLocal,
			Why: "MIB cellBarred (38.331 6.2.2); the NRM models " +
				"administrativeState, which is not the barring a UE reads"},
		Param{Name: "intra_freq_reselection", Owner: OwnerLocal,
			Why: "MIB intraFreqReselection (38.331 6.2.2); not an NRM attribute"},

		// ---- Derived: nothing may set these ------------------------
		Param{Name: "system_frame_number", Owner: OwnerDerived,
			Why: "the six MSBs of the live SFN; the four LSBs travel in the " +
				"PBCH transport block, outside the MIB encoding (38.331 6.2.2)"},
		Param{Name: "spare", Owner: OwnerDerived,
			Why: "a spare BIT STRING (SIZE (1)) in the MIB; 38.331 6.2.2 leaves " +
				"nothing for a deployment to put in it"},
	)
}
