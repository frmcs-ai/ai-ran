// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package pdcp

import "fmt"

// CipherAlg is the selected PDCP ciphering algorithm identity. All wire
// identities remain representable; the PDCP lifecycle accepts only NEA0/NEA2.
type CipherAlg uint8

const (
	NEA0 CipherAlg = 0
	NEA1 CipherAlg = 1
	NEA2 CipherAlg = 2
	NEA3 CipherAlg = 3
)

// IntegAlg is the selected PDCP integrity algorithm identity. All wire
// identities remain representable; the PDCP lifecycle accepts only NIA0/NIA2.
type IntegAlg uint8

const (
	NIA0 IntegAlg = 0
	NIA1 IntegAlg = 1
	NIA2 IntegAlg = 2
	NIA3 IntegAlg = 3
)

// validateSecurityAlgorithms is the Go trust boundary for the algorithms the
// linked C data path can actually execute. NIA0 remains representable for
// pre-security/unprotected entities; operator policy is separately restricted
// to NIA2. NEA1/NEA3 and NIA1/NIA3 must never reach the C ABI because this
// build has no SNOW-3G or ZUC implementation.
func validateSecurityAlgorithms(cipher CipherAlg, integrity IntegAlg) error {
	if cipher != NEA0 && cipher != NEA2 {
		return fmt.Errorf("pdcp: unsupported ciphering algorithm %d", cipher)
	}
	if integrity != NIA0 && integrity != NIA2 {
		return fmt.Errorf("pdcp: unsupported integrity algorithm %d", integrity)
	}
	return nil
}
