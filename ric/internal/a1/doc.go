// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package a1 is the Near-RT RIC's side of the O-RAN A1 interface as the
// local WG2 documents define it (specs/oran/wg2):
//
//   - A1-P Producer (O-RAN.WG2.TS.A1AP clause 5.2): this package serves
//     the policy management API of A1AP Annex A.2 ({apiRoot}/A1-P/v2)
//     through the generated bindings in codecs/gen/a1/policy, offers the
//     policy types it is configured with (A1TD clause 7.2 identifiers)
//     with their A1TD schemas, validates every policy against its type's
//     schema, and notifies policy status to the notificationDestination
//     the A1-P Consumer gave (clause 5.2.4.8).
//   - A1-EI Consumer (A1AP clause 5.3): the Near-RT RIC is the HTTP
//     client of the enrichment information service the Non-RT RIC
//     produces; no xApp of this RIC consumes EI yet, so no EI job is
//     created from here.
//
// The ML model management API of A1AP Annex A.4 is not implemented; see
// codecs/api/openapi/a1/NOTES.md.
package a1
