// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package radiohealth

import (
	"fmt"

	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
)

// LocalL1Process is the owned L1 process state the O-DU supervisor reports
// (odu/internal/l1host).
type LocalL1Process struct {
	Running  bool
	Failed   bool
	Restarts int
	LastExit string
}

// LocalL1 overlays the owned L1 process state on the OAI readiness. When
// the O-DU launches the PNF itself, "P5 disconnected" with the process down
// is a process condition, not a transport one, and a start-limited process
// is a fault the operator clears by restarting the O-DU, not a transient.
// A healthy readiness is left untouched: the process is running by
// construction when P7 timing is fresh.
func LocalL1(h contract.Health, kpis []contract.KPI, p LocalL1Process) (contract.Health, []contract.KPI) {
	bit := func(v bool) float64 {
		if v {
			return 1
		}
		return 0
	}
	switch {
	case h.Healthy:
	case p.Failed:
		h = contract.Health{Status: fmt.Sprintf("failed: local L1 process reached its restart limit after %d restarts (last exit: %s); restart the O-DU", p.Restarts, p.LastExit)}
	case !p.Running && p.LastExit == "":
		h = contract.Health{Status: "starting: local L1 process launching"}
	case !p.Running:
		h = contract.Health{Status: fmt.Sprintf("degraded: local L1 process not running (restarts: %d, last exit: %s)", p.Restarts, p.LastExit)}
	}
	return h, append(kpis,
		contract.KPI{Name: "du.l1.process.running", Value: bit(p.Running)},
		contract.KPI{Name: "du.l1.process.failed", Value: bit(p.Failed)},
		contract.KPI{Name: "du.l1.process.restarts", Value: float64(p.Restarts)},
	)
}
