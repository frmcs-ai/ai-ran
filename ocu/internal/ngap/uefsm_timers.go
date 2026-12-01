// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"fmt"
	"time"
)

// Timer IDs for the per-UE NGAP UE Context FSM. Each FSM instance has its
// own timer namespace. Durations and queue capacity are local deployment
// policy, not wire values. Local TS 38.413 v19.3.0 specifies the procedures
// but does not select these implementation guard durations or queue capacity.
const (
	TimerInitialCtxSetup = "ng-init-ctx-setup" // guard for §8.3.1.4
	TimerUeCtxRel        = "ng-ue-ctx-rel"     // guard for §8.3.3.4
	TimerUeCtxMod        = "ng-ue-ctx-mod"     // guard for §8.3.4.4
)

// UeTimerConfig is mandatory local procedure-guard and queue policy.
type UeTimerConfig struct {
	InitialCtxSetup time.Duration `yaml:"initial_context_setup_timeout"`
	Rel             time.Duration `yaml:"context_release_timeout"`
	Mod             time.Duration `yaml:"context_modification_timeout"`
	QueueEntries    int           `yaml:"fsm_queue_entries"`
}

func (c UeTimerConfig) Validate() error {
	if c.InitialCtxSetup <= 0 || c.Rel <= 0 || c.Mod <= 0 || c.QueueEntries <= 0 {
		return fmt.Errorf("all guard timers and fsm_queue_entries must be positive")
	}
	return nil
}

func (c UeTimerConfig) initCtx() time.Duration { return c.InitialCtxSetup }
func (c UeTimerConfig) rel() time.Duration     { return c.Rel }
func (c UeTimerConfig) mod() time.Duration     { return c.Mod }
