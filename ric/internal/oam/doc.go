// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package oam holds the RIC-side O1 surface: NETCONF/SSH server bound
// to RIC-specific YANG (xApp inventory, E2 association state, slice
// policy state), plus FM (alarms on E2 associations going down,
// subscription failures, conflict events) and PM (per-RAN-function
// throughput of indications, control success rate).
//
// Same shape as odu/internal/oam — reuses internal/sctp for NETCONF
// transport plumbing and the netconf framing helpers under
// odu/internal/oam/netconf when those get hoisted to a shared
// location.
package oam
