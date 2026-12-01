// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package rrc

import (
	"fmt"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// Local TS 38.331 v19.3.0 RRCSetupComplete: selectedPLMN-Identity is
// an index, not a PLMN code. Report only the index, transaction and sizes;
// dedicatedNAS-Message and ng-5G-S-TMSI-Value must not enter ordinary logs.
func setupCompleteLogSummary(pdu *rrcgen.RRCSetupComplete) string {
	if pdu == nil {
		return "body=absent"
	}
	summary := fmt.Sprintf("rrc_transaction_id=%d critical_extensions_choice=%d", pdu.RrcTransactionIdentifier, pdu.CriticalExtensions.Present)
	if ies := pdu.CriticalExtensions.RrcSetupComplete; ies != nil {
		summary += fmt.Sprintf(" selected_plmn_index=%d slice_count=%d registered_amf_present=%t nas_bytes=%d", ies.SelectedPLMNIdentity, len(ies.SNSSAIList), ies.RegisteredAMF != nil, len(ies.DedicatedNASMessage))
	}
	return summary
}
