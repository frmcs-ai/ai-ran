// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package sdap implements SDAP (TS 37.324) — Service Data Adaptation
// Protocol — running in the O-CU-UP. SDAP maps QoS flows (from the
// 5GC) onto DRBs (on the radio bearer) and adds the optional 1-byte
// SDAP header for flow identification.
//
// Layout to be filled in:
//
//	entity.go      — per-PDU-session SDAP entity (one per session).
//	flowmap.go     — QFI → DRB binding table.
//	header.go      — SDAP DL/UL header encode/decode (1 byte each).
package sdap
