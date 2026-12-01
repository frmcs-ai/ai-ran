// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import "time"

func testHOTimerConfig(override HOTimerConfig) HOTimerConfig {
	cfg := HOTimerConfig{Prep: time.Second, Exec: time.Second, QueueEntries: 16}
	if override.Prep != 0 {
		cfg.Prep = override.Prep
	}
	if override.Exec != 0 {
		cfg.Exec = override.Exec
	}
	if override.QueueEntries != 0 {
		cfg.QueueEntries = override.QueueEntries
	}
	return cfg
}
