// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package nfo

import "fmt"

// validateDesired enforces minimal invariants before the orchestrator
// hands a Desired off to O2dms. Fast-fail prevents pointless O-Cloud
// round trips on misconfigured inputs.
func validateDesired(d Desired) error {
	if d.Name == "" {
		return fmt.Errorf("name required")
	}
	if d.DeploymentManagerID == "" {
		return fmt.Errorf("deployment_manager_id required")
	}
	if d.VnfdID == "" {
		return fmt.Errorf("vnfd_id required")
	}
	// Role is informational but if set must be a known value.
	switch d.Role {
	case "", "O-DU", "O-CU-CP", "O-CU-UP", "O-RU", "Near-RT RIC":
	default:
		return fmt.Errorf("role %q not in {O-DU, O-CU-CP, O-CU-UP, O-RU, Near-RT RIC}", d.Role)
	}
	return nil
}
