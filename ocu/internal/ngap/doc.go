// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package ngap implements NGAP (3GPP TS 38.413) toward the AMF over
// N2. The O-CU-CP originates NG Setup at association bring-up and
// owns every UE-associated NAS Transport procedure thereafter.
//
// Layout (mirrors odu/internal/e2ap):
//
//	wire.go        — NGAP-PDU envelope encode/decode helpers.
//	ies.go         — IE builders (NGSetupRequest, InitialUEMessage, …).
//	fsm.go         — NG Setup + UE-associated procedure state machines.
//	setup.go       — NG Setup Request initiator.
//	uecontext.go   — Per-UE context table + InitialContextSetup, etc.
//	ngap.go        — Manager: supervises sctp.Client, FSM, dispatch.
//
// PPID is 60 per IANA; SCTP stream 0 carries non-UE signalling and
// streams ≥ 1 are UE-associated. Codec backing comes from
// codecs/gen/ngap (asn1go-generated APER codec) — TS 38.413 §9.
package ngap
