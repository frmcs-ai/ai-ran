// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrc

import (
	"testing"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// Every DL RRC message this layer emits is a CHOICE whose
// criticalExtensions arm has to be selected and whose mandatory IEs have
// to be present. Four encoders left criticalExtensions at its zero value
// and so produced nothing at all -- the encoder returned "CHOICE: no
// alternative selected" and the procedure was silently unavailable. A
// test that only checked err on the ones that DID work could not see
// that, so this asserts every DL kind both encodes and decodes back
// through the DL-DCCH-Message wrapper a real UE applies.
func TestEveryDLMessageSelectsItsCriticalExtension(t *testing.T) {
	l := New()
	const ueID = 11
	l.ensureFSM(ueID)
	l.SetSecurityContext(ueID, SecurityContext{
		Ciphering:            rrcgen.CipheringAlgorithm_Nea2,
		Integrity:            rrcgen.IntegrityProtAlgorithm_Nia2,
		NextHopChainingCount: 0,
	})

	for _, tc := range []struct {
		name  string
		enc   func(uint32) ([]byte, error)
		check func(*testing.T, *rrcgen.DLDCCHMessageTypeC1)
	}{
		{"securityModeCommand", l.encodeSecurityCommand, func(t *testing.T, c1 *rrcgen.DLDCCHMessageTypeC1) {
			m := c1.SecurityModeCommand
			if m == nil || m.CriticalExtensions.SecurityModeCommand == nil {
				t.Fatalf("no securityModeCommand IEs")
			}
			// securityAlgorithmConfig is mandatory in SecurityConfigSMC.
			sa := m.CriticalExtensions.SecurityModeCommand.SecurityConfigSMC.SecurityAlgorithmConfig
			if sa.CipheringAlgorithm != rrcgen.CipheringAlgorithm_Nea2 {
				t.Fatalf("ciphering = %v, want nea2", sa.CipheringAlgorithm)
			}
			if sa.IntegrityProtAlgorithm == nil || *sa.IntegrityProtAlgorithm != rrcgen.IntegrityProtAlgorithm_Nia2 {
				t.Fatalf("integrity = %v, want nia2", sa.IntegrityProtAlgorithm)
			}
		}},
		{"rrcResume", l.encodeResume, func(t *testing.T, c1 *rrcgen.DLDCCHMessageTypeC1) {
			if c1.RrcResume == nil || c1.RrcResume.CriticalExtensions.RrcResume == nil {
				t.Fatalf("no rrcResume IEs")
			}
		}},
		{"rrcReestablishment", l.encodeReestablishment, func(t *testing.T, c1 *rrcgen.DLDCCHMessageTypeC1) {
			if c1.RrcReestablishment == nil || c1.RrcReestablishment.CriticalExtensions.RrcReestablishment == nil {
				t.Fatalf("no rrcReestablishment IEs")
			}
		}},
		{"ueCapabilityEnquiry", l.encodeUECapabilityEnquiry, func(t *testing.T, c1 *rrcgen.DLDCCHMessageTypeC1) {
			m := c1.UeCapabilityEnquiry
			if m == nil || m.CriticalExtensions.UeCapabilityEnquiry == nil {
				t.Fatalf("no ueCapabilityEnquiry IEs")
			}
			// SIZE (1..maxRAT-CapabilityContainers): at least one entry.
			list := m.CriticalExtensions.UeCapabilityEnquiry.UeCapabilityRATRequestList
			if len(list) != 1 || list[0].RatType != rrcgen.RATType_Nr {
				t.Fatalf("ue-CapabilityRAT-RequestList = %+v, want one nr entry", list)
			}
		}},
		{"rrcReconfiguration", l.encodeReconfiguration, func(t *testing.T, c1 *rrcgen.DLDCCHMessageTypeC1) {
			if c1.RrcReconfiguration == nil || c1.RrcReconfiguration.CriticalExtensions.RrcReconfiguration == nil {
				t.Fatalf("no rrcReconfiguration IEs")
			}
		}},
		{"rrcRelease", l.encodeRelease, func(t *testing.T, c1 *rrcgen.DLDCCHMessageTypeC1) {
			if c1.RrcRelease == nil || c1.RrcRelease.CriticalExtensions.RrcRelease == nil {
				t.Fatalf("no rrcRelease IEs")
			}
		}},
		{"dlInformationTransfer", l.encodeDLInformationTransfer, func(t *testing.T, c1 *rrcgen.DLDCCHMessageTypeC1) {
			if c1.DlInformationTransfer == nil || c1.DlInformationTransfer.CriticalExtensions.DlInformationTransfer == nil {
				t.Fatalf("no dlInformationTransfer IEs")
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := tc.enc(ueID)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			if len(raw) == 0 {
				t.Fatalf("encoded to zero bytes")
			}
			tc.check(t, unwrapDLDCCH(t, raw))
		})
	}
}

// The SecurityModeCommand must carry the algorithms the caller chose,
// not the package default, once a context is set.
func TestSecurityModeCommandCarriesTheConfiguredAlgorithms(t *testing.T) {
	l := New()
	const ueID = 12
	l.ensureFSM(ueID)
	l.SetSecurityContext(ueID, SecurityContext{
		Ciphering:            rrcgen.CipheringAlgorithm_Nea0,
		Integrity:            rrcgen.IntegrityProtAlgorithm_Nia1,
		NextHopChainingCount: 5,
	})
	raw, err := l.encodeSecurityCommand(ueID)
	if err != nil {
		t.Fatalf("encodeSecurityCommand: %v", err)
	}
	sa := unwrapDLDCCH(t, raw).SecurityModeCommand.CriticalExtensions.
		SecurityModeCommand.SecurityConfigSMC.SecurityAlgorithmConfig
	if sa.CipheringAlgorithm != rrcgen.CipheringAlgorithm_Nea0 {
		t.Fatalf("ciphering = %v, want nea0", sa.CipheringAlgorithm)
	}
	if sa.IntegrityProtAlgorithm == nil || *sa.IntegrityProtAlgorithm != rrcgen.IntegrityProtAlgorithm_Nia1 {
		t.Fatalf("integrity = %v, want nia1", sa.IntegrityProtAlgorithm)
	}

	raw, err = l.encodeReestablishment(ueID)
	if err != nil {
		t.Fatalf("encodeReestablishment: %v", err)
	}
	ncc := unwrapDLDCCH(t, raw).RrcReestablishment.CriticalExtensions.
		RrcReestablishment.NextHopChainingCount
	if ncc != 5 {
		t.Fatalf("nextHopChainingCount = %d, want 5", ncc)
	}
}
