// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package f1ap implements the CU-CP side of F1AP (TS 38.473) — the
// peer to odu/internal/f1ap. The CU is the F1 Setup responder, owns
// UE Context Setup / Release / Modification commands, and forwards
// DL RRC Message Transfers to the DU.
//
// Layout:
//
//	wire.go        — F1AP-PDU envelope encode/decode.
//	ies.go         — IE builders (F1SetupResponse, UEContextSetupRequest…).
//	fsm.go         — F1 Setup responder state machine.
//	setup.go       — F1 Setup procedure (CU side).
//	uecontext.go   — UE Context Setup/Release/Modification commands.
//	rrc_transfer.go — DL RRC Message Transfer initiator.
//	f1ap.go        — Manager: SCTP listener, FSM, dispatch.
//
// Codec backing is shared with odu/internal/f1ap via codecs/gen/f1ap;
// only the role / who-initiates differs. PPID 62.
package f1ap
