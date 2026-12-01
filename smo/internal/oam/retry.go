// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// RetryConfig — common backoff parameters.
type RetryConfig struct {
	MaxAttempts int           `yaml:"max_attempts"`
	InitialWait time.Duration `yaml:"initial_wait"`
	MaxWait     time.Duration `yaml:"max_wait"`
}

// Validate rejects an incomplete operator-owned retry policy. Retry timing is
// runtime policy; no 3GPP/O-RAN schema in the checked-in local set mandates a
// value for these process-level attempts or waits.
func (c RetryConfig) Validate() error {
	if c.MaxAttempts <= 0 {
		return errors.New("max_attempts must be > 0")
	}
	if c.InitialWait <= 0 {
		return errors.New("initial_wait must be > 0")
	}
	if c.MaxWait < c.InitialWait {
		return errors.New("max_wait must be >= initial_wait")
	}
	return nil
}

// Retry runs `fn` with exponential backoff. Returns the last error
// when MaxAttempts is exhausted, ctx.Err() when context fires, or
// nil on first success.
func Retry(ctx context.Context, cfg RetryConfig, fn func() error) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("oam/retry: invalid policy: %w", err)
	}
	maxAttempts, wait, maxWait := cfg.MaxAttempts, cfg.InitialWait, cfg.MaxWait
	var last error
	for i := 0; i < maxAttempts; i++ {
		if err := fn(); err == nil {
			return nil
		} else {
			last = err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		wait *= 2
		if wait > maxWait {
			wait = maxWait
		}
	}
	if last == nil {
		last = errors.New("oam/retry: max attempts exhausted")
	}
	return last
}
