// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package xapp is the RIC's hosted-xApp API surface. xApps are
// pluggable applications (radio analytics, mobility optimisers, slice
// schedulers) that the Near-RT RIC exposes a stable contract to:
//
//	- subscribe to E2 Indications from one or more RAN functions.
//	- receive demuxed Indication payloads (KPM measurements, RC
//	  events, …).
//	- send Control Request actions back through the RIC.
//	- read/write A1 policy state.
//
// Transport: dual surface — gRPC for in-cluster xApps, HTTP/JSON for
// external ones. Both end up in the same dispatcher (xapp.Hub).
//
// Layout (to be populated):
//
//	hub.go        — central registry of connected xApps + routing.
//	api.proto     — gRPC service definition.
//	grpc.go       — gRPC server.
//	http.go       — HTTP/JSON adapter.
//	subscription.go — xApp ↔ E2 subscription glue.
//	control.go    — xApp ↔ E2 control glue.
package xapp
