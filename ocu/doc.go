// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package ocu hosts the O-CU role of the O-RAN gNB split: O-CU-CP
// (control plane) and O-CU-UP (user plane), packaged as sibling
// binaries under ocu/cmd/. The two share generated codecs and the
// SCTP transport at the repo root; everything CU-specific lives
// under this directory.
//
// Layout:
//
//	ocu/
//	  cmd/
//	    ocu-cp/      — O-CU-CP binary (NG-C, F1-C, Xn-C, E1, E2)
//	    ocu-up/      — O-CU-UP binary (F1-U, NG-U, E1)
//	  internal/
//	    ngap/        — NGAP toward AMF (TS 38.413)
//	    xnap/        — XnAP toward peer gNBs (TS 38.423)
//	    e1ap/        — E1AP between CU-CP and CU-UP (TS 37.483)
//	    f1ap/        — F1AP toward DU (CU role; cf. odu/internal/f1ap)
//	    rrc/         — RRC procedures + ASN.1 (TS 38.331)
//	    pdcp/        — PDCP entities (TS 38.323)
//	    sdap/        — SDAP QoS flow mapping (TS 37.324)
//	    gtpu/        — GTP-U user-plane tunnels (TS 29.281)
//	    e2ap/        — E2AP toward Near-RT RIC (O-CU role)
//	    oam/         — CU-side O1 / FM / PM
//	    config/      — CU config types + YAML/env/flag loader
//	  deploy/, packaging/
//
// Shared with odu/ at the repo root: codecs/, libs/, internal/sctp/,
// specs/. The CU and DU sides of each shared protocol (F1AP, E2AP)
// import the same generated PDU types but implement different
// procedure roles on top.
package ocu
