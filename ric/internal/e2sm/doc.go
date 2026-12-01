// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package e2sm hosts the Near-RT RIC consumer side of each E2 Service
// Model:
//
//	kpm/   — KPM consumer: subscribes per RAN function, accepts
//	         indications, demuxes by measurement type, fans out to
//	         xApps.
//	rc/    — RC consumer: builds Control Request PDUs from xApp
//	         policy decisions, sends them down to E2 Nodes, awaits
//	         Acknowledge / Failure.
//	ni/    — NI consumer backed by the checked-in ASN.1 APER codec.
//
// Each sub-package follows the same interface contract so the e2ap/
// dispatcher can route an inbound indication by RANFunctionID to the
// right consumer without caring which SM it is. E2SM-LLC and E2SM-CCC are
// unavailable until their local normative ASN.1/JSON models have complete,
// audited wire paths; no proprietary packed or JSON fallback is accepted.
package e2sm
