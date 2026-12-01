// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"errors"
	"fmt"
)

const (
	DRBRLCModeAM              = "am"
	DRBRLCModeUMBidirectional = "um_bidirectional"
)

// DRBRLCPolicy owns every DU-side RLC parameter needed when F1 requests a
// DRB. TS 38.473 v19.3.0 clause 9.3.1.27 makes the RLC Mode IE authoritative
// for the selected profile. TS 38.322 v19.3.0 clause 5.1.1 requires the RLC
// entity to be established when upper layers request establishment. The
// specifications define the valid value domains, but they do not choose the
// deployment values below; consequently every value is mandatory local
// configuration and there is no compiled profile or fallback.
type DRBRLCPolicy struct {
	AM              *DRBRLCAMProfile `yaml:"am"`
	UMBidirectional *DRBRLCUMProfile `yaml:"um_bidirectional"`
}

type DRBRLCAMProfile struct {
	SNFieldLength     *uint8  `yaml:"sn_field_length"`
	TReassemblyMS     *uint32 `yaml:"t_reassembly_ms"`
	TPollRetransmitMS *uint32 `yaml:"t_poll_retransmit_ms"`
	TStatusProhibitMS *uint32 `yaml:"t_status_prohibit_ms"`
	PollPDU           *uint32 `yaml:"poll_pdu"`
	PollByteBytes     *uint32 `yaml:"poll_byte_bytes"`
	MaxRetxThreshold  *uint32 `yaml:"max_retx_threshold"`
}

type DRBRLCUMProfile struct {
	SNFieldLength *uint8  `yaml:"sn_field_length"`
	TReassemblyMS *uint32 `yaml:"t_reassembly_ms"`
}

type DRBRLCResolved struct {
	Mode              string
	SNFieldLength     uint8
	TReassemblyMS     uint32
	TPollRetransmitMS uint32
	TStatusProhibitMS uint32
	PollPDU           uint32
	PollByteBytes     uint32
	MaxRetxThreshold  uint32
}

func (p DRBRLCPolicy) Validate() error {
	var problems []error
	if p.AM == nil {
		problems = append(problems, errors.New("am is required"))
	} else {
		problems = append(problems, p.AM.validate()...)
	}
	if p.UMBidirectional == nil {
		problems = append(problems, errors.New("um_bidirectional is required"))
	} else {
		problems = append(problems, p.UMBidirectional.validate()...)
	}
	return errors.Join(problems...)
}

func (p DRBRLCAMProfile) validate() []error {
	var out []error
	require := func(ok bool, msg string) {
		if !ok {
			out = append(out, errors.New("am."+msg))
		}
	}
	require(p.SNFieldLength != nil, "sn_field_length is required")
	require(p.TReassemblyMS != nil, "t_reassembly_ms is required")
	require(p.TPollRetransmitMS != nil, "t_poll_retransmit_ms is required")
	require(p.TStatusProhibitMS != nil, "t_status_prohibit_ms is required")
	require(p.PollPDU != nil, "poll_pdu is required")
	require(p.PollByteBytes != nil, "poll_byte_bytes is required")
	require(p.MaxRetxThreshold != nil, "max_retx_threshold is required")
	if p.SNFieldLength != nil {
		require(*p.SNFieldLength == 12 || *p.SNFieldLength == 18,
			"sn_field_length must be 12 or 18")
	}
	if p.TReassemblyMS != nil {
		require(validTReassembly(*p.TReassemblyMS), "t_reassembly_ms is not a TS 38.331 value")
	}
	if p.TPollRetransmitMS != nil {
		require(validTPollRetransmit(*p.TPollRetransmitMS), "t_poll_retransmit_ms is not a TS 38.331 value")
	}
	if p.TStatusProhibitMS != nil {
		require(validTStatusProhibit(*p.TStatusProhibitMS), "t_status_prohibit_ms is not a TS 38.331 value")
	}
	if p.PollPDU != nil {
		require(validPollPDU(*p.PollPDU), "poll_pdu is not a TS 38.331 value (zero represents infinity)")
	}
	if p.PollByteBytes != nil {
		require(validPollByte(*p.PollByteBytes), "poll_byte_bytes is not a TS 38.331 value (zero represents infinity)")
	}
	if p.MaxRetxThreshold != nil {
		require(drbRLCOneOf(*p.MaxRetxThreshold, 1, 2, 3, 4, 6, 8, 16, 32),
			"max_retx_threshold must be one of 1,2,3,4,6,8,16,32")
	}
	return out
}

