// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package a1 is the Non-RT RIC's (SMO's) side of the O-RAN A1 interface
// as the local WG2 documents define it (specs/oran/wg2):
//
//   - A1-P Consumer (O-RAN.WG2.TS.A1AP clause 5.2): the HTTP client of
//     the policy management API of A1AP Annex A.2 ({apiRoot}/A1-P/v2)
//     toward every configured Near-RT RIC, through the generated
//     bindings in codecs/gen/a1/policy (policy.go); it gives each policy
//     a notificationDestination under its receiver and takes the
//     PolicyStatusObject notifications there (status.go).
//   - A1-EI Producer (A1AP clause 5.3): the HTTP server of the
//     enrichment information API of Annex A.3 ({apiRoot}/A1-EI/v1)
//     through codecs/gen/a1/ei, offering the EI types it is configured
//     with (A1TD clause 9.2 schemas), validating job definitions and
//     results against them, and delivering job status notifications and
//     job results to the URIs the jobs carry (ei.go).
//
// Both inbound surfaces share one receiver (manager.go) behind a
// dedicated bearer credential: a minimal loopback listener in the
// dedicated-loopback mode, or the authentication-disabled dashboard in
// the non-production dashboard-auth-none mode.
//
// The ML model management API of A1AP Annex A.4 is not implemented; see
// codecs/api/openapi/a1/NOTES.md.
package a1
