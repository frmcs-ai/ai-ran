// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"context"
	"time"
)

// GracefulStop sends E2 Removal Request and waits for the configured local
// deployment-policy bound before tearing down. O-RAN.WG3.TS.E2AP-R004-v08.00
// governs the procedure but does not supply this deployment wall-clock limit.
func (m *Manager) GracefulStop(ctx context.Context) {
	if m.Connected() {
		_ = m.SendE2RemovalRequest()
		select {
		case <-ctx.Done():
		case <-time.After(m.cfg.GracefulStopWait):
		}
	}
	m.Stop()
}

// BackoffForTimeToWait returns the peer-provided interval when usable. If the
// optional value is absent or reserved, the explicit local deployment policy
// is used; there is no built-in fallback.
func (m *Manager) BackoffForTimeToWait() time.Duration {
	info := m.LastSetupFailure()
	if info == nil {
		return m.cfg.SetupMissingTimeToWait
	}
	if info.TimeToWaitSec <= 0 {
		return m.cfg.SetupMissingTimeToWait
	}
	return time.Duration(info.TimeToWaitSec) * time.Second
}
