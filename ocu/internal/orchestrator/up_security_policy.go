// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package orchestrator

import "fmt"

// ParseUPProtection maps explicit operator policy to the E1AP
// ProtectionIndication values defined by the checked-in TS 37.483 ASN.1:
// required (0), preferred (1), not-needed (2). No empty or implicit value is
// accepted because NGAP Security Indication is optional in local TS 38.413
// v19.3.0 clause 9.3.4.1 while E1 bearer setup needs an explicit selection.
func ParseUPProtection(value string) (uint8, error) {
	switch value {
	case "required":
		return 0, nil
	case "preferred":
		return 1, nil
	case "not-needed":
		return 2, nil
	default:
		return 0, fmt.Errorf("unsupported policy %q (want required, preferred, or not-needed)", value)
	}
}
