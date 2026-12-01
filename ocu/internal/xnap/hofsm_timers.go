// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	"fmt"
	"time"
)

// Timer IDs for the per-UE XnAP handover FSM. Checked-in TS 38.423 v19.3.0
// clause 8.2.1 defines the handover preparation procedure but does not select
// these local guard durations or the process queue capacity; all three are
// therefore mandatory deployment policy.
const (
	TimerHandoverPrep = "ho-prep" // guard for §8.2.1.4
	TimerHandoverExec = "ho-exec" // post-Ack execution guard
)

// HOTimerConfig is mandatory local handover-guard and queue policy.
type HOTimerConfig struct {
	Prep         time.Duration `yaml:"preparation_timeout"`
	Exec         time.Duration `yaml:"execution_timeout"`
	QueueEntries int           `yaml:"fsm_queue_entries"`
}

func (c HOTimerConfig) Validate() error {
	if c.Prep <= 0 || c.Exec <= 0 || c.QueueEntries <= 0 {
		return fmt.Errorf("all guard timers and fsm_queue_entries must be positive")
	}
	return nil
}

func (c HOTimerConfig) prep() time.Duration { return c.Prep }
func (c HOTimerConfig) exec() time.Duration { return c.Exec }
