// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import "time"

func testBearerTimerConfig(override BearerTimerConfig) BearerTimerConfig {
	cfg := BearerTimerConfig{Setup: time.Second, Mod: time.Second, Rel: time.Second, QueueEntries: 16}
	if override.Setup != 0 {
		cfg.Setup = override.Setup
	}
	if override.Mod != 0 {
		cfg.Mod = override.Mod
	}
	if override.Rel != 0 {
		cfg.Rel = override.Rel
	}
	if override.QueueEntries != 0 {
		cfg.QueueEntries = override.QueueEntries
	}
	return cfg
}
