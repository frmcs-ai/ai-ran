// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package oam holds the O-CU side of O1: NETCONF/SSH server bound to
// CU-specific YANG models, plus FM (active alarms) and PM (granularity-
// period counter collection) feeders. Where odu/internal/oam handles
// DU-shaped alarms (cell radio failures, MAC HARQ stalls), ocu/internal
// /oam covers CU-shaped events (NG association loss, AMF reachability,
// PDU session setup failures, handover failure stats).
//
// Layout (each will grow into the same shape as odu/internal/oam):
//
//	netconf/   — SSH listener, hello, RPC dispatch, datastore.
//	fm/        — Active alarm store + fanout.
//	pm/        — Counter collector + ring buffer.
package oam
