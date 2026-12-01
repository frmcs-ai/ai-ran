// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ni

import (
	"sync/atomic"
	"testing"
)

func TestConsumer_FanoutToSinks(t *testing.T) {
	c := &Consumer{fnID: 29}
	var hits atomic.Int32
	c.Subscribe(func(Event) { hits.Add(1) })
	c.Subscribe(func(Event) { hits.Add(1) })

	c.mu.RLock()
	sinks := append([]Sink(nil), c.sinks...)
	c.mu.RUnlock()
	for _, s := range sinks {
		s(Event{})
	}
	if got := hits.Load(); got != 2 {
		t.Errorf("hits=%d, want 2", got)
	}
}
