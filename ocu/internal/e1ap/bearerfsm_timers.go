// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"fmt"
	"time"
)

// Timer IDs for the per-bearer E1AP Bearer Context FSM. Durations and queue
// capacity are local deployment policy, not wire values. Local TS 37.483
// v19.3.0 specifies the procedures but does not select these implementation
// guard durations or queue capacity.
const (
	TimerBearerSetup = "e1-bearer-setup" // guard for §8.3.1.4
	TimerBearerMod   = "e1-bearer-mod"   // guard for §8.3.2.4
	TimerBearerRel   = "e1-bearer-rel"   // guard for §8.3.4.3
)

// BearerTimerConfig is mandatory local procedure-guard and queue policy.
type BearerTimerConfig struct {
	Setup        time.Duration `yaml:"setup_timeout"`
	Mod          time.Duration `yaml:"modification_timeout"`
	Rel          time.Duration `yaml:"release_timeout"`
	QueueEntries int           `yaml:"fsm_queue_entries"`
}

func (c BearerTimerConfig) Validate() error {
	if c.Setup <= 0 || c.Mod <= 0 || c.Rel <= 0 || c.QueueEntries <= 0 {
		return fmt.Errorf("all guard timers and fsm_queue_entries must be positive")
	}
	return nil
}

func (c BearerTimerConfig) setup() time.Duration { return c.Setup }
func (c BearerTimerConfig) mod() time.Duration   { return c.Mod }
func (c BearerTimerConfig) rel() time.Duration   { return c.Rel }
