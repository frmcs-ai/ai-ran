// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package ric hosts the Near-RT RIC role in the O-RAN architecture —
// the sibling of odu/ and ocu/ in this monorepo. It terminates the
// E2 interface from E2 Nodes (O-DU, O-CU-CP), runs E2 Service Model
// consumers, exposes xApp and A1 surfaces, and reports up to SMO via
// O1.
//
// Layout:
//
//	ric/
//	  cmd/ric/         — RIC binary entrypoint
//	  internal/
//	    e2ap/          — RIC-side E2AP server; accepts E2 association
//	                     requests using the checked-in generated codec contract.
//	    e2sm/          — schema-backed service-model consumers: KPM, RC, NI.
//	    xapp/          — hosted xApp API surface (gRPC + HTTP).
//	    a1/            — A1 northbound from Non-RT RIC (policies,
//	                     enrichment information).
//	    oam/           — RIC-side O1 / FM / PM.
//	    conflict/      — locally configured conflict policy between xApp
//	                     control actions.
//	    config/        — typed RIC config + YAML/env/flag loader.
//	  deploy/, packaging/
//
// E2 authority is the version-pinned corpus in specs/oran/wg3/e2. Support is
// limited to the implemented, schema-backed procedures and service models;
// deployment timings, admission IDs, and decoder bindings are configuration.
// Shared with odu/ and ocu/ at the repo root: codecs/, libs/,
// internal/sctp/, specs/. The E2 protocol envelope (codecs/gen/e2ap)
// is shared with both the DU side (odu/internal/e2ap) and the CU
// side (ocu/internal/e2ap, future). Only the role / who-initiates
// differs.
package ric
