// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrc

import (
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// TS 38.331 §5.3.5.13.3 Conditional Reconfiguration encoding.
//
// Builds an RRCReconfiguration carrying a ConditionalReconfiguration
// R16 IE with N candidate cells, each addressed by CondReconfigId
// and embedding the candidate's per-UE RRC config OCTET STRING the
// CHO Manager staged from XnAP HandoverRequestAck.
//
// Spec reference: TS 38.331 v19.3.0 §5.3.5.13 Conditional
// Reconfiguration + §6.3.2 CondReconfigToAddModR16 ASN.1.
//
// The encoder skips the higher-level CHOICE wrappers
// (CriticalExtensions, c1, rrcReconfiguration) because the local
// codec runtime doesn't round-trip raw `interface{}` CHOICE fields
// (see ocu/internal/e2sm/kpm/asn1.go for the same convention) —
// the receiver decodes the per-Format struct directly.

// CHOCandidateConfig is the one-per-candidate input the encoder
// needs. CondReconfigID maps to TS 38.331 §6.3.2 CondReconfigIdR16
// (1..8); RRCConfig is the candidate's RRC config payload returned
// from the target via XnAP HandoverRequestAcknowledge.
type CHOCandidateConfig struct {
	CondReconfigID uint8  // 1..8 per spec
	RRCConfig      []byte // opaque per-target RRC config
	// ExecutionCond is condExecutionCond-r16: the measId(s) (one or two,
	// TS 38.331 6.3.2 CondReconfigToAddMod-r16) whose CondTriggerConfig
	// the UE evaluates for this candidate; empty sends none.
	ExecutionCond []uint8
}

// EncodeCHOReconfiguration builds the §5.3.5.13.3 RRCReconfiguration
// (Format-1 IE set, with the V1610 extension carrying the
// ConditionalReconfigurationR16 IE).
//
// Returns the encoded UPER bytes ready to ship via F1AP DL RRC
// Message Transfer. Returns an error if no candidates are supplied
// (spec violates sizeLB:1) or if any CondReconfigID is out of
// range (1..8).
func (l *StandardLayer) EncodeCHOReconfiguration(ueID uint32, candidates []CHOCandidateConfig) ([]byte, error) {
	if len(candidates) == 0 {
		return nil, errNoCandidates
	}
	addList := make(rrcgen.CondReconfigToAddModListR16, 0, len(candidates))
	for _, c := range candidates {
		if c.CondReconfigID < 1 || c.CondReconfigID > 8 {
			return nil, errCondIDOutOfRange
		}
		item := rrcgen.CondReconfigToAddModR16{
			CondReconfigIdR16:  rrcgen.CondReconfigIdR16(int64(c.CondReconfigID)),
			CondRRCReconfigR16: append([]byte(nil), c.RRCConfig...),
		}
		if n := len(c.ExecutionCond); n > 0 {
			if n > 2 {
				return nil, errExecCondCount
			}
			ids := make([]rrcgen.MeasId, 0, n)
			for _, id := range c.ExecutionCond {
				if id < 1 || id > 64 {
					return nil, errExecCondMeasID
				}
				ids = append(ids, rrcgen.MeasId(int64(id)))
			}
			item.CondExecutionCondR16 = ids
		}
		addList = append(addList, item)
	}
	condReconfig := &rrcgen.ConditionalReconfigurationR16{
		CondReconfigToAddModListR16: &addList,
	}
	// Build the nested IE chain. We emit RRCReconfigurationV1610IEs
	// directly (no CHOICE wrapper) — same Format-1-only convention
	// as the KPM ASN.1 path.
	v1610 := &rrcgen.RRCReconfigurationV1610IEs{
		ConditionalReconfigurationR16: condReconfig,
	}
	return v1610.MarshalUPER()
}

// DecodeCHOReconfiguration is the inverse of
// EncodeCHOReconfiguration — used by tests + the RIC-side helper
// to confirm round-trip integrity.
func DecodeCHOReconfiguration(enc []byte) ([]CHOCandidateConfig, error) {
	v1610 := &rrcgen.RRCReconfigurationV1610IEs{}
	if err := v1610.UnmarshalUPER(enc); err != nil {
		return nil, err
	}
	if v1610.ConditionalReconfigurationR16 == nil ||
		v1610.ConditionalReconfigurationR16.CondReconfigToAddModListR16 == nil {
		return nil, nil
	}
	list := *v1610.ConditionalReconfigurationR16.CondReconfigToAddModListR16
	out := make([]CHOCandidateConfig, 0, len(list))
	for _, item := range list {
		c := CHOCandidateConfig{
			CondReconfigID: uint8(int64(item.CondReconfigIdR16)),
			RRCConfig:      append([]byte(nil), item.CondRRCReconfigR16...),
		}
		for _, id := range item.CondExecutionCondR16 {
			c.ExecutionCond = append(c.ExecutionCond, uint8(int64(id)))
		}
		out = append(out, c)
	}
	return out, nil
}

// EncodeMeasConfigReconfiguration is the RRCReconfiguration IE set that
// carries a MeasConfig alone (TS 38.331 6.2.2 RRCReconfiguration-IEs
// measConfig) - the execution condition of a conditional handover goes to
// the UE in it, ahead of the ConditionalReconfiguration whose candidates
// name its measId. Same IEs-only convention as EncodeCHOReconfiguration.
func (l *StandardLayer) EncodeMeasConfigReconfiguration(ueID uint32, mc *rrcgen.MeasConfig) ([]byte, error) {
	if mc == nil {
		return nil, errNoMeasConfig
	}
	ies := &rrcgen.RRCReconfigurationIEs{MeasConfig: mc}
	return ies.MarshalUPER()
}

var (
	errNoCandidates     = condReconfigError("rrc: no CHO candidates supplied")
	errCondIDOutOfRange = condReconfigError("rrc: CondReconfigID must be in [1, 8]")
	errExecCondCount    = condReconfigError("rrc: condExecutionCond names at most two measIds")
	errExecCondMeasID   = condReconfigError("rrc: condExecutionCond measId must be in [1, 64]")
	errNoMeasConfig     = condReconfigError("rrc: no MeasConfig supplied")
)

type condReconfigError string

func (e condReconfigError) Error() string { return string(e) }
