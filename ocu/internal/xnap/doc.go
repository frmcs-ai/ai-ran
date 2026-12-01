// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package xnap implements XnAP (3GPP TS 38.423) toward peer gNBs.
// The O-CU-CP uses Xn-C for inter-gNB handover, dual-connectivity
// setup, and Xn Setup. Xn-U is a GTP-U flow handled by gtpu/.
//
// Layout:
//
//	wire.go        — XnAP-PDU envelope encode/decode.
//	ies.go         — IE builders (XnSetupRequest, HandoverRequest…).
//	fsm.go         — Xn Setup + per-peer FSM.
//	setup.go       — Xn Setup procedure (initiator + responder).
//	xnap.go        — PeerManager: one supervisor per configured peer.
//
// PPID 61, SCTP stream 0 for non-UE / stream ≥1 for UE-associated.
// Codec backing: codecs/gen/xnap.
package xnap
