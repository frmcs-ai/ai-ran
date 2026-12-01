// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package sib

import (
	"bytes"
	"testing"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// refSIB1 is the captured reference SIB1 BCCH-DL-SCH MAC PDU
// (odu/c/src/up/gnb_si_content.h gnb_sib1_mac_pdu) — encoded by the
// reference deployment, decoded live by the rfsim UE, and verified
// byte-identical to pycrate's canonical re-encoding (the trailing 3
// bytes are MAC padding). It is the decode ORACLE for the RRC codec:
// this test failing means a UPER conformance regression.
var refSIB1 = []byte{
	0x64, 0x80, 0x0a, 0x02, 0x08, 0x00, 0x80, 0x40, 0x00, 0x00, 0x40, 0x02,
	0xf1, 0x85, 0x3a, 0x90, 0x84, 0xd0, 0x56, 0x00, 0x00, 0x26, 0x96, 0x70,
	0xcb, 0x35, 0xfe, 0x05, 0xb8, 0x20, 0x10, 0x00, 0x00, 0x80, 0x41, 0xb8,
	0x40, 0x10, 0x00, 0x00, 0x80, 0x41, 0xb8, 0x60, 0x10, 0x00, 0x00, 0x80,
	0x40, 0x00, 0x61, 0x03, 0x48, 0x50, 0x36, 0x1c, 0x87, 0x4c, 0xc0, 0x00,
	0x20, 0x00, 0x02, 0x69, 0xc9, 0xce, 0x19, 0x66, 0x54, 0x62, 0x00, 0x1a,
	0xd4, 0xcd, 0x7d, 0xc9, 0xc0, 0x49, 0x38, 0xc6, 0xa9, 0x8d, 0x4c, 0x9c,
	0x2e, 0x00, 0x50, 0xe1, 0xd0, 0x08, 0x2c, 0x07, 0x60, 0x12, 0x23, 0x37,
	0xb1, 0x0c, 0x00, 0x00, 0x00,
}

// The captured real-network SIB1 must decode completely and re-encode
// byte-exact (modulo the MAC zero-padding tail). Finding the bugs this
// asserts against took four codec fixes: SEQUENCE OF named-INTEGER
// element constraints (PLMN digits), SetupRelease-as-CHOICE, UPER
// minimal-bit-field constrained integers, and the seqExt marker for
// inline extensible SEQUENCEs.
func TestReferenceSIB1RoundTrip(t *testing.T) {
	var m rrcgen.BCCHDLSCHMessage
	if err := m.UnmarshalUPER(refSIB1); err != nil {
		t.Fatalf("reference SIB1 decode: %v", err)
	}
	c1 := m.Message.C1
	if c1 == nil || c1.SystemInformationBlockType1 == nil {
		t.Fatal("not a SIB1")
	}
	s := c1.SystemInformationBlockType1

	// Spot-check decoded values against the pycrate ground truth.
	plmn := s.CellAccessRelatedInfo.PlmnIdentityInfoList[0].PlmnIdentityList[0]
	if plmn.Mcc == nil || len(*plmn.Mcc) != 3 || (*plmn.Mcc)[2] != 1 {
		t.Fatalf("MCC mismatch: %+v", plmn.Mcc)
	}
	scc := s.ServingCellConfigCommon
	if scc == nil || scc.UplinkConfigCommon == nil || scc.UplinkConfigCommon.InitialUplinkBWP.RachConfigCommon == nil {
		t.Fatal("uplink rach-ConfigCommon missing")
	}
	rach := scc.UplinkConfigCommon.InitialUplinkBWP.RachConfigCommon
	if rach.Present != rrcgen.SetupReleaseRACHConfigCommonPresentSetup || rach.Setup == nil {
		t.Fatal("rach-ConfigCommon not 'setup'")
	}
	if g := rach.Setup.RachConfigGeneric; g.PrachConfigurationIndex != 98 ||
		g.ZeroCorrelationZoneConfig != 13 || g.PreambleReceivedTargetPower != -96 {
		t.Fatalf("rach-ConfigGeneric mismatch: %+v", g)
	}
	pucch := scc.UplinkConfigCommon.InitialUplinkBWP.PucchConfigCommon
	if pucch == nil || pucch.Setup == nil || pucch.Setup.HoppingId == nil || *pucch.Setup.HoppingId != 40 {
		t.Fatal("pucch-ConfigCommon hoppingId != 40")
	}

	// Byte-exact re-encode (the wire bytes minus the MAC padding tail).
	re, err := m.MarshalUPER()
	if err != nil {
		t.Fatalf("re-encode: %v", err)
	}
	if len(re) > len(refSIB1) || !bytes.Equal(re, refSIB1[:len(re)]) {
		t.Fatalf("re-encode not byte-exact: got %d bytes\n got: %x\nwant: %x",
			len(re), re, refSIB1[:len(re)])
	}
	for _, b := range refSIB1[len(re):] {
		if b != 0 {
			t.Fatalf("non-zero MAC padding tail")
		}
	}
}
