// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package f1ap implements F1AP (TS 38.473) toward the CU-CP.
//
// Layout:
//
//	wire.go        — F1AP-PDU envelope encode/decode helpers.
//	ies.go         — IE builders (F1SetupRequest mandatory IEs).
//	fsm.go         — F1 Setup state machine (libs/fsm).
//	setup.go       — F1 Setup procedure (initiator side).
//	uecontext.go   — UE Context table + Initial UL RRC, UE-Context
//	                  Setup / Release / Modification handlers.
//	f1ap.go        — Manager: supervises sctp.Client + FSM, dispatches
//	                  inbound PDUs by procedure code.
//
// Wire format reference: TS 38.473 §9, with the open-type body
// handled by codecs/gen/f1ap (asn1go-generated APER codec).
package f1ap
