// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// CU per-bearer QoS modification API, the backend for the
// E2SM-RC Style-2 (QoS flow mapping) control action
// (O-RAN.WG3.TS.E2SM-RC §8). The orchestrator retargets one QoS
// flow's 5QI across all three legs that hold QoS state:
//
//  1. its own per-UE flow inventory (drives future setups),
//  2. the CU-UP via E1 Bearer Context Modification
//     (TS 37.483 §8.3.2, DRB-To-Modify FlowMappingInformation),
//  3. the DU via F1 UE Context Modification
//     (TS 38.473 §9.3.1.45 DRB-Information QoS).
package orchestrator

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/libs/qos"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/ngap"
)

// ModifyFlowQoS implements rc.QoSController. The current XnAP adapter maps
// XnAP UE ID to CU UE F1AP ID for normal sessions; see findByXnUEID.
func (o *Orchestrator) ModifyFlowQoS(ueXnID int64, qfi uint8, fiveQI uint8) error {
	behavior, ok := qos.Lookup(fiveQI)
	if !ok {
		return fmt.Errorf("standardized 5QI %d is not implemented", fiveQI)
	}
	rec := o.findByXnUEID(ueXnID)
	if rec == nil {
		return fmt.Errorf("no UE record for Xn UE ID %d", ueXnID)
	}

	// Leg 1 — update the orchestrator's own QoS inventory. DRB
	// numbering mirrors f1FlowsFor: flows are flattened in order,
	// DRB i+1 carries flow i.
	o.mu.RLock()
	var (
		sessionID uint8
		drbID     uint8
		found     bool
		flowIdx   int
	)
	updated := make([]ngap.SessionFlowProfiles, len(rec.Flows))
	copy(updated, rec.Flows)
	for si := range updated {
		updated[si].Flows = append([]ngap.FlowProfile(nil), rec.Flows[si].Flows...)
		for fi := range updated[si].Flows {
			flowIdx++
			if updated[si].Flows[fi].QFI == qfi {
				updated[si].Flows[fi].Behavior = behavior
				sessionID = updated[si].PDUSessionID
				drbID = uint8(flowIdx)
				found = true
			}
		}
	}
	cucp := rec.CUCPUEE1ID
	cuue := rec.CUUEF1ID
	temp := *rec
	temp.Flows = updated
	o.mu.RUnlock()
	if !found {
		return fmt.Errorf("QFI %d is not in the UE %d inventory", qfi, ueXnID)
	}
	if cucp == 0 || cuue == 0 {
		return fmt.Errorf("UE %d has incomplete E1/F1 identities: cu-cp=%d cu-ue=%d", ueXnID, cucp, cuue)
	}

	// Leg 2 — CU-UP: E1 Bearer Context Modification retargets the
	// flow's 5QI on the user plane.
	if err := o.e1m.SendBearerContextModificationWithQoS(cucp, e1ap.QoSFlowUpdate{
		PDUSessionID: sessionID,
		DRBID:        drbID,
		QFI:          qfi,
		FiveQI:       fiveQI,
	}); err != nil {
		return fmt.Errorf("E1 QoS modification: %w", err)
	}

	// Leg 3 — DU: F1 UE Context Modification republishes the DRB
	// set with the updated QoS information.
	if err := o.f1m.SendUEContextModificationForFlows(cuue, o.f1FlowsFor(&temp)); err != nil {
		return fmt.Errorf("F1 QoS modification: %w", err)
	}
	o.mu.Lock()
	rec.Flows = updated
	o.mu.Unlock()
	o.log.Infof("[orch] QoS flow retarget ue=%d session=%d drb=%d qfi=%d → 5qi=%d",
		ueXnID, sessionID, drbID, qfi, fiveQI)
	return nil
}