func (p DRBRLCUMProfile) validate() []error {
	var out []error
	if p.SNFieldLength == nil {
		out = append(out, errors.New("um_bidirectional.sn_field_length is required"))
	} else if *p.SNFieldLength != 6 && *p.SNFieldLength != 12 {
		out = append(out, errors.New("um_bidirectional.sn_field_length must be 6 or 12"))
	}
	if p.TReassemblyMS == nil {
		out = append(out, errors.New("um_bidirectional.t_reassembly_ms is required"))
	} else if !validTReassembly(*p.TReassemblyMS) {
		out = append(out, errors.New("um_bidirectional.t_reassembly_ms is not a TS 38.331 value"))
	}
	return out
}

func (p DRBRLCPolicy) Resolve(mode string) (DRBRLCResolved, error) {
	if err := p.Validate(); err != nil {
		return DRBRLCResolved{}, err
	}
	switch mode {
	case DRBRLCModeAM:
		v := p.AM
		return DRBRLCResolved{
			Mode: mode, SNFieldLength: *v.SNFieldLength,
			TReassemblyMS: *v.TReassemblyMS, TPollRetransmitMS: *v.TPollRetransmitMS,
			TStatusProhibitMS: *v.TStatusProhibitMS, PollPDU: *v.PollPDU,
			PollByteBytes: *v.PollByteBytes, MaxRetxThreshold: *v.MaxRetxThreshold,
		}, nil
	case DRBRLCModeUMBidirectional:
		v := p.UMBidirectional
		return DRBRLCResolved{Mode: mode, SNFieldLength: *v.SNFieldLength, TReassemblyMS: *v.TReassemblyMS}, nil
	default:
		return DRBRLCResolved{}, fmt.Errorf("unsupported F1 RLC mode %q", mode)
	}
}

func validTReassembly(v uint32) bool {
	return (v <= 100 && v%5 == 0) || (v >= 110 && v <= 200 && v%10 == 0)
}

func validTPollRetransmit(v uint32) bool {
	return (v >= 5 && v <= 250 && v%5 == 0) || drbRLCOneOf(v, 300, 350, 400, 450, 500, 800, 1000, 2000, 4000, 1, 2, 3, 4)
}

func validTStatusProhibit(v uint32) bool {
	return (v <= 250 && v%5 == 0) || drbRLCOneOf(v, 300, 350, 400, 450, 500, 800, 1000, 1200, 1600, 2000, 2400)
}

func validPollPDU(v uint32) bool {
	return v == 0 || drbRLCOneOf(v, 4, 8, 16, 32, 64, 128, 256, 512, 1024, 2048,
		4096, 6144, 8192, 12288, 16384, 20480, 24576, 28672, 32768, 40960,
		49152, 57344, 65536)
}

func validPollByte(v uint32) bool {
	return v == 0 || drbRLCOneOf(v, 1000, 2000, 5000, 8000, 10000, 15000, 25000,
		50000, 75000, 100000, 125000, 250000, 375000, 500000, 750000,
		1000000, 1250000, 1500000, 2000000, 3000000, 4000000, 4500000,
		5000000, 5500000, 6000000, 6500000, 7000000, 7500000, 8000000,
		9000000, 10000000, 11000000, 12000000, 13000000, 14000000,
		15000000, 16000000, 17000000, 18000000, 20000000, 25000000,
		30000000, 40000000)
}

func drbRLCOneOf[T comparable](got T, values ...T) bool {
	for _, value := range values {
		if got == value {
			return true
		}
	}
	return false
}
