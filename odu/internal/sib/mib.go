// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sib

import (
	"fmt"
	"strings"

	"github.com/makemytechnology/asn1go/pkg/runtime"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

// MIBConfig parameterises the cell's MIB (TS 38.331 §6.2.2). The
// systemFrameNumber field is left zero in the generated template: its six
// MSBs change every 16 frames, so the broadcaster splices them into UPER
// byte 0 per emission (bits 6..1; bit 7 is the BCCH-BCH CHOICE, bit 0 the
// subCarrierSpacingCommon flag).
//
// These are the RESOLVED values, and there is no constructor that
// invents any of them: the only way to obtain a MIBConfig with content
// is MIBFromParams, from the deployment's configuration. A default here
// would be a value the cell broadcasts that nobody chose, and at
// runtime it would be indistinguishable from one that somebody did.
type MIBConfig struct {
	SCSCommon            int64 // 0 = scs15or60, 1 = scs30or120
	SSBSubcarrierOffset  int64
	DMRSTypeAPosition    int64 // 0 = pos2, 1 = pos3
	Coreset0Index        int64 // pdcch-ConfigSIB1.controlResourceSetZero
	SearchSpace0         int64 // pdcch-ConfigSIB1.searchSpaceZero
	CellBarred           int64 // 0 = barred, 1 = notBarred
	IntraFreqReselection int64 // 0 = allowed, 1 = notAllowed
}

// MIBFromParams resolves the deployment's configuration into the values
// the MIB carries, and fails naming every one the deployment left out.
//
// Failing is the point. A UE reads the MIB before SIB1 exists to it, so
// an unconfigured value does not degrade the cell, it makes the cell
// undiscoverable — and a built-in default hides that until a UE that
// nobody is watching walks past. Refusing to bring the cell up names
// the missing key while somebody is still reading the log.
func MIBFromParams(c config.MIBParams) (MIBConfig, error) {
	if miss := c.Missing(); len(miss) > 0 {
		return MIBConfig{}, fmt.Errorf(
			"MIB is not configured: %s (the MIB has no built-in default; a "+
				"value the cell broadcasts must be one an operator chose)",
			strings.Join(miss, ", "))
	}
	return MIBConfig{
		SCSCommon:            int64(*c.SCSCommon),
		SSBSubcarrierOffset:  int64(*c.SSBSubcarrierOffset),
		DMRSTypeAPosition:    int64(*c.DMRSTypeAPosition),
		Coreset0Index:        int64(*c.Coreset0Index),
		SearchSpace0:         int64(*c.SearchSpace0),
		CellBarred:           int64(*c.CellBarred),
		IntraFreqReselection: int64(*c.IntraFreqReselection),
	}, nil
}

// MIBSFNCount is the number of distinct MIB encodings across the SFN
// space: systemFrameNumber carries the six MSBs of the 10-bit SFN
// (TS 38.331 §6.2.2), so the MIB content repeats every 16 frames and
// takes exactly 2^6 = 64 distinct values.
const MIBSFNCount = 64

// BuildMIBForSFN encodes the BCCH-BCH-Message MIB for a given system
// frame number via the generated ASN.1 codec and returns the 3 UPER
// bytes. systemFrameNumber is set to the six MSBs of sfn (sfn>>4); the
// PBCH transport supplies the four LSBs. Every byte is produced by
// MarshalUPER — there is no hand-encoding or bit-splicing. (OAI's nFAPI
// carries the result as the SSB bchPayload u32, packed little-endian:
// byte0 | byte1<<8 | byte2<<16.)
func BuildMIBForSFN(cfg MIBConfig, sfn uint16) ([]byte, error) {
	mib := mibValue(cfg, sfn)
	m := rrcgen.BCCHBCHMessage{
		Message: rrcgen.BCCHBCHMessageType{
			Present: rrcgen.BCCHBCHMessageTypePresentMib,
			Mib:     &mib,
		},
	}
	raw, err := m.MarshalUPER()
	if err != nil {
		return nil, err
	}
	if len(raw) != 3 {
		return nil, fmt.Errorf("MIB encoded to %d bytes, want 3", len(raw))
	}
	return raw, nil
}

// mibValue is the MIB IE (TS 38.331 clause 6.2.2) for one SFN.
func mibValue(cfg MIBConfig, sfn uint16) rrcgen.MIB {
	// systemFrameNumber = 6 MSBs of the SFN, MSB-aligned in the byte
	// (BIT STRING SIZE(6)): the value occupies the top six bits.
	sfnMSB := byte((sfn>>4)&0x3f) << 2
	return rrcgen.MIB{
		SystemFrameNumber:       runtime.BitString{Bytes: []byte{sfnMSB}, BitLength: 6},
		SubCarrierSpacingCommon: cfg.SCSCommon,
		SsbSubcarrierOffset:     cfg.SSBSubcarrierOffset,
		DmrsTypeAPosition:       cfg.DMRSTypeAPosition,
		PdcchConfigSIB1: rrcgen.PDCCHConfigSIB1{
			ControlResourceSetZero: rrcgen.ControlResourceSetZero(cfg.Coreset0Index),
			SearchSpaceZero:        rrcgen.SearchSpaceZero(cfg.SearchSpace0),
		},
		CellBarred:           cfg.CellBarred,
		IntraFreqReselection: cfg.IntraFreqReselection,
		Spare:                runtime.BitString{Bytes: []byte{0}, BitLength: 1},
	}
}

// BuildMIB encodes the MIB with systemFrameNumber 0 (kept for callers
// and tests that want the SFN-0 encoding). Prefer BuildMIBTable.
func BuildMIB(cfg MIBConfig) ([]byte, error) { return BuildMIBForSFN(cfg, 0) }

// BuildMIBIE returns the UPER encoding of the bare MIB IE with
// systemFrameNumber 0: what F1AP gNB-DU System Information carries
// (TS 38.473 clause 9.3.1 "MIB message: Includes the MIB message, as
// defined in subclause 6.2.2 in TS 38.331"; clause 6.2.2 defines MIB, the
// BCCH-BCH-Message container is clause 6.2.1). The SFN bits are the
// PBCH's, not the CU's: they are zero here.
func BuildMIBIE(cfg MIBConfig) ([]byte, error) {
	mib := mibValue(cfg, 0)
	return mib.MarshalUPER()
}

// BuildMIBTable returns the 64 codec-generated MIB encodings, one per
// distinct systemFrameNumber value, flattened as 64*3 bytes (entry i =
// bytes[i*3 : i*3+3] is the MIB whose six SFN MSBs equal i). The O-DU
// scheduler indexes this by (tx_sfn>>4)&0x3f at emission time, so the
// broadcast MIB always carries the live SFN with no runtime encoding or
// hand-splicing on the fast path.
func BuildMIBTable(cfg MIBConfig) ([]byte, error) {
	out := make([]byte, 0, MIBSFNCount*3)
	for i := 0; i < MIBSFNCount; i++ {
		raw, err := BuildMIBForSFN(cfg, uint16(i)<<4)
		if err != nil {
			return nil, fmt.Errorf("MIB table entry %d: %w", i, err)
		}
		out = append(out, raw...)
	}
	return out, nil
}
