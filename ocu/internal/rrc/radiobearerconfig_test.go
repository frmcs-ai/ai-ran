// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrc

import (
	"testing"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// TestBuildRadioBearerConfigRoundTrip builds a RadioBearerConfig with
// two SRBs and one DRB (SDAP + PDCP + security), encodes it to UPER and
// decodes it back, asserting the drb-Identity (previously dropped by the
// ASN.1 extraction defect) and the SDAP QoS-flow mapping survive.
func TestBuildRadioBearerConfigRoundTrip(t *testing.T) {
	integ := rrcgen.IntegrityProtAlgorithm_Nia2
	rbc := BuildRadioBearerConfig(RadioBearerParams{
		SRBs: []uint8{1, 2},
		DRBs: []DRBParams{{
			DrbID:               5,
			PduSessionID:        10,
			QFIs:                []uint8{1, 9},
			DefaultDRB:          true,
			PdcpSN18:            true,
			IntegrityProtection: true,
		}},
		IncludeSecurity: true,
		Ciphering:       rrcgen.CipheringAlgorithm_Nea2,
		Integrity:       &integ,
	})

	b, err := rbc.MarshalUPER()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back rrcgen.RadioBearerConfig
	if err := back.UnmarshalUPER(b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// SRBs.
	if back.SrbToAddModList == nil || len(*back.SrbToAddModList) != 2 {
		t.Fatalf("SRB list lost: %+v", back.SrbToAddModList)
	}
	if (*back.SrbToAddModList)[0].SrbIdentity != 1 || (*back.SrbToAddModList)[1].SrbIdentity != 2 {
		t.Fatalf("SRB identities wrong: %+v", *back.SrbToAddModList)
	}

	// DRB with the recovered drb-Identity.
	if back.DrbToAddModList == nil || len(*back.DrbToAddModList) != 1 {
		t.Fatalf("DRB list lost: %+v", back.DrbToAddModList)
	}
	drb := (*back.DrbToAddModList)[0]
	if drb.DrbIdentity != 5 {
		t.Fatalf("drb-Identity lost/wrong: got %d want 5", drb.DrbIdentity)
	}

	// SDAP config through cnAssociation.
	if drb.CnAssociation == nil ||
		drb.CnAssociation.Present != rrcgen.DRBToAddModCnAssociationPresentSdapConfig ||
		drb.CnAssociation.SdapConfig == nil {
		t.Fatalf("cnAssociation/SDAP lost: %+v", drb.CnAssociation)
	}
	sdap := drb.CnAssociation.SdapConfig
	if sdap.PduSession != 10 {
		t.Fatalf("SDAP pdu-session wrong: got %d want 10", sdap.PduSession)
	}
	if !sdap.DefaultDRB {
		t.Fatalf("SDAP defaultDRB not preserved")
	}
	if len(sdap.MappedQoSFlowsToAdd) != 2 ||
		sdap.MappedQoSFlowsToAdd[0] != 1 || sdap.MappedQoSFlowsToAdd[1] != 9 {
		t.Fatalf("SDAP QoS flow mapping lost: %+v", sdap.MappedQoSFlowsToAdd)
	}

	// PDCP: 18-bit SN both directions.
	if drb.PdcpConfig == nil || drb.PdcpConfig.Drb == nil {
		t.Fatalf("PDCP drb section lost")
	}
	if drb.PdcpConfig.Drb.PdcpSNSizeUL == nil || *drb.PdcpConfig.Drb.PdcpSNSizeUL != 1 ||
		drb.PdcpConfig.Drb.PdcpSNSizeDL == nil || *drb.PdcpConfig.Drb.PdcpSNSizeDL != 1 {
		t.Fatalf("PDCP SN size lost: %+v", drb.PdcpConfig.Drb)
	}
	// TS 38.331 PDCP-Config integrityProtection ENUMERATED {enabled}:
	// present (index 0) when the DRB is integrity protected.
	if drb.PdcpConfig.Drb.IntegrityProtection == nil || *drb.PdcpConfig.Drb.IntegrityProtection != 0 {
		t.Fatalf("PDCP integrityProtection not enabled: %+v", drb.PdcpConfig.Drb.IntegrityProtection)
	}
	if drb.PdcpConfig.Drb.HeaderCompression.Present != rrcgen.PDCPConfigDrbHeaderCompressionPresentNotUsed {
		t.Fatalf("PDCP headerCompression not notUsed: %+v", drb.PdcpConfig.Drb.HeaderCompression)
	}

	// Security algorithms.
	if back.SecurityConfig == nil || back.SecurityConfig.SecurityAlgorithmConfig == nil {
		t.Fatalf("security config lost")
	}
	sa := back.SecurityConfig.SecurityAlgorithmConfig
	if sa.CipheringAlgorithm != rrcgen.CipheringAlgorithm_Nea2 {
		t.Fatalf("ciphering algo wrong: %v", sa.CipheringAlgorithm)
	}
	if sa.IntegrityProtAlgorithm == nil || *sa.IntegrityProtAlgorithm != rrcgen.IntegrityProtAlgorithm_Nia2 {
		t.Fatalf("integrity algo lost/wrong: %+v", sa.IntegrityProtAlgorithm)
	}
}

// TestBuildRadioBearerConfigInReconfiguration verifies the staged
// RadioBearerConfig is carried on-air in an RRCReconfiguration and that
// the whole message round-trips.
func TestBuildRadioBearerConfigInReconfiguration(t *testing.T) {
	l := New()
	const ueID = 42
	// Register the UE so the book entry exists (mirrors setup path).
	l.bk[ueID] = &ueBook{}

	rbc := BuildRadioBearerConfig(RadioBearerParams{
		DRBs: []DRBParams{{DrbID: 3, PduSessionID: 1, QFIs: []uint8{5}}},
	})
	l.SetRadioBearerConfig(ueID, rbc)

	raw, err := l.encodeReconfiguration(ueID)
	if err != nil {
		t.Fatalf("encodeReconfiguration: %v", err)
	}
	msg := *unwrapDLDCCH(t, raw).RrcReconfiguration
	ies := msg.CriticalExtensions.RrcReconfiguration
	if ies == nil || ies.RadioBearerConfig == nil {
		t.Fatalf("RadioBearerConfig not carried in reconfiguration")
	}
	if ies.RadioBearerConfig.DrbToAddModList == nil ||
		len(*ies.RadioBearerConfig.DrbToAddModList) != 1 ||
		(*ies.RadioBearerConfig.DrbToAddModList)[0].DrbIdentity != 3 {
		t.Fatalf("DRB not carried through reconfiguration: %+v", ies.RadioBearerConfig.DrbToAddModList)
	}

	// Staging slot cleared after encode.
	if l.bk[ueID].rbCfg != nil {
		t.Fatalf("rbCfg not cleared after encode")
	}
}

func TestDUCellGroupConfigInReconfiguration(t *testing.T) {
	l := New()
	const ueID = 43
	l.bk[ueID] = &ueBook{}
	want := []byte{0x01, 0x23, 0x45, 0x67}
	l.SetPendingCellGroupConfig(ueID, want)

	raw, err := l.encodeReconfiguration(ueID)
	if err != nil {
		t.Fatalf("encodeReconfiguration: %v", err)
	}
	ies := unwrapDLDCCH(t, raw).RrcReconfiguration.CriticalExtensions.RrcReconfiguration
	if ies == nil || ies.NonCriticalExtension == nil {
		t.Fatal("RRCReconfiguration-v1530-IEs is missing")
	}
	got := ies.NonCriticalExtension.MasterCellGroup
	if string(got) != string(want) {
		t.Fatalf("masterCellGroup changed: got %x want %x", got, want)
	}
	if len(l.bk[ueID].masterCellGroup) != 0 {
		t.Fatal("pending masterCellGroup was not drained")
	}
}
