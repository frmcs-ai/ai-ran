// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package redcap carries already-decoded RRC capability evidence. Local
// TS 38.331 v19.3.0 defines RedCapParameters-r17.supportOfRedCap-r17 and
// ERedCapParameters-r18.supportOfERedCap-r18 in the checked-in ASN.1. It
// defines no opaque-byte signature and does not let a slice SST stand in for
// UE capability, so this package never scans PER bytes or invents a category,
// precedence rule, or DRX profile when decoded evidence is absent.
package redcap

import "fmt"

// DecodedCapability is populated only by the TS 38.331 ASN.1 decoder. The
// fields preserve the two ASN.1 indications independently. This evidence type
// intentionally has no classifier: any admission, scheduling, bandwidth, or
// DRX decision belongs to explicit node configuration applied by its owner.
type DecodedCapability struct {
	CapabilityDecoded bool
	RedCapSupported  bool
	ERedCapSupported bool
}

// Validate prevents zero-value or partially populated evidence from being
// consumed as an affirmative decode result.
func (c DecodedCapability) Validate() error {
	if !c.CapabilityDecoded {
		if c.RedCapSupported || c.ERedCapSupported {
			return fmt.Errorf("redcap: support indication set without decoded TS 38.331 UE capability")
		}
		return fmt.Errorf("redcap: TS 38.331 UE capability has not been decoded")
	}
	return nil
}
