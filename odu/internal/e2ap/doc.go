// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package e2ap implements E2AP (O-RAN WG3) toward the Near-RT RIC,
// plus dispatchers for the supported E2 service models: KPM, RC, NI,
// and the JSON-based CCC.
//
// Local authorities are the version-pinned E2GAP, E2AP, E2SM, and specialized
// service-model documents under specs/oran/wg3/e2. Range and shape checks also
// enforce the generated ASN.1 bindings and configured peer profile; support is
// limited to the procedures and service-model formats implemented here.
// Layout:
//
//	wire.go          — E2AP-PDU envelope encode/decode + PPID.
//	fsm.go           — E2 Setup state machine (libs/fsm).
//	setup.go         — E2 Setup Request initiator.
//	subscription.go  — RIC Subscription / Modification / Delete handlers.
//	indication.go    — RIC Indication producer; KPM measurement hooks.
//	control.go       — RIC Control Request handler; RC action dispatch.
//	e2ap.go          — Manager: supervises sctp.Client, FSM, routes PDUs.
package e2ap
