// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
// Package radiohealth projects measured DU/L1 readiness, not process liveness.
package radiohealth

import (
	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
	"time"
)

// OAI is specifically the configured OAI slot-clock profile. Local
// specs/nfapi/SCF225_5G_nFAPI_specification_1.0.txt §2.1.2.1 says Node Sync
// follows Start instead of SLOT.indication. Therefore this OAI interop gate
// (docs/oai-pnf-profile-design.md §3), and its operator timeout, must NOT be
// advertised as generic SCF conformance or a mandated protocol timer.
func OAI(bridgeAlive, connected, started bool, slots uint64, ageMS int64, timeout time.Duration) (contract.Health, []contract.KPI) {
	bit := func(v bool) float64 {
		if v {
			return 1
		}
		return 0
	}
	fresh := slots > 0 && ageMS >= 0 && timeout >= time.Millisecond && ageMS <= timeout.Milliseconds()
	h := contract.Health{Status: "degraded: L1 unavailable (P5 disconnected)"}
	switch {
	case !bridgeAlive:
		h.Status = "degraded: DU data path unavailable"
	case !connected:
	case !started:
		h.Status = "starting: L1 P5 initialization incomplete"
	case slots == 0 || ageMS < 0:
		h.Status = "starting: waiting for OAI P7 timing"
	case !fresh:
		h.Status = "degraded: OAI P7 timing stale"
	default:
		h = contract.Health{Healthy: true, Status: "ready: P5 initialized, OAI P7 timing active"}
	}
	return h, []contract.KPI{
		{Name: "du.radio.ready", Value: bit(h.Healthy)},
		{Name: "du.datapath.alive", Value: bit(bridgeAlive)},
		{Name: "nfapi.p5.connected", Value: bit(connected)},
		{Name: "nfapi.p5.running", Value: bit(started)},
		{Name: "nfapi.p7.slotIndications", Value: float64(slots)},
		{Name: "nfapi.p7.lastSlotAgeMs", Value: float64(ageMS)},
		{Name: "nfapi.p7.fresh", Value: bit(fresh)},
	}
}
