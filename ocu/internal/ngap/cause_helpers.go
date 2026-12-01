// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

// CausePreemption is the §9.3.1.2 RadioNetwork cause indicating
// the UE was released due to preemption by a higher-ARP UE.
//
// TS 38.413 §9.3.1.2 CauseRadioNetwork value 46 =
// "release-due-to-pre-emption". Driven by RRM AdmitUEWithARP when
// it evicts a victim. Verified against local TS 38.413 v19.3.0 clause
// 9.3.1.2; the generated codec agrees — codecs/gen/ngap declares
// CauseRadioNetwork_ReleaseDueToPreEmption = 46 — so the constant
// below is taken from there rather than written out again.
func CausePreemption() *ngapgen.Cause {
	c := ngapgen.CauseRadioNetwork_ReleaseDueToPreEmption
	return &ngapgen.Cause{
		Present:      ngapgen.CausePresentRadioNetwork,
		RadioNetwork: &c,
	}
}
