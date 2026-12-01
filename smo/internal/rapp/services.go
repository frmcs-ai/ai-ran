// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rapp

// R1 service categories per O-RAN.WG2.R1-GAP.
const (
	ServiceDataAccess         = "data-access"
	ServiceMLWorkflow         = "ml-workflow"
	ServiceDataManagement     = "data-mgmt"
	ServiceAIMLInference      = "ai-ml-inference"
	ServicePolicyAuthoring    = "policy-authoring"
	ServiceEnrichmentDelivery = "enrichment-delivery"
	ServiceTopology           = "topology"
	ServiceAlarms             = "alarms"
)

// KnownServices is the canonical set of R1 service categories rApps
// can subscribe to. New entries land here as the SMO grows producers.
var KnownServices = []string{
	ServiceDataAccess,
	ServiceMLWorkflow,
	ServiceDataManagement,
	ServiceAIMLInference,
	ServicePolicyAuthoring,
	ServiceEnrichmentDelivery,
	ServiceTopology,
	ServiceAlarms,
}

// validService returns true when `s` is a known R1 service category.
func validService(s string) bool {
	for _, k := range KnownServices {
		if k == s {
			return true
		}
	}
	return false
}
