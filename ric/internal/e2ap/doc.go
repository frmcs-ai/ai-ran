// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package e2ap is the Near-RT RIC side of the E2 interface — the
// peer of odu/internal/e2ap and (when written) ocu/internal/e2ap.
// The RIC is the SERVER role: it binds, accepts E2 association
// requests from E2 Nodes, answers E2 Setup, and drives RIC
// Subscription / Control procedures while consuming the resulting
// RIC Indications.
//
// Layout:
//
//	wire.go         — E2AP-PDU envelope encode/decode (shared shape
//	                   with odu/internal/e2ap/wire.go).
//	fsm.go          — per-association E2 Setup state machine
//	                   (DOWN -> SETUP_RECEIVED -> CONNECTED).
//	setup.go        — accept-side E2 Setup Response builder.
//	subscription.go — RIC Subscription Request initiator + Response
//	                   handler.
//	control.go      — RIC Control Request initiator + outcome handler.
//	indication.go   — RIC Indication consumer; route by RANFunctionID.
//	node.go         — per-E2-Node table keyed by GlobalE2NodeID,
//	                   plus association tracking on top of the
//	                   internal/sctp.Server.
//	e2ap.go         — Manager: supervises one Server, runs FSMs,
//	                   dispatches PDUs.
//
// SCTP PPID is mandatory local configuration. Codec backing:
// codecs/gen/e2ap.
//
// Local authorities are O-RAN.WG3.TS.E2GAP-R004-v08.00,
// O-RAN.WG3.TS.E2AP-R004-v08.00, and O-RAN.WG3.TS.E2SM-R004-v07.00 under
// specs/oran/wg3/e2. Clause labels describe implemented protocol coverage;
// they do not by themselves certify complete E2 support.
// Runtime timings, capacities, stream counts, and admission policy are explicit
// local/SMO configuration.
package e2ap
