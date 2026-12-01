// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package nfo is the Network Function Orchestrator: lifecycle
// management of RAN network functions across the O-Cloud. Per
// O-RAN.WG6.ORCH-USE-CASES, NFO is the SMO entity that:
//
//   - Instantiates RAN NFs (O-DU, O-CU-CP, O-CU-UP, Near-RT RIC) as VNF
//     instances through each deployment manager's O2dms
//     (O2dms_DeploymentLifecycle, ETSI GS NFV-SOL 003 vnflcm;
//     smo/internal/o2).
//   - Reconciles the desired set (name, deployment manager, vnfdId,
//     additional parameters) against the VNF instances the deployment
//     managers report: create + instantiate what is missing, terminate and
//     delete what is not desired.
//   - Requests scale / heal tasks on a named instance for Non-RT RIC
//     closed-loop decisions or operator intents.
//
// O1 onboarding is deliberately outside this package. The versioned topology
// document owns managed identities, relationships, endpoint credentials, and
// activation preflight; an O2 endpoint is never promoted implicitly.
//
// Layout:
//
//	orchestrator.go  — reconciliation loop: desired vs observed.
//	retry.go         — per-desired-entry backoff.
//	scale.go         — scale / heal task requests.
//	validate.go      — desired-entry invariants.
package nfo
