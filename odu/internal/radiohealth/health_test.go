package radiohealth

import (
	"testing"
	"time"
)

func TestOAIRequiresCurrentP5AndFreshObservedTiming(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		alive, connected, started bool
		slots                     uint64
		age                       int64
		timeout                   time.Duration
		ready                     bool
	}{
		{"no peer", true, false, false, 0, -1, 5 * time.Second, false},
		{"transport only", true, true, false, 100, 1, 5 * time.Second, false},
		{"start without new slots", true, true, true, 0, -1, 5 * time.Second, false},
		{"ready", true, true, true, 100, 5, 5 * time.Second, true},
		{"stale", true, true, true, 100, 5001, 5 * time.Second, false},
		{"disconnect with old slots", true, false, false, 100, 1, 5 * time.Second, false},
		{"stopped PHY", true, true, false, 100, 1, 5 * time.Second, false},
		{"data path down", false, true, true, 100, 1, 5 * time.Second, false},
		{"missing policy", true, true, true, 100, 1, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, k := OAI(tc.alive, tc.connected, tc.started, tc.slots, tc.age, tc.timeout)
			if h.Healthy != tc.ready || len(k) != 7 || h.Status == "" {
				t.Fatalf("%+v %+v", h, k)
			}
		})
	}
}
