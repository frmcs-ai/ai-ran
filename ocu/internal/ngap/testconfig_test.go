// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import "time"

func testUeTimerConfig(override UeTimerConfig) UeTimerConfig {
	cfg := UeTimerConfig{
		InitialCtxSetup: time.Second,
		Rel:             time.Second,
		Mod:             time.Second,
		QueueEntries:    16,
	}
	if override.InitialCtxSetup != 0 {
		cfg.InitialCtxSetup = override.InitialCtxSetup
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
