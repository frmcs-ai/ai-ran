// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package o1 is the SMO-side O1 client surface toward managed RAN
// functions (O-DU, O-CU, O-RU). O1 carries three transport profiles
// per O-RAN.WG10.O1-Interface:
//
//   - NETCONF/SSH    — CM (configuration management): edit-config,
//     get-config, get, lock; subscribe to
//     notifications for state changes.
//   - VES over HTTPS — FM/PM streaming (faults, alarms, periodic
//     counters) from each managed function up to
//     the SMO's VES collector.
//   - File transfer  — bulk PM dumps (operator-defined cadence).
//
// The SMO is the NETCONF *client*; managed functions are servers.
// This is the mirror of odu/internal/oam and ocu/internal/oam — same
// YANG (codecs/gen/o1/*), opposite role.
//
// Layout:
//
//	client.go        — per-target NETCONF/SSH session + RPC layer.
//	manager.go       — fan-out across topology-projected O1 components;
//	                   auto-redial; tracks per-target session state.
//	hello.go         — capabilities exchange; capability gating.
//	subscribe.go     — NETCONF event subscriptions (RFC 5277 + RFC
//	                   8639) feeding into the SMO event bus.
//	cm.go            — CM operations on top of the o1-data-models
//	                   YANG bindings (codecs/gen/o1/o1-data-models).
//	ves.go           — VES collector HTTP endpoint; demux events
//	                   into FM/PM streams per managed function.
//	pmfetch.go       — bulk PM file fetch over SFTP.
//	error_summary.go — operator-facing NETCONF error summaries.
//
// References:
//
//	codecs/api/yang/{o1-common, o1-data-models, teiv-dm}
//	codecs/gen/o1/{o1-common, o1-data-models, teiv-dm, openapi}
//	codecs/api/openapi/o1-interface/O1_Notifications.yaml
package o1
