// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package rrc implements Radio Resource Control (TS 38.331) procedures
// from the O-CU-CP side. The CU-CP terminates RRC; the DU's only RRC
// role is to ferry SRB PDUs over F1.
//
// Sub-packages we plan to grow into:
//
//	asn1/        — RRC PDU encode/decode (TS 38.331 §6 ASN.1 module).
//	conn/        — RRC connection lifecycle: RRC Setup, RRC Reconfiguration,
//	               Re-establishment, Resume, Release.
//	meas/        — Measurement Configuration / Reports.
//	mob/         — Handover preparation, ConnectionReconfiguration with
//	               mobilityControlInfo, Conditional HO.
//	sec/         — Security mode command, AS keys derivation.
//	cell/        — Cell broadcast (SIB1/MIB), Paging assembly.
//	edt/         — Early Data Transmission optimisations.
//	urllc/       — URLLC QoS configuration.
package rrc
