// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package slice defines the shared S-NSSAI types used across CU
// and DU for per-slice admission, budgets, and snapshots.
//
// Spec reference: TS 23.501 §5.15.2 S-NSSAI.
//
// S-NSSAI is the tuple (SST, optional SD):
//
//	SST = Slice/Service Type (1 byte; standardized values 1..7 are
//	      defined by Table 5.15.2.2-1 in the checked-in Release-19 text)
//	SD  = Slice Differentiator, optional per TS 23.501 clause 5.15.2.1
//	      and encoded by local TS 38.413 ASN.1 as OCTET STRING (SIZE(3)).
//	      Local TS 23.003 v19.7.0 clause 28.4.2 reserves FFFFFF to mean
//	      "no SD value associated with the SST".
//	      Presence is represented independently from the numeric value so
//	      a present 000000 is not treated as absent.
package slice

import (
	"fmt"
)

// Key identifies one S-NSSAI in lookup tables. SDPresent models the
// optional ASN.1/information-element field; SD is meaningful only when it
// is true. A zero SD is therefore a valid, present three-octet value and
// must not be used as an absence sentinel.
type Key struct {
	SST       uint8
	SD        uint32
	SDPresent bool
}

// Validate rejects values that cannot be encoded in the three-octet SD
// defined by local TS 38.413 ASN.1. It also rejects an unmarked numeric SD so
// configuration and protocol adapters cannot silently discard presence.
func (k Key) Validate() error {
	// TS 23.003 v19.7.0 clause 28.4.2 reserves 0..127 for standardized
	// SSTs, while local TS 23.501 v19.8.0 Table 5.15.2.2-1 defines only
	// 1..7. Values 128..255 are operator-specific.
	if k.SST == 0 || (k.SST > SSTGBRSS && k.SST < 128) {
		return fmt.Errorf("slice: SST %d is not defined by local TS 23.501 Table 5.15.2.2-1 and is not in the TS 23.003 operator-specific range 128..255", k.SST)
	}
	if !k.SDPresent && k.SD != 0 {
		return fmt.Errorf("slice: SD %06x has a value but is not marked present", k.SD)
	}
	if k.SDPresent && k.SD > 0xFFFFFF {
		return fmt.Errorf("slice: SD %x exceeds the 24-bit S-NSSAI field", k.SD)
	}
	if k.SDPresent && k.SD == noSDValue {
		return fmt.Errorf("slice: SD ffffff is reserved by TS 23.003 clause 28.4.2 to mean no SD; omit the SD field")
	}
	return nil
}

// String returns SST plus a zero-padded, six-digit SD when the optional
// field is present. Invalid values are rendered explicitly rather than
// being truncated, preserving the configuration error in diagnostics.
func (k Key) String() string {
	if !k.SDPresent {
		return fmt.Sprintf("sst-%d", k.SST)
	}
	if k.SD > 0xFFFFFF {
		return fmt.Sprintf("sst-%d/sd-invalid-%x", k.SST, k.SD)
	}
	if k.SD == noSDValue {
		return fmt.Sprintf("sst-%d/sd-reserved-no-value", k.SST)
	}
	return fmt.Sprintf("sst-%d/sd-%06x", k.SST, k.SD)
}

// The helpers below classify only exact standardized SST values from local
// TS 23.501 v19.8.0 Table 5.15.2.2-1. They do not infer UE capability or
// lower-layer policy.
func (k Key) IsEMBB() bool  { return k.SST == SSTEMBB }
func (k Key) IsURLLC() bool { return k.SST == SSTURLLC }
func (k Key) IsMIoT() bool  { return k.SST == SSTMIoT }

// Standardized SST values per local TS 23.501 v19.8.0
// Table 5.15.2.2-1.
const (
	noSDValue uint32 = 0xFFFFFF

	SSTEMBB  uint8 = 1
	SSTURLLC uint8 = 2
	SSTMIoT  uint8 = 3
	SSTV2X   uint8 = 4
	SSTHMTC  uint8 = 5
	SSTHDLLC uint8 = 6
	SSTGBRSS uint8 = 7
)

// Budget carries numeric per-slice ceilings independent of the global cell /
// CU budget. It deliberately does not encode whether a dimension is limited:
// the owning CU/DU policy type carries that explicit presence/unlimited state.
// Consequently zero is a real numeric ceiling here, never an absence sentinel.
type Budget struct {
	MaxUEs     int32
	MaxBearers int32
	MaxFlows   int32
	MaxPRBs    int32 // air-interface PRB ceiling (DU-side semantics)

	// Aggregate Guaranteed Bit Rate ceilings for the slice, in kbit/s
	// (TS 23.501 §5.7.2 GFBR summed over admitted GBR flows). The CU
	// enforces these against per-flow GFBR from the NGAP QoS Flow Level
	// QoS Parameters when the owning policy marks the dimension limited.
	MaxGBRDLKbps int64
	MaxGBRULKbps int64
}

// Snapshot is the read-only view PM / webservice consumes.
type Snapshot struct {
	Key      Key
	Budget   Budget
	UEs      int32
	Bearers  int32
	Flows    int32
	PRBsUsed int32

	// Aggregate admitted GBR on the slice, kbit/s.
	GBRDLKbpsUsed int64
	GBRULKbpsUsed int64
}
