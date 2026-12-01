// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// E1AP Cause constructors (TS 37.483 §9.3.1.2 Cause).
//
// Every E1AP failure and command message that carries a Cause carries
// it as a MANDATORY IE, so no builder may drop it when the caller has
// no opinion. These helpers give each such site a spec-legal default
// that says what actually happened.
package e1ap

import (
	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
)

// radioNetworkCause wraps one CauseRadioNetwork value in the Cause
// CHOICE. The radioNetwork alternative has to be selected explicitly —
// a zero Present is "no alternative selected" and does not encode.
func radioNetworkCause(v e1apgen.CauseRadioNetwork) *e1apgen.Cause {
	rn := v
	return &e1apgen.Cause{
		Present:      e1apgen.CausePresentRadioNetwork,
		RadioNetwork: &rn,
	}
}

// NormalReleaseCause is the Cause for a bearer context released because
// the UE's connection ended normally. TS 37.483 §9.3.1.2 declares
// CauseRadioNetwork with "normal-release" as a member; it is the
// twenty-first (index 20), counting from "unspecified" at 0.
func NormalReleaseCause() *e1apgen.Cause {
	return radioNetworkCause(e1apgen.CauseRadioNetwork_NormalRelease)
}

// NoResourcesCause is the Cause for a bearer context the gNB-CU-UP
// could not admit. TS 37.483 §9.3.1.2 CauseRadioNetwork member
// "no-radio-resources-available" (index 21).
func NoResourcesCause() *e1apgen.Cause {
	return radioNetworkCause(e1apgen.CauseRadioNetwork_NoRadioResourcesAvailable)
}
