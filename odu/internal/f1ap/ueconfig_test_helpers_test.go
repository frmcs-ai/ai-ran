// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// ueconfig.go - the DU's dedicated per-UE radio configuration, built with
// the GENERATED RRC codec and delivered to the CU as DUtoCURRCInformation
// (TS 38.473 9.3.1.26: an octet string carrying the RRC CellGroupConfig,
// TS 38.331 6.3.2) in the UE Context Setup Response. The CU folds it into
// the RRCReconfiguration it sends the UE, so the UE, the CU and the DU's
// MAC scheduler all agree on the dedicated PUCCH SR resource and the SRS
// configuration the scheduler allocated.
package f1ap

import (
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// DedicatedUECfg mirrors the scheduler's per-UE dedicated allocation
// (gnb_pucch_alloc_sr + gnb_srs_default on the C side). The caller reads
// it from the scheduler and this builder turns it into RRC.
type DedicatedUECfg struct {
	// PUCCH SR resource (format 0).
	SRResourceID  uint8 // PUCCH-ResourceId
	SRPRB         uint16
	SRStartSym    uint8
	SRNSym        uint8
	SRInitialCS   uint8
	SROffsetSlots uint16 // SchedulingRequest sl40 offset
	// SRS periodic resource (sl40).
	SRSOffsetSlots uint16
}

// BuildDedicatedCellGroup encodes the CellGroupConfig carrying the UE's
// dedicated PUCCH-Config (SR resource + scheduling request + the
// dl-DataToUL-ACK K1 candidates) and SRS-Config, using the generated RRC
// codec throughout. BWP-UplinkDedicated's SetupRelease members are
// modelled as raw UPER bytes by the generator; the inner IEs are
// marshalled with their own generated encoders.
func BuildDedicatedCellGroup(cfg DedicatedUECfg) ([]byte, error) {
	// -- PUCCH-Config ------------------------------------------------
	res := rrcgen.PUCCHResource{
		PucchResourceId: rrcgen.PUCCHResourceId(int64(cfg.SRResourceID)),
		StartingPRB:     rrcgen.PRBId(int64(cfg.SRPRB)),
		Format: rrcgen.PUCCHResourceFormat{
			Present: rrcgen.PUCCHResourceFormatPresentFormat0,
			Format0: &rrcgen.PUCCHFormat0{
				InitialCyclicShift:  int64(cfg.SRInitialCS),
				NrofSymbols:         int64(cfg.SRNSym),
				StartingSymbolIndex: int64(cfg.SRStartSym),
			},
		},
	}
	// Resource set 0 (payloads up to 2 bits: SR / 1-2 HARQ-ACK bits).
	set := rrcgen.PUCCHResourceSet{
		PucchResourceSetId: rrcgen.PUCCHResourceSetId(0),
		ResourceList:       []rrcgen.PUCCHResourceId{res.PucchResourceId},
	}
	srOff := int64(cfg.SROffsetSlots % 40)
	sr := rrcgen.SchedulingRequestResourceConfig{
		SchedulingRequestResourceId: rrcgen.SchedulingRequestResourceId(1),
		SchedulingRequestID:         rrcgen.SchedulingRequestId(0),
		PeriodicityAndOffset: &rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffset{
			Present: rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl40,
			Sl40:    &srOff,
		},
		Resource: &res.PucchResourceId,
	}
	pucch := rrcgen.PUCCHConfig{
		ResourceSetToAddModList:               []rrcgen.PUCCHResourceSet{set},
		ResourceToAddModList:                  []rrcgen.PUCCHResource{res},
		SchedulingRequestResourceToAddModList: []rrcgen.SchedulingRequestResourceConfig{sr},
		// dl-DataToUL-ACK {1..8}: the K1 candidates the DCI's
		// pdsch-to-HARQ field indexes (TS 38.213 9.2.3).
		DlDataToULACK: []int64{1, 2, 3, 4, 5, 6, 7, 8},
	}

	// -- SRS-Config --------------------------------------------------
	srsOff := int64(cfg.SRSOffsetSlots % 40)
	srsRes := rrcgen.SRSResource{
		SrsResourceId: rrcgen.SRSResourceId(0),
		NrofSRSPorts:  0, // port1
		TransmissionComb: rrcgen.SRSResourceTransmissionComb{
			Present: rrcgen.SRSResourceTransmissionCombPresentN2,
			N2: &struct {
				CombOffsetN2  int64 `aper:"valueLB:0,valueUB:1"`
				CyclicShiftN2 int64 `aper:"valueLB:0,valueUB:7"`
			}{CombOffsetN2: 0, CyclicShiftN2: 0},
		},
		FreqDomainPosition: 0,
		FreqDomainShift:    0,
		ResourceType: rrcgen.SRSResourceResourceType{
			Present: rrcgen.SRSResourceResourceTypePresentPeriodic,
			Periodic: &struct {
				PeriodicityAndOffsetP rrcgen.SRSPeriodicityAndOffset
			}{PeriodicityAndOffsetP: rrcgen.SRSPeriodicityAndOffset{
				Present: rrcgen.SRSPeriodicityAndOffsetPresentSl40,
				Sl40:    &srsOff,
			}},
		},
		GroupOrSequenceHopping: 0, // neither
		SequenceId:             0,
	}
	// ResourceMapping / FreqHopping are anonymous struct members with
	// zero defaults matching gnb_srs_default (last symbol via
	// StartPosition 0, 1 symbol, no repetition, narrowband c_srs 0).
	srsSet := rrcgen.SRSResourceSet{
		SrsResourceSetId:  rrcgen.SRSResourceSetId(0),
		SrsResourceIdList: []rrcgen.SRSResourceId{srsRes.SrsResourceId},
		ResourceType: rrcgen.SRSResourceSetResourceType{
			Present: rrcgen.SRSResourceSetResourceTypePresentPeriodic,
			Periodic: &struct {
				AssociatedCSIRS *rrcgen.NZPCSIRSResourceId `aper:"valueLB:0,valueUB:191,optional"`
			}{},
		},
		Usage: 1, // codebook
	}
	srs := rrcgen.SRSConfig{
		SrsResourceSetToAddModList: []rrcgen.SRSResourceSet{srsSet},
		SrsResourceToAddModList:    []rrcgen.SRSResource{srsRes},
	}

	// -- CellGroupConfig wrapper -------------------------------------
	// pucch-Config / srs-Config are SetupRelease { X } CHOICEs (setup):
	// the codec now models them as typed choices, so the config structs
	// are attached directly (no manual pre-marshalling).
	ulBWP := rrcgen.BWPUplinkDedicated{
		PucchConfig: &rrcgen.SetupReleasePUCCHConfig{
			Present: rrcgen.SetupReleasePUCCHConfigPresentSetup, Setup: &pucch,
		},
		SrsConfig: &rrcgen.SetupReleaseSRSConfig{
			Present: rrcgen.SetupReleaseSRSConfigPresentSetup, Setup: &srs,
		},
	}
	scd := rrcgen.ServingCellConfig{
		UplinkConfig: &rrcgen.UplinkConfig{
			InitialUplinkBWP: &ulBWP,
		},
	}
	cg := rrcgen.CellGroupConfig{
		CellGroupId: 0,
		SpCellConfig: &rrcgen.SpCellConfig{
			SpCellConfigDedicated: &scd,
		},
	}
	return cg.MarshalUPER()
}
