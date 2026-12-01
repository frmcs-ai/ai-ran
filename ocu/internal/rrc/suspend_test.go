// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrc

import (
	"bytes"
	"testing"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// TestBuildSuspendConfig_BitPacking asserts the 40-bit full I-RNTI
// and 24-bit short I-RNTI pack MSB-first per TS 38.331 §6.3.2.
func TestBuildSuspendConfig_BitPacking(t *testing.T) {
	sc := BuildSuspendConfig(0xA1B2C3D4E5, 0xC3D4E5, rrcgen.PagingCycle_Rf128, 5)
	if got, want := sc.FullIRNTI.Bytes, []byte{0xA1, 0xB2, 0xC3, 0xD4, 0xE5}; !bytes.Equal(got, want) {
		t.Errorf("FullIRNTI bytes: got %x, want %x", got, want)
	}
	if sc.FullIRNTI.BitLength != 40 {
		t.Errorf("FullIRNTI bits: got %d, want 40", sc.FullIRNTI.BitLength)
	}
	if got, want := sc.ShortIRNTI.Bytes, []byte{0xC3, 0xD4, 0xE5}; !bytes.Equal(got, want) {
		t.Errorf("ShortIRNTI bytes: got %x, want %x", got, want)
	}
	if sc.ShortIRNTI.BitLength != 24 {
		t.Errorf("ShortIRNTI bits: got %d, want 24", sc.ShortIRNTI.BitLength)
	}
	if sc.RanPagingCycle != rrcgen.PagingCycle_Rf128 || sc.NextHopChainingCount != 5 {
		t.Errorf("paging/NCC = %v/%d, want rf128/5", sc.RanPagingCycle, sc.NextHopChainingCount)
	}
}

// TestRelease_CarriesSuspendConfig stages a suspendConfig and
// asserts the next RRCRelease carries it on-air (TS 38.331 §5.3.8.3)
// and that the staged slot is drained after one encode.
func TestRelease_CarriesSuspendConfig(t *testing.T) {
	l := New()
	const ue = 77
	l.ensureFSM(ue) // allocates the ueBook

	l.SetSuspendConfig(ue, BuildSuspendConfig(0x0102030405, 0x030405, rrcgen.PagingCycle_Rf128, 0))
	raw, err := l.encodeRelease(ue)
	if err != nil {
		t.Fatalf("encodeRelease: %v", err)
	}
	rel := *unwrapDLDCCH(t, raw).RrcRelease
	if rel.CriticalExtensions.Present != rrcgen.RRCReleaseCriticalExtensionsPresentRrcRelease ||
		rel.CriticalExtensions.RrcRelease == nil {
		t.Fatal("RRCRelease critical extensions missing rrcRelease arm")
	}
	sc := rel.CriticalExtensions.RrcRelease.SuspendConfig
	if sc == nil {
		t.Fatal("RRCRelease does not carry suspendConfig")
	}
	if got, want := sc.FullIRNTI.Bytes, []byte{0x01, 0x02, 0x03, 0x04, 0x05}; !bytes.Equal(got, want) {
		t.Errorf("on-air FullIRNTI: got %x, want %x", got, want)
	}

	// Second release must not carry the (drained) suspendConfig.
	raw2, err := l.encodeRelease(ue)
	if err != nil {
		t.Fatalf("encodeRelease #2: %v", err)
	}
	rel2 := *unwrapDLDCCH(t, raw2).RrcRelease
	if rel2.CriticalExtensions.RrcRelease != nil &&
		rel2.CriticalExtensions.RrcRelease.SuspendConfig != nil {
		t.Error("suspendConfig not drained after first encode")
	}
}

// TestFSM_SuspendToInactive_ThenResume walks the INACTIVE lifecycle:
// §5.3.8.3 release-with-suspend parks the UE in RRC_INACTIVE (via
// the suspended flag on EvF1UEContextReleased), then §5.3.13 resume
// brings it back to CONNECTED.
func TestFSM_SuspendToInactive_ThenResume(t *testing.T) {
	eff := &stubEffects{}
	m := newTestUEMachine(42, eff, TimerConfig{}, nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvRRCSetupRequest})
	m.Send(fsm.Event{Type: EvRRCSetupComplete})
	stateOf(t, m, StateConnected)

	m.Send(fsm.Event{Type: EvSendRelease})
	stateOf(t, m, StateReleasing)
	m.Send(fsm.Event{Type: EvF1UEContextReleased, Data: map[string]any{"suspended": true}})
	stateOf(t, m, StateInactive)

	// §5.3.13 resume out of INACTIVE.
	m.Send(fsm.Event{Type: EvRRCResumeRequest})
	stateOf(t, m, StateResumeSent)
	m.Send(fsm.Event{Type: EvRRCResumeComplete})
	stateOf(t, m, StateConnected)
}

// TestFSM_ReleaseWithoutSuspend_GoesIdle pins the default (§5.3.8.2
// plain release → RRC_IDLE) so the suspended flag stays opt-in.
func TestFSM_ReleaseWithoutSuspend_GoesIdle(t *testing.T) {
	eff := &stubEffects{}
	m := newTestUEMachine(42, eff, TimerConfig{}, nil)
	m.Start()
	defer m.Stop()

	m.Send(fsm.Event{Type: EvRRCSetupRequest})
	m.Send(fsm.Event{Type: EvRRCSetupComplete})
	stateOf(t, m, StateConnected)

	m.Send(fsm.Event{Type: EvSendRelease})
	stateOf(t, m, StateReleasing)
	m.Send(fsm.Event{Type: EvF1UEContextReleased})
	stateOf(t, m, StateIdle)
}
