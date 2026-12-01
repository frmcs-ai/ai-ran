// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrm

import "time"

// newTicker uses the deployment-owned cadence and can be tested
// later by swapping the constructor — pure helper, no logic.
func newTicker(interval time.Duration) *time.Ticker { return time.NewTicker(interval) }
