// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import (
	"math/rand"
	"time"
)

// backoff is the configured exponential-with-cap cadence. The jitter floor
// is deployment policy because local TS 38.472 clause 7 does not prescribe
// an application retry algorithm. Not safe for concurrent use; the SCTP
// supervisor owns it.
type backoff struct {
	cfg     BackoffConfig
	current time.Duration
}

func newBackoff(cfg BackoffConfig) *backoff {
	return &backoff{cfg: cfg, current: 0}
}

func (b *backoff) reset() {
	b.current = 0
}

func (b *backoff) peek() time.Duration {
	if b.current == 0 {
		return b.cfg.Min
	}
	return b.current
}

func (b *backoff) next() time.Duration {
	if b.current == 0 {
		b.current = b.cfg.Min
	} else {
		next := time.Duration(float64(b.current) * b.cfg.Factor)
		if next > b.cfg.Max {
			next = b.cfg.Max
		}
		b.current = next
	}
	// Sleep uniformly in the configured [minimum-factor*current, current]
	// interval, then clamp to the configured bounds.
	jitterFloor := time.Duration(float64(b.current) * b.cfg.JitterMinFactor)
	jitterRange := b.current - jitterFloor
	out := jitterFloor
	if jitterRange > 0 {
		out += time.Duration(rand.Int63n(int64(jitterRange) + 1))
	}
	if out > b.cfg.Max {
		out = b.cfg.Max
	}
	if out < b.cfg.Min {
		out = b.cfg.Min
	}
	return out
}
