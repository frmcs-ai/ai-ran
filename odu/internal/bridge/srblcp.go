// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

/*
#cgo CFLAGS: -I${SRCDIR}/../../c/include
#include "up_api.h"
*/
import "C"

import "fmt"

// PBRInfinity is the pbr_kbps the scheduler reads as "no bucket limit",
// matching the 38.331 prioritisedBitRate value `infinity`.
const PBRInfinity = 0xffffffff

// prioritisedBitRate ENUMERATED (TS 38.331 LogicalChannelConfig), in
// kilo*bytes* per second. The scheduler counts kilo*bits*, so the
// conversion below multiplies by 8 -- getting this backwards would size
// every token bucket eight times wrong and never fail a test, because
// SRB1 uses `infinity` and never touches the bucket at all.
var prioritisedBitRateKBps = []uint32{
	0, 8, 16, 32, 64, 128, 256, 512, 1024, 2048,
	4096, 8192, 16384, 32768, 65536,
	// index 15: infinity
}

// bucketSizeDuration ENUMERATED (TS 38.331 LogicalChannelConfig), in ms.
// Indices 9..15 are spare and have no value.
var bucketSizeDurationMs = []uint16{5, 10, 20, 50, 100, 150, 300, 500, 1000}

// SetSRBLCP configures the scheduler's SRB1 logical-channel
// prioritisation from the 38.331 enumeration indices signalled to the UE
// in RRCSetup.
//
// The UE runs LCP (TS 38.321 5.4.3.1.3) on what it was told and the
// scheduler on what is set here. They are the one configured value with
// two consumers, so this exists to keep the gNB's copy from being a
// second, independently-edited one.
func SetSRBLCP(priority, pbrIndex, bsdIndex int64) error {
	if priority < 1 || priority > 16 {
		return fmt.Errorf("SRB1 LCP priority %d outside 38.331 range 1..16",
			priority)
	}
	var pbr uint32
	switch {
	case pbrIndex == 15:
		pbr = PBRInfinity
	case pbrIndex >= 0 && int(pbrIndex) < len(prioritisedBitRateKBps):
		pbr = prioritisedBitRateKBps[pbrIndex] * 8 // kBps -> kbps
	default:
		return fmt.Errorf("prioritisedBitRate index %d is not a 38.331 value",
			pbrIndex)
	}
	if bsdIndex < 0 || int(bsdIndex) >= len(bucketSizeDurationMs) {
		return fmt.Errorf("bucketSizeDuration index %d is spare or out of "+
			"range in 38.331", bsdIndex)
	}
	C.l2_srb_lcp(C.uint8_t(priority), C.uint32_t(pbr),
		C.uint16_t(bucketSizeDurationMs[bsdIndex]))
	return nil
}
