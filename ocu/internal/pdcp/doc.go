// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package pdcp implements PDCP entities (TS 38.323) for the O-CU-UP
// user plane and the CU-CP control plane (SRB encryption / integrity).
//
// Responsibilities:
//
//   - COUNT maintenance (HFN + SN).
//   - Header compression (ROHC, TS 38.323 §5.7) — pluggable.
//   - Explicit null security plus AES-based NEA2/NIA2. The C trust
//     boundary rejects NEA1/NEA3 and NIA1/NIA3 because this build has
//     no SNOW-3G or ZUC implementation.
//   - Reordering window + retransmission per §5.2.
//   - Status reporting for AM-mode bearers.
//
// Layout to be filled in:
//
//	entity.go      — per-bearer PDCP entity.
//	header.go      — PDCP header encode/decode.
//	crypto.go      — AS-key-bound encryption + integrity primitives.
//	reorder.go     — receive window + reordering timer.
package pdcp
