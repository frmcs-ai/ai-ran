// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package e2ap is the O-CU-CP side of E2AP toward the Near-RT RIC.
// Mirrors odu/internal/e2ap in structure but advertises a different
// set of E2 service models — KPM at cell + UE granularity (the CU
// sees PDCP-level counters), RC for connection-mode control actions
// the CU can act on directly (handover, dual-connectivity).
//
// We don't fork the per-PDU codec — odu and ocu share
// codecs/gen/e2ap. The Manager / FSM / handlers are role-specific;
// each is small enough that copying the odu/ shape and pruning DU-
// only service-model glue is the right move.
package e2ap
