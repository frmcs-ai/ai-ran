// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package smo hosts the Service Management and Orchestration role of
// the O-RAN architecture — the topmost northbound function in the
// monorepo, sibling of odu/, ocu/, and ric/. The SMO terminates O1
// (toward managed O-DU/O-CU/O-RU functions), O2 (toward O-Cloud),
// and A1 (toward Near-RT RIC); it hosts the Non-RT RIC framework
// (long-loop control, rApp lifecycle, A1 policy production), the
// Network Function Orchestrator (RAN NF instantiation/LCM), and
// the R1 interface that rApps consume.
//
// Layout:
//
//	smo/
//	  cmd/smo/         — SMO binary entrypoint
//	  internal/
//	    o1/            — O1 NETCONF/SSH client + VES collector;
//	                     CM/PM/FM toward O-DU/O-CU/O-RU managed
//	                     functions (O-RAN.WG10.O1-Interface).
//	    o2/            — O2ims (inventory, monitoring) and O2dms (ETSI NFV
//	                     profile, SOL 003 vnflcm) clients toward the
//	                     O-Cloud (O-RAN WG6 O2ims / O2dms documents).
//	    a1/            — A1 toward the Near-RT RICs (O-RAN.WG2.TS.A1AP,
//	                     specs/oran/wg2): A1-P Consumer (generated
//	                     codecs/gen/a1/policy client), policy status
//	                     notification receiver, A1-EI Producer server
//	                     (codecs/gen/a1/ei) with A1TD EI type schemas.
//	    nonrtric/      — Non-RT RIC framework: long-loop control,
//	                     AI/ML pipeline for rApps, A1 policy author
//	                     (O-RAN.WG2.NON-RT-RIC-ARCH).
//	    rapp/          — R1 interface + rApp hosting surface
//	                     (O-RAN.WG2.R1-GAP).
//	    nfo/           — Network Function Orchestrator: lifecycle
//	                     management of RAN NFs across O-Cloud
//	                     (O-RAN.WG6.ORCH-USE-CASES).
//	    oam/           — SMO-internal observability (FM/PM on its own
//	                     o1/o2/a1 clients, audit log, health probes).
//	    config/        — typed SMO config + YAML/env/flag loader.
//	  deploy/, packaging/
//
// Shared with odu/, ocu/, and ric/ at the repo root: codecs/, libs/,
// internal/sctp/, specs/. The O1 YANG models (codecs/gen/o1) and
// the O1 OpenAPI notification surface are shared with the managed
// side (odu/internal/oam, ocu/internal/oam); only the role
// (server-on-the-managed-function vs client-on-the-SMO) differs.
package smo
