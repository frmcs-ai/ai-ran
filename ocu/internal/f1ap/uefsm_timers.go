// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"fmt"
	"time"
)

// Timer IDs for the per-UE F1AP UE Context FSM. Each FSM instance has its
// own timer namespace. Durations and queue capacity are local deployment
// policy, not wire values. Local TS 38.473 v19.3.0 specifies the procedures
// but does not select these implementation guard durations or queue capacity.
const (
	TimerUeCtxSetup = "ue-ctx-setup" // guard for §8.3.1 (Setup Response)
	TimerUeCtxRel   = "ue-ctx-rel"   // guard for §8.3.3 (Release Complete)
	TimerUeCtxMod   = "ue-ctx-mod"   // guard for §8.3.4 (Modification Response)
)

// UeTimerConfig is mandatory local procedure-guard and queue policy.
type UeTimerConfig struct {
	Setup        time.Duration `yaml:"setup_timeout"`
	Rel          time.Duration `yaml:"release_timeout"`
	Mod          time.Duration `yaml:"modification_timeout"`
	QueueEntries int           `yaml:"fsm_queue_entries"`
}

func (c UeTimerConfig) Validate() error {
	if c.Setup <= 0 || c.Rel <= 0 || c.Mod <= 0 || c.QueueEntries <= 0 {
		return fmt.Errorf("all guard timers and fsm_queue_entries must be positive")
	}
	return nil
}

func (c UeTimerConfig) setup() time.Duration { return c.Setup }
func (c UeTimerConfig) rel() time.Duration   { return c.Rel }
func (c UeTimerConfig) mod() time.Duration   { return c.Mod }
