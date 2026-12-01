// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import "time"

// Timer IDs for the DU-side per-UE F1AP FSM. Each FSM instance has
// its own timer namespace.
//
// TS 38.473 §8.3 defines the UE-context procedures and their abnormal
// message semantics, but does not fix these local wall-clock guards.
const (
	TimerUeCtxSetup = "ue-ctx-setup"
	TimerUeCtxMod   = "ue-ctx-mod"
	TimerUeCtxRel   = "ue-ctx-rel"
)

// UeTimerConfig is populated only from validated deployment config.
type UeTimerConfig struct {
	Setup time.Duration
	Mod   time.Duration
	Rel   time.Duration
}
