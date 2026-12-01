// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package up

import "testing"

// The CU-UP runtime is the sole capacity owner for UE, PDCP and SDAP tables.
// This fixture mirrors the checked-in dev-loopback runtime shape while keeping
// network binds disabled; success proves all subordinate tables accepted the
// one explicit sizing decision.
func TestInitOwnsAndSizesAllUserPlaneTables(t *testing.T) {
	cfg := Config{
		CmdRingSlots:                  64,
		EventRingSlots:                256,
		DLInRingSlots:                 256,
		ULOutRingSlots:                256,
		F1URxRingSlots:                256,
		N3RxRingSlots:                 256,
		MaxActiveUEs:                  1024,
		RingSlotBytes:                 4096,
		MaxUserPlaneSDUBytes:          2000,
		TEIDTableEntries:              4096,
		TEIDAllocationAttempts:        64,
		PDCPTXSlots:                   128,
		PDCPRXSlots:                   128,
		PDCPControlBitmapBytes:        256,
		PDCPCodecScratchOverheadBytes: 64,
		L2DeliveryBatch:               16,
		L2IdleNanoseconds:             1000000,
		GTPUDatagramBytes:             4096,
		SDAPMaxDRBsPerSession:         8,
		PDCPMaxEntitiesPerUE:          16,
		SDAPMaxSessionsPerUE:          8,
		GTPUKeepaliveEnabled:          true,
		GTPUKeepalivePollMS:           5000,
		GTPUKeepaliveEchoPeriodMS:     60000,
		GTPUKeepaliveMissThreshold:    3,
		GTPUKeepaliveMaxPeers:         32,
	}
	if err := Init(cfg); err != nil {
		t.Fatalf("explicit CU-UP Init: %v", err)
	}
	t.Cleanup(Shutdown)
	if err := Init(cfg); err != nil {
		t.Fatalf("idempotent CU-UP Init: %v", err)
	}
}
