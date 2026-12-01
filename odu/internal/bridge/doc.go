// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package bridge is the only place in the Go tree that imports C.
//
// It exposes two production responsibilities:
//
//   1. Control-plane cgo wrappers (Go → C). Called from control-plane
//      goroutines (NGAP/XnAP/RRC/O&M) to apply configuration: init EAL,
//      set up UE contexts, push DL RRC PDUs, update security keys,
//      drive RLC/MAC entity lifecycle, shut down. Each wrapper
//      validates inputs and enqueues a command onto the CP→UP ring
//      for the C CP-IPC thread to apply.
//
//   2. Event-drain goroutine (C → Go). A single goroutine pinned via
//      runtime.LockOSThread blocks on an eventfd. On wake it drains the
//      UP→CP ring, copies each fixed-layout event struct out of the
//      shared memory slot, and dispatches it to the appropriate FSM
//      via fsm.Machine.Send().
//
// In addition the package exports a set of per-packet **data-path
// primitives** (DLSDU / InjectULTB / HARQFeedback / RLCTMDEncode /
// RLCUMDEncode / RLCAMDEncode / RLCStatusEncode / RLCEntity* / MAC*).
// These are **TEST-ONLY**: they exist so the cross-layer TTCN-style
// regression tests in *_test.go can drive the C library from a Go
// harness. **Production runtime code must NEVER call them** — the
// user plane data path lives entirely inside C (liboduup.a / libodu
// up.a), driven by the CP-IPC worker the bridge spawns at Init.
//
// No other Go package imports "C". This is an absolute rule.
package bridge
