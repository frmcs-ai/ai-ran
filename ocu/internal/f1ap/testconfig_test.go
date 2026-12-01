// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import "time"

func testUeTimerConfig(override UeTimerConfig) UeTimerConfig {
	cfg := UeTimerConfig{Setup: time.Second, Rel: time.Second, Mod: time.Second, QueueEntries: 16}
	if override.Setup != 0 {
		cfg.Setup = override.Setup
	}
	if override.Rel != 0 {
		cfg.Rel = override.Rel
	}
	if override.Mod != 0 {
		cfg.Mod = override.Mod
	}
	if override.QueueEntries != 0 {
		cfg.QueueEntries = override.QueueEntries
	}
	return cfg
}
