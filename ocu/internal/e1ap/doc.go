// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package e1ap implements E1AP (3GPP TS 37.483) between O-CU-CP and
// O-CU-UP. Procedures the O-CU-CP originates: E1 Setup, Bearer
// Context Setup / Modification / Release, gNB-CU-UP Configuration
// Update Acknowledge.
//
// Layout:
//
//	wire.go        — E1AP-PDU envelope encode/decode.
//	ies.go         — IE builders.
//	fsm.go         — E1 Setup + Bearer Context lifecycle.
//	setup.go       — E1 Setup procedure.
//	bearer.go      — Bearer Context table + handlers.
//	e1ap.go        — Manager: supervises the CP↔UP SCTP association.
//
// PPID 64. Codec backing: codecs/gen/e1ap.
package e1ap
