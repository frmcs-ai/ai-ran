// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package deploymentmanager is the O-Cloud of one gNB host: it produces the
// O2 interfaces the locally checked-in O-RAN WG6 documents define, on top
// of NF deployment packages and systemd.
//
// Interfaces produced (all at the one apiRoot of vendor.apiRoot):
//
//   - O2ims_InfrastructureInventory Service API 2.0.0
//     (O-RAN.WG6.TS.O2IMS-INTERFACE-R005-v12.00 clause 3.2):
//     {apiRoot}/O2ims_infrastructureInventory/v2 — the O-Cloud, its
//     locations, sites, resource types with alarm dictionaries, resource
//     pools and resources, this deployment manager, and inventory
//     subscriptions with Inventory Change Notifications.
//   - O2ims_InfrastructureMonitoring Service API 2.1.0 (clause 3.3):
//     {apiRoot}/O2ims_infrastructureMonitoring/v2 — the alarm list,
//     acknowledge/clear, purge task operations, alarm subscriptions with
//     Alarm Change Notifications, and the alarm service configuration.
//   - O2dms_DeploymentLifecycle Service API 2.14.0
//     (O-RAN.WG6.TS.O2DMS-INTERFACE-ETSI-NFV-PROFILE-R005-v10.00 clause 5,
//     profiling ETSI GS NFV-SOL 003 V5.1.1 clause 5 "vnflcm"):
//     {apiRoot}/vnflcm/v2 — VNF instances (one per NF Deployment), the
//     instantiate/terminate/heal task resources, VNF LCM operation
//     occurrences with retry/rollback/fail/cancel, and subscriptions with
//     VNF LCM notifications.
//
// Common provisions come from ETSI GS NFV-SOL 013 V3.3.1 as the O-RAN
// documents reference it: attribute-based filtering (clause 5.2),
// attribute selectors (5.3), the error response for large query results
// (5.4.2.2), ProblemDetails error reporting (6), API version resources and
// the Version header (9).
//
// Realization on the host (everything under `vendor` keys and vendor
// package fields is a vendor definition, spelled in the documents' style):
//
//   - a VNF package is a tar-gzip artifact fetched from the artifact
//     repository, verified by digest, and unpacked into the artifact store;
//     its manifest is the VNFD-derived data the API needs (vnfdId, provider,
//     product, versions, one deployment flavour, VDUs, external CPs);
//   - a VDU is realized as systemd units; a VNFC is one VDU instance;
//   - the host is one O-Cloud resource pool with declared resources; the
//     alarm this O-Cloud raises is a VNFC unit not being active.
package deploymentmanager
