// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package conflict implements local RIC conflict mitigation between competing
// xApp control actions. O-RAN.WG3.TR.ConMit-R004-v01.00 is informative rather
// than normative, so algorithms and policy values remain operator-controlled.
//
// Two classes:
//
//   - Direct conflict   — multiple xApps target the same RAN
//     parameter (e.g. PRB ratio for slice X).
//   - Indirect conflict — actions don't overlap but their effects do
//     (e.g. one xApp adjusts handover threshold,
//     another adjusts admission control).
//
// The implemented policy is priority-based with a first-writer tiebreak,
// configuration-owned incumbency expiry, and bounded decision history.
package conflict
