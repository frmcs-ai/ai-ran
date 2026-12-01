// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDRBRLCPolicyPreservesExplicitInfinity(t *testing.T) {
	const data = `am:
  sn_field_length: 18
  t_reassembly_ms: 80
  t_poll_retransmit_ms: 80
  t_status_prohibit_ms: 0
  poll_pdu: 0
  poll_byte_bytes: 0
  max_retx_threshold: 8
um_bidirectional:
  sn_field_length: 12
  t_reassembly_ms: 40
`
	var got DRBRLCPolicy
	if err := yaml.Unmarshal([]byte(data), &got); err != nil {
		t.Fatal(err)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("explicit infinity profile rejected: %v", err)
	}
	if got.AM.PollPDU == nil || *got.AM.PollPDU != 0 ||
		got.AM.PollByteBytes == nil || *got.AM.PollByteBytes != 0 {
		t.Fatalf("explicit infinity presence lost: %#v", got.AM)
	}
}

func TestDRBRLCPolicyRequiresEveryProfileAndLeaf(t *testing.T) {
	tests := []struct {
		name string
		drop func(*DRBRLCPolicy)
		want string
	}{
		{"AM profile", func(p *DRBRLCPolicy) { p.AM = nil }, "am is required"},
		{"UM profile", func(p *DRBRLCPolicy) { p.UMBidirectional = nil }, "um_bidirectional is required"},
		{"AM SN", func(p *DRBRLCPolicy) { p.AM.SNFieldLength = nil }, "am.sn_field_length is required"},
		{"AM timer", func(p *DRBRLCPolicy) { p.AM.TPollRetransmitMS = nil }, "am.t_poll_retransmit_ms is required"},
		{"AM infinity", func(p *DRBRLCPolicy) { p.AM.PollByteBytes = nil }, "am.poll_byte_bytes is required"},
		{"UM timer", func(p *DRBRLCPolicy) { p.UMBidirectional.TReassemblyMS = nil }, "um_bidirectional.t_reassembly_ms is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := validDRBRLCPolicy()
			tt.drop(&p)
			if err := p.Validate(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestDRBRLCPolicyRejectsValuesOutsideLocalSpecDomains(t *testing.T) {
	tests := []struct {
		name string
		edit func(*DRBRLCPolicy)
		want string
	}{
		{"AM SN", func(p *DRBRLCPolicy) { p.AM.SNFieldLength = u8ptr(6) }, "must be 12 or 18"},
		{"UM SN", func(p *DRBRLCPolicy) { p.UMBidirectional.SNFieldLength = u8ptr(18) }, "must be 6 or 12"},
		{"reassembly", func(p *DRBRLCPolicy) { p.AM.TReassemblyMS = u32ptr(81) }, "t_reassembly_ms"},
		{"poll PDU", func(p *DRBRLCPolicy) { p.AM.PollPDU = u32ptr(63) }, "poll_pdu"},
		{"poll byte", func(p *DRBRLCPolicy) { p.AM.PollByteBytes = u32ptr(124000) }, "poll_byte_bytes"},
		{"max retx", func(p *DRBRLCPolicy) { p.AM.MaxRetxThreshold = u32ptr(7) }, "max_retx_threshold"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := validDRBRLCPolicy()
			tt.edit(&p)
			if err := p.Validate(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestDRBRLCPolicyResolveAndRejectUnsupportedMode(t *testing.T) {
	p := validDRBRLCPolicy()
	am, err := p.Resolve(DRBRLCModeAM)
	if err != nil {
		t.Fatal(err)
	}
	if am.SNFieldLength != 18 || am.TReassemblyMS != 80 || am.PollByteBytes != 125000 {
		t.Fatalf("AM resolve = %#v", am)
	}
	um, err := p.Resolve(DRBRLCModeUMBidirectional)
	if err != nil {
		t.Fatal(err)
	}
	if um.SNFieldLength != 12 || um.TReassemblyMS != 40 || um.PollPDU != 0 {
		t.Fatalf("UM resolve = %#v", um)
	}
	if _, err := p.Resolve("um_unidirectional_ul"); err == nil {
		t.Fatal("unsupported unidirectional mode accepted")
	}
}

func validDRBRLCPolicy() DRBRLCPolicy {
	return DRBRLCPolicy{
		AM: &DRBRLCAMProfile{
			SNFieldLength: u8ptr(18), TReassemblyMS: u32ptr(80),
			TPollRetransmitMS: u32ptr(80), TStatusProhibitMS: u32ptr(10),
			PollPDU: u32ptr(64), PollByteBytes: u32ptr(125000),
			MaxRetxThreshold: u32ptr(8),
		},
		UMBidirectional: &DRBRLCUMProfile{
			SNFieldLength: u8ptr(12), TReassemblyMS: u32ptr(40),
		},
	}
}
