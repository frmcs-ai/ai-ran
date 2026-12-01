// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// TEST-ONLY reference fixture. This is the whole of what is left of the
// operator-owned values that once sat as literals in the production
// RRCSetup builder, plus a dumper that can regenerate reference YAML.
//
// The point of the exercise was that a value in Go is a value with no
// owner: nothing distinguishes "3GPP fixes this", "this is computed" and
// "nobody ever gave the operator a way to set it", and the third is what
// silently reconfigured the PHY while the UE was still told the
// reference value. rrcsetup.go now holds none of them --
// RRCSetupConfigFrom reads every one from `rrc_dedicated:` and refuses
// to build when one is absent.
//
// The values are transcribed here ONCE, mechanically, and emitted as
// YAML, so the shipped file is generated from the code it replaces
// rather than retyped from it: nobody has to be trusted to have copied
// every value correctly, and TestBuildRRCSetupReproducesReference proves
// the block still produces the byte-exact Msg4 the rig validated.
//
// Production code can only enter through RRCSetupConfigFrom and its
// explicit `rrc_dedicated:` input. Keeping the reference values in a
// _test.go file makes that boundary enforceable at compile time: the
// running O-DU cannot import or call this profile.
package sib

import (
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

func u64(v uint64) *uint64 { return &v }

// referenceRRCDedicated is the reference deployment's `rrc_dedicated:`
// block.
//
// The values are the VENDOR REFERENCE gNB configuration's, not the ones
// this package used to default to. Where the reference has no equivalent
// for one of our parameters -- it models a different product and does
// not carry every IE we signal -- the previous value stands; the report
// accompanying this change lists which those are, so "no equivalent" is
// a recorded fact rather than an assumption.
//
// Comments that explain WHY a parameter exists live in
// config.RRCDedicatedConfig and config.Registry, where they survive this
// file. What is written here is only which value the reference chose.
func referenceRRCDedicated() config.RRCDedicatedConfig {
	return config.RRCDedicatedConfig{
		TransactionID: i64(1),

		// Identities. The reference names bwpId 0 and tagId 0; the rest
		// it does not model, so they keep the values this builder used.
		SchedulingRequestID:     i64(0),
		FirstActiveDLBWPId:      i64(0),
		FirstActiveULBWPId:      i64(0),
		TAGId:                   i64(0),
		Coreset1ID:              i64(1),
		PUCCHPathlossRefRSId:    i64(0),
		PUCCHP0Id:               i64(1),
		PUSCHPathlossRefRSId:    i64(0),
		SpatialRelationSSBIndex: i64(0),
		LCPLogicalChannelGroup:  i64(0),

		SRPRB:         i64(8),
		SRSym:         i64(13),
		SRNrofSymbols: i64(1),
		SRFormat:      i64(0),
		CSIFormat:     i64(2),
		CSIAddDMRS:    i64(0),
		CSIPi2BPSK:    i64(0),
		CSIOCCLength:  i64(0),
		CSIOCCIndex:   i64(0),
		SFIRNTI:           i64(0),
		SFIPeriodSlots:    i64(0),
		SFIOffsetSlots:    i64(0),
		SFIDCIPayloadBits: i64(0),
		SFICombinationIdx: i64(0),
		SROffsetSlots: i64(7),
		SRPeriodSlots: i64(40),

		// PRB 0 because OAI's format-2 receiver requires a starting PRB
		// that is a multiple of 4. The WIDTH is derived, not here.
		CSIPRB:         i64(0),
		CSIResources:   i64(2),
		CSIPRBStride:   i64(4),
		CSINrofSymbols: i64(1),
		// zeroDot15: index 1 of PUCCH-MaxCodeRate ::= ENUMERATED
		// {zeroDot08, zeroDot15, zeroDot25, zeroDot35, zeroDot45,
		// zeroDot60, zeroDot80}. For this 2x2 payload it derives three
		// PRBs, satisfying OAI nr_decode_pucch2's >1 PRB-symbol input.
		CSIMaxCodeRate:       i64(1),
		CSIReportPeriodSlots: i64(40),
		CSIReportOffsetSlots: i64(19),

		// Two downlink layers: a 2x2 cell.
		DLMaxLayers: i64(2),

		CSIRSNrofResources: i64(1),
		NrofSRConfigs:      i64(1),
		HARQACKBits:        i64(1),

		SRSSequenceID: i64(40),
		SRSCSRS:       i64(25),
		// ports2: two uplink antenna ports.
		SRSNrofPorts:              i64(1),
		SRSGroupOrSequenceHopping: i64(0),
		SRSUsage:                  i64(1),
		SRSAperiodicTrigger:       i64(1),
		SRSSlotOffset:             i64(6),
		SRSP0:                     i64(-80),

		Coreset1FreqDomain:                    u64(35183835217920),
		Coreset1Duration:                      i64(1),
		PDCCHDciFormats:                       i64(1),
		PrecoderGranularity:                   i64(0),
		SearchSpaceAL4Candidates:              i64(6),
		SS5AL2Candidates:                      i64(2),
		SS5AL4Candidates:                      i64(0),
		DedicatedSearchSpaceMonitoringSymbols: u64(8192),
		DedicatedSearchSpaceMonitoringSlots:   i64(0),
		DedicatedSearchSpaceMonitoringOffset:  i64(0),

		// RLC-AM for SRB1: ms40 poll retransmit, p32 poll PDU,
		// infinity poll byte, t32 max retransmissions, ms40 reassembly,
		// ms35 status prohibit, size12 sequence numbers.
		RLCTPollRetransmit:  i64(7),
		RLCPollPDU:          i64(3),
		RLCPollByte:         i64(43),
		RLCMaxRetxThreshold: i64(7),
		RLCTReassembly:      i64(8),
		RLCTStatusProhibit:  i64(7),
		RLCSNFieldLength:    i64(0),

		LCPPriority:           i64(1),
		LCPPrioritisedBitRate: i64(15),
		LCPBucketSizeDuration: i64(8),
		SRTransMax:            i64(4),
		PeriodicBSRTimer:      i64(1),
		RetxBSRTimer:          i64(3),
		// sf100 periodic, sf20 prohibit, dB3 power-factor change, real.
		PHRPeriodicTimer:       i64(3),
		PHRProhibitTimer:       i64(2),
		PHRTxPowerFactorChange: i64(1),
		PHRModeOtherCG:         i64(0),

		PDSCHHARQACKCodebook:        i64(1),
		PDSCHResourceAllocation:     i64(1),
		PDSCHBundleSize:             i64(1),
		RBGSize:                     i64(0),
		PDSCHNrofHARQProcesses:      i64(5),
		PDSCHDMRSAdditionalPosition: i64(1),
		PDSCHDMRSType:               i64(1),
		PDSCHDMRSMaxLength:          i64(1),

		PUCCHClosedLoopIndex: i64(0),
		PUCCHDeltaFFormat0:   i64(0),
		PUCCHDeltaFFormat2:   i64(0),
		PUCCHP0Value:         i64(0),

		PUSCHResourceAllocation: i64(1),
		PUSCHRBGSize:            i64(0),
		PUSCHCodebookSubset:     i64(2),
		PUSCHMaxRank:            i64(1),
		PUSCHTxConfig:           i64(0),
		// uci-OnPUSCH: the values TS 38.331 has the UE apply when an
		// index is absent (ACK "value 11", CSI "value 13"), scaling f1.
		UCIOnPUSCHScaling:        i64(3),
		BetaOffsetACKIndex1:      i64(11),
		BetaOffsetACKIndex2:      i64(11),
		BetaOffsetACKIndex3:      i64(11),
		BetaOffsetCSIPart1Index1: i64(13),
		BetaOffsetCSIPart1Index2: i64(13),
		BetaOffsetCSIPart2Index1: i64(13),
		BetaOffsetCSIPart2Index2: i64(13),
		PowerControlAlpha:        i64(7),
		PUCCHP0:                  i64(0),

		// A two-port CSI-RS: TS 38.211 Table 7.4.1.5.3-1 puts two ports
		// on a row the frequencyDomainAllocation CHOICE calls "other",
		// at density one with fd-CDM2. The four move together -- a port
		// count that does not match its row is a resource the UE cannot
		// find.
		CSIRSNrofPorts:            i64(1),
		CSICodebookMode:           i64(1),
		CSICodebookN1:             i64(1),
		CSICodebookN2:             i64(1),
		CSIRSCdmType:              i64(1),
		CSIRSFreqDomainRow:        i64(0),
		CSIRSFreqDomainBitmap:     u64(1),
		CSIRSDensity:              i64(2),
		CSIRSPowerControlOffset:   i64(0),
		CSIRSPowerControlOffsetSS: i64(1),
		CSIRSStartingRB:           i64(0),
		CSIRSNrofRBs:              i64(64),
		CSIRSSymbol:               i64(8),
		CSIRSPeriodSlots:          i64(40),
		CSIRSOffsetSlots:          i64(5),
		CSIRSScramblingID:         i64(0),

		CSIReportResourceType:          i64(2),
		CSITimeRestrictionChannel:      i64(0),
		CSITimeRestrictionInterference: i64(0),
		CSISubbandSize:                 i64(0),
		CSICQIFormatIndicator:          i64(0),
	}
}

// dumpRoot is the one-key document the block belongs to, so the emitted
// text is a fragment of the real configuration file and not a shape that
// only this function understands.
type dumpRoot struct {
	RRCDedicated config.RRCDedicatedConfig `yaml:"rrc_dedicated"`
}

// dumpRRCDedicatedConfigYAML renders the reference block as the
// `rrc_dedicated:` section of the gNB configuration file.
//
// Marshalled from the struct rather than printed from a list of names
// here: the yaml tags are the only statement of what each key is called,
// so a key cannot be emitted under a name the loader does not read, and
// a field added to the struct appears in the dump without anyone
// remembering to add it.
func dumpRRCDedicatedConfigYAML() string {
	b, err := yaml.Marshal(dumpRoot{RRCDedicated: referenceRRCDedicated()})
	if err != nil {
		// Marshalling a struct of int pointers cannot fail; if it did,
		// silently emitting an empty block would ship a gNB that refuses
		// to start with no clue why.
		panic(fmt.Sprintf("sib: marshalling the rrc_dedicated block: %v", err))
	}
	return "# Dedicated RRC configuration (TS 38.331): the Msg4 RRCSetup and\n" +
		"# the UE's CellGroupConfig. The values were seeded from a test-only fixture\n" +
		"# and are explicit deployment inputs here; every one must be present or the\n" +
		"# gNB refuses to start. See odu/internal/config/config_rrcded.go\n" +
		"# for field ownership and validation.\n" + string(b)
}
