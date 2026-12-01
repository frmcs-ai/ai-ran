// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import (
	"testing"
	"time"
)

func TestBackoffCap(t *testing.T) {
	bo := newBackoff(BackoffConfig{
		Min: 100 * time.Millisecond, Max: 1 * time.Second, Factor: 2.0,
		JitterMinFactor: 0.5,
	})
	// Drive the backoff well past its cap and ensure no value exceeds Max.
	for i := 0; i < 20; i++ {
		d := bo.next()
		if d > 1*time.Second {
			t.Fatalf("iter %d: %v > Max=1s", i, d)
		}
		if d < 50*time.Millisecond {
			t.Fatalf("iter %d: %v < 50ms (below Min/2)", i, d)
		}
	}
}

func TestBackoffReset(t *testing.T) {
	bo := newBackoff(BackoffConfig{
		Min: 100 * time.Millisecond, Max: 1 * time.Second, Factor: 2.0,
		JitterMinFactor: 0.5,
	})
	bo.next()
	bo.next()
	bo.reset()
	if got := bo.peek(); got != 100*time.Millisecond {
		t.Errorf("peek after reset = %v, want Min=100ms", got)
	}
}

func TestBackoffMonotonicGrowthUntilCap(t *testing.T) {
	bo := newBackoff(BackoffConfig{
		Min: 100 * time.Millisecond, Max: 10 * time.Second, Factor: 2.0,
		JitterMinFactor: 0.5,
	})
	prev := time.Duration(0)
	for i := 0; i < 6; i++ {
		bo.next()
		// `current` is the deterministic growth; jitter applies only
		// to the returned value. Check `current` monotonicity via
		// peek() (which returns current when current != 0).
		if bo.current < prev {
			t.Errorf("iter %d: current=%v < prev=%v", i, bo.current, prev)
		}
		prev = bo.current
	}
}
