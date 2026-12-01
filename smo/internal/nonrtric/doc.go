// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package nonrtric hosts the Non-RT RIC framework — the long-loop
// (>= 1s) counterpart to the Near-RT RIC. The Non-RT RIC sits inside the
// SMO and, through the A1 interface of the local WG2 documents
// (specs/oran/wg2), realises operator intents as A1 policies:
//
//   - intent.go — an intent names an A1TD policy type identifier and a
//     PolicyObject; the reconcile loop PUTs it on every Near-RT RIC
//     through the A1-P Consumer (smo/internal/a1) and reads the policy
//     status back (A1AP clauses 5.2.4.3, 5.2.4.4, 5.2.4.7).
//   - closedloop.go — the PolicyStatusObject each producer notifies
//     (clause 5.2.4.8) or returns is kept per (RIC, policy); a policy
//     reported NOT_ENFORCED for the configured number of observations
//     triggers a re-realisation.
//   - policy_view.go — the dashboard projections of the policies and of
//     the policy types each RIC offers with their schemas.
//
// Enrichment information is produced by the A1-EI Producer in
// smo/internal/a1, not here: the EI jobs are created by the Near-RT RIC
// (the A1-EI Consumer) and this framework holds nothing for them.
package nonrtric
