// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"fmt"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

// CauseGroup mirrors the four CHOICE alternatives of Cause (TS 38.473
// §9.3.1.2). The DU emits typed values from these groups when it
// originates Cause-bearing PDUs (Reset, ErrorIndication, ContextRelease
// Request, ContextModificationRequired, …).
type CauseGroup uint8

const (
	CauseGroupNothing CauseGroup = iota
	CauseGroupRadio
	CauseGroupTransport
	CauseGroupProtocol
	CauseGroupMisc
)

// Cause is the package-internal Cause representation. Decoders fill
// Group + the matching numeric field; encoders translate back into
// the asn1go-generated Cause CHOICE.
type Cause struct {
	Group CauseGroup
	Code  int64
}

// String renders a Cause for log output.
func (c Cause) String() string {
	switch c.Group {
	case CauseGroupRadio:
		return fmt.Sprintf("radio(%d)", c.Code)
	case CauseGroupTransport:
		return fmt.Sprintf("transport(%d)", c.Code)
	case CauseGroupProtocol:
		return fmt.Sprintf("protocol(%d)", c.Code)
	case CauseGroupMisc:
		return fmt.Sprintf("misc(%d)", c.Code)
	}
	return "unknown-cause"
}

// CauseUnspecified is the catch-all cause used when no more specific
// classification is available.
func CauseUnspecified() Cause {
	return Cause{
		Group: CauseGroupMisc,
		Code:  int64(f1apgen.CauseMisc_Unspecified),
	}
}

// CauseRLFailureRLC: TS 38.473, "RL Failure-RLC", the radio link failed
// on reaching the maximum number of ARQ retransmissions.
func CauseRLFailureRLC() Cause { return CauseRadio(int64(f1apgen.CauseRadioNetwork_RlFailureRlc)) }

// CauseRLFailureOthers: TS 38.473, "The action is due to an RL failure
// caused by other radio link failures than exceeding the maximum number
// of ARQ retransmissions" - the scheduler stopped hearing the UE.
func CauseRLFailureOthers() Cause {
	return CauseRadio(int64(f1apgen.CauseRadioNetwork_RlFailureOthers))
}

// CauseRadio constructs a CauseGroupRadio Cause.
func CauseRadio(code int64) Cause { return Cause{Group: CauseGroupRadio, Code: code} }

// CauseTransport constructs a CauseGroupTransport Cause.
func CauseTransport(code int64) Cause { return Cause{Group: CauseGroupTransport, Code: code} }

// CauseProtocol constructs a CauseGroupProtocol Cause.
func CauseProtocol(code int64) Cause { return Cause{Group: CauseGroupProtocol, Code: code} }

// CauseMisc constructs a CauseGroupMisc Cause.
func CauseMisc(code int64) Cause { return Cause{Group: CauseGroupMisc, Code: code} }

func encodeCause(c Cause) f1apgen.Cause {
	out := f1apgen.Cause{}
	switch c.Group {
	case CauseGroupRadio:
		v := f1apgen.CauseRadioNetwork(c.Code)
		out.Present = f1apgen.CausePresentRadioNetwork
		out.RadioNetwork = &v
	case CauseGroupTransport:
		v := f1apgen.CauseTransport(c.Code)
		out.Present = f1apgen.CausePresentTransport
		out.Transport = &v
	case CauseGroupProtocol:
		v := f1apgen.CauseProtocol(c.Code)
		out.Present = f1apgen.CausePresentProtocol
		out.Protocol = &v
	case CauseGroupMisc:
		v := f1apgen.CauseMisc(c.Code)
		out.Present = f1apgen.CausePresentMisc
		out.Misc = &v
	default:
		v := f1apgen.CauseMisc(f1apgen.CauseMisc_Unspecified)
		out.Present = f1apgen.CausePresentMisc
		out.Misc = &v
	}
	return out
}

func decodeCause(in *f1apgen.Cause) Cause {
	if in == nil {
		return Cause{}
	}
	switch in.Present {
	case f1apgen.CausePresentRadioNetwork:
		if in.RadioNetwork != nil {
			return CauseRadio(int64(*in.RadioNetwork))
		}
	case f1apgen.CausePresentTransport:
		if in.Transport != nil {
			return CauseTransport(int64(*in.Transport))
		}
	case f1apgen.CausePresentProtocol:
		if in.Protocol != nil {
			return CauseProtocol(int64(*in.Protocol))
		}
	case f1apgen.CausePresentMisc:
		if in.Misc != nil {
			return CauseMisc(int64(*in.Misc))
		}
	}
	return Cause{}
}
