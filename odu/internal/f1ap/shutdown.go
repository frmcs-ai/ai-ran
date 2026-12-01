// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"context"
	"time"
)

// GracefulStop performs an orderly F1 association teardown:
//
//  1. Send F1 Removal Request and wait briefly for Response.
//  2. Tear down the SCTP client + FSM.
//
// Used by the supervisor before process exit so the CU sees a clean
// disconnect instead of an SCTP RST.
func (m *Manager) GracefulStop(ctx context.Context) {
	if m.Connected() {
		// Best-effort: errors are logged inside SendF1RemovalRequest.
		_ = m.SendF1RemovalRequest()
		// TS 38.473 §8.2.8.2 says the CU replies with F1 REMOVAL
		// RESPONSE before the DU may remove the TNL association, but it
		// sets no wall-clock value. Bound this best-effort shutdown with
		// the explicit local wait policy.
		select {
		case <-ctx.Done():
		case <-time.After(m.gracefulStopWait):
		}
	}
	m.Stop()
}

// BackoffForTimeToWait returns the backoff a supervisor should apply
// after an F1 Setup Failure. TS 38.473 §8.2.3.3 makes a received
// Time To Wait a mandatory minimum. When that optional IE is absent
// or reserved, the configured local policy is returned.
func (m *Manager) BackoffForTimeToWait() time.Duration {
	info := m.LastSetupFailure()
	if info == nil {
		return m.timers.MissingTimeToWait
	}
	if info.TimeToWaitSec <= 0 {
		return m.timers.MissingTimeToWait
	}
	return time.Duration(info.TimeToWaitSec) * time.Second
}
