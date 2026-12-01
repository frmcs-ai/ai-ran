// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import "time"

// Timer IDs for the DU-side per-subscription FSM.
//
// O-RAN.WG3.TS.E2AP-R004-v08.00 defines the procedures. These timer IDs name
// implementation guards only; durations are mandatory deployment policy
// supplied by local/SMO configuration.
const (
	TimerSubscription       = "e2-sub"        // guard for §8.2.1.4
	TimerSubscriptionDelete = "e2-sub-delete" // guard for §8.2.2.4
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
