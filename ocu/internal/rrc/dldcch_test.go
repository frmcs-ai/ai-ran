package rrc

import (
	"testing"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// unwrapDLDCCH decodes the TS 38.331 §6.2.1 DL-DCCH-Message wrapper the
// DL DCCH encoders now emit and returns the c1 CHOICE so tests can reach
// the inner message the way a real UE does.
func unwrapDLDCCH(t *testing.T, raw []byte) *rrcgen.DLDCCHMessageTypeC1 {
	t.Helper()
	var m rrcgen.DLDCCHMessage
	if err := m.UnmarshalUPER(raw); err != nil {
		t.Fatalf("unmarshal DL-DCCH-Message: %v", err)
	}
	if m.Message.C1 == nil {
		t.Fatalf("DL-DCCH-Message: no c1 arm (present=%d)", m.Message.Present)
	}
	return m.Message.C1
}

// TestDLDCCH_WrapsDLInformationTransfer pins the wire form a real UE
// requires: a DL NAS PDU on SRB1 rides DL-DCCH-Message/c1/
// dlInformationTransfer, not a bare DLInformationTransfer.
func TestDLDCCH_WrapsDLInformationTransfer(t *testing.T) {
	l := New()
	const ueID = 7
	l.ensureFSM(ueID)
	nas := []byte{0x7e, 0x00, 0x56, 0x01, 0x02}
	l.SetDLNAS(ueID, nas)
	raw, err := l.encodeDLInformationTransfer(ueID)
	if err != nil {
		t.Fatalf("encodeDLInformationTransfer: %v", err)
	}
	c1 := unwrapDLDCCH(t, raw)
	if c1.DlInformationTransfer == nil {
		t.Fatalf("c1 arm is not dlInformationTransfer (present=%d)", c1.Present)
	}
	ies := c1.DlInformationTransfer.CriticalExtensions.DlInformationTransfer
	if ies == nil || ies.DedicatedNASMessage == nil {
		t.Fatalf("no dedicatedNASMessage carried")
	}
	if got := []byte(*ies.DedicatedNASMessage); string(got) != string(nas) {
		t.Fatalf("dedicatedNAS = % x, want % x", got, nas)
	}
}
