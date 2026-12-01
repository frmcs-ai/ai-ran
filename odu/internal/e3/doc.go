// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package e3 is the O-DU's real-time dApp surface: the third O-RAN
// control loop (< 10 ms, DU-local) under the SMO's R1/rApps
// (smo/internal/rapp) and the Near-RT RIC's E2/xApps
// (ric/internal/xapp).
//
// E3 is pre-standard. The wire contract implemented here is the
// research-track de-facto standard the NVIDIA Aerial ACAR "pre-standard
// E3" also follows — wineslab/libe3 e3ap-1.0.0 (see specs/oran/e3/ and
// codecs/api/asn1/e3ap/):
//
//   - Three channels, RAN binds / dApp connects: setup (:9990),
//     dApp→RAN inbound (:9999), RAN→dApp outbound broadcast (:9991).
//   - APER-encoded E3-PDU (codecs/gen/e3ap). RAN→dApp messages carry
//     a 4-byte big-endian length prefix; dApp→RAN messages and the
//     setup request are raw (one PDU per recv, NODELAY assumed).
//   - Setup handshake allocates the dApp ID and advertises the RAN
//     function list; subscriptions then select a RAN function's
//     telemetry/control IDs and a periodicity, and indications fan
//     out on the broadcast channel (dApps filter by dApp ID).
//
// The package is pure Go (no cgo): the FAPI-boundary feed arrives via
// the Lake, which cmd/odu fills from the bridge event drain (nFAPI
// RX_Data.indication summaries, BSR-driven UL grants, UL/DL DRB SDU
// deliveries, UE identity bindings). Service models:
//
//   - FRMCS-SM (codecs/gen/e3sm-frmcs): per-tick MAC/scheduler
//     telemetry out, rail QoS controls in — the controls land on the
//     same RRM cell levers E2SM-RC drives (QoS-hint table, PRB
//     ceiling), one loop-tier faster.
//   - AERIAL-SM (codecs/gen/e3sm-aerial): L1 I/Q capture stream from
//     the acceleration seam (accel/), pyAerial Data-Lake shaped. The
//     CPU provider synthesizes pseudo-I/Q from UL TBs; the cuPHY
//     provider (build tag "aerial") attaches the real Aerial Data
//     Lake when GPU hardware is present.
package e3
