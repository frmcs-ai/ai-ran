// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package rapp is the SMO's R1 surface: a stable contract that rApps
// connect to in order to participate in long-loop RAN control. Per
// O-RAN.WG2.R1-GAP, R1 exposes service categories:
//
//   - Data Access      — read PM/FM/CM data from the SMO data lake
//                        (O1 streams aggregated by smo/internal/o1).
//   - AI/ML Workflow   — train/deploy/observe ML models via the
//                        nonrtric/ml pipeline.
//   - A1 Policy Mgmt   — request A1-P policy creation/update;
//                        forwarded to smo/internal/a1.
//   - Service Mgmt and Exposure — discovery of available R1 services.
//   - O1-related       — selective O1 operations exposed to rApps.
//
// Transport: dual surface — gRPC for in-cluster rApps, HTTP/JSON
// for external ones. Both end up in the same dispatcher (rapp.Hub),
// matching the xapp.Hub pattern in ric/internal/xapp.
//
// Layout (to be populated):
//
//	hub.go           — central registry of connected rApps + routing.
//	api.proto        — gRPC service definition (mirrors ric xapp).
//	grpc.go          — gRPC server.
//	http.go          — HTTP/JSON adapter.
//	services/        — one file per R1 service category.
package rapp
