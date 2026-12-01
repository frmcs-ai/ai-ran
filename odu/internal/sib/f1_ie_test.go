// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sib

import (
	"bytes"
	"testing"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// F1AP gNB-DU System Information carries the MIB and SIB1 IEs of TS 38.331
// clause 6.2.2 (TS 38.473 clause 9.3.1), not the clause 6.2.1 BCCH message
// containers. The bare encodings must decode as the bare IEs and must differ
// from the broadcast containers.
func TestF1SystemInformationCarriesBareIEs(t *testing.T) {
	cfg := referenceCell(t)
	sib1IE, err := BuildSIB1IE(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var sib1 rrcgen.SIB1
	if err := sib1.UnmarshalUPER(sib1IE); err != nil {
		t.Fatalf("bare SIB1 IE does not decode as SIB1: %v", err)
	}
	if len(sib1.CellAccessRelatedInfo.PlmnIdentityInfoList) != 1 {
		t.Fatalf("plmn-IdentityInfoList has %d entries, want 1", len(sib1.CellAccessRelatedInfo.PlmnIdentityInfoList))
	}
	broadcast, err := BuildSIB1(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(sib1IE, broadcast) {
		t.Fatal("bare SIB1 IE and BCCH-DL-SCH-Message encodings must differ")
	}
	var bcch rrcgen.BCCHDLSCHMessage
	if err := bcch.UnmarshalUPER(sib1IE); err == nil && bcch.Message.C1 != nil && bcch.Message.C1.SystemInformationBlockType1 != nil &&
		len(bcch.Message.C1.SystemInformationBlockType1.CellAccessRelatedInfo.PlmnIdentityInfoList) == 1 {
		t.Fatal("bare SIB1 IE unexpectedly decodes as the broadcast container with the same content")
	}

	mibIE, err := BuildMIBIE(referenceMIBConfig())
	if err != nil {
		t.Fatal(err)
	}
	var mib rrcgen.MIB
	if err := mib.UnmarshalUPER(mibIE); err != nil {
		t.Fatalf("bare MIB IE does not decode as MIB: %v", err)
	}
	if mib.SystemFrameNumber.BitLength != 6 || mib.SystemFrameNumber.Bytes[0] != 0 {
		t.Fatalf("MIB IE systemFrameNumber = %+v, want six zero bits", mib.SystemFrameNumber)
	}
}
