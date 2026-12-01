// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import "time"

// Timer IDs for the per-subscription E2AP RIC FSM.
//
// O-RAN.WG3.TS.E2AP-R004-v08.00 defines the procedures. These timer IDs name
// implementation guards only; durations are mandatory deployment policy
// supplied by local/SMO configuration.
const (
	TimerSubscription       = "ric-sub"
	TimerSubscriptionDelete = "ric-sub-delete"
)

// SubTimerConfig is populated only from validated local/SMO deployment policy.
type SubTimerConfig struct {
	Subscription time.Duration
	Delete       time.Duration
}

func (c SubTimerConfig) sub() time.Duration {
	return c.Subscription
}
func (c SubTimerConfig) del() time.Duration {
	return c.Delete
}
