// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package o2 is the SMO-side consumer of the O2 interface toward an
// O-Cloud, implemented against the locally checked-in documents:
//
//   - O-RAN.WG6.TS.O2IMS-INTERFACE-R005-v12.00: the
//     O2ims_InfrastructureInventory (2.0.0) and
//     O2ims_InfrastructureMonitoring (2.1.0) Service APIs, produced by the
//     O-Cloud at {apiRoot}/O2ims_infrastructureInventory/v2 and
//     {apiRoot}/O2ims_infrastructureMonitoring/v2;
//   - O-RAN.WG6.TS.O2DMS-INTERFACE-ETSI-NFV-PROFILE-R005-v10.00: the
//     O2dms_DeploymentLifecycle Service API (2.14.0), ETSI GS NFV-SOL 003
//     V5.1.1 vnflcm, produced by each deployment manager at
//     {serviceUri}/vnflcm/v2 where serviceUri is the
//     DeploymentManagerInfo.serviceUri read from the inventory;
//   - ETSI GS NFV-SOL 013 V3.3.1 for the common provisions: the Version
//     header on every request, ProblemDetails on errors, attribute-based
//     filtering and attribute selectors on container queries.
//
// Rules the package enforces: one client method per resource method; only
// the status codes the documents list are accepted; every decoded object
// is validated against the required attributes of its data type; bodies
// are bounded, redirects are refused, and authentication is a file-backed
// bearer token or none — deployment policy, since the documents declare
// no security scheme for this lab.
//
// The Manager keeps the inventory and alarm snapshot of the configured
// O-Cloud, resolves deployment managers to their O2dms clients, and holds
// the SMO's VNF package catalog (the on-boarded packages the SMO can
// instantiate; the ETSI NFV profile carries no package management API, so
// the catalog is the SMO's own copy of the artifacts).
//
// Callbacks are the SMO's notification endpoints for the three
// subscription kinds; the O2dms endpoint also answers the GET test of
// ETSI GS NFV-SOL 003 clause 5.4.20.3.2.
package o2
