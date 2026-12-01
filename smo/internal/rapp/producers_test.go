// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rapp

import (
	"strings"
	"testing"
)

type discardLog struct{}

// testEvent is one data-access event for ring and fan-out tests.
func testEvent() Event {
	return Event{Service: ServiceDataAccess, Type: "test", Body: []byte(`{}`)}
}

func (discardLog) Infof(string, ...any)  {}
func (discardLog) Warnf(string, ...any)  {}
func (discardLog) Errorf(string, ...any) {}

// TestPublish_RingTracksSubscriberCount verifies that RecentEvents
// records the number of inbound subscribers per event so the
// dashboard "Recent events" column has accurate fan-out numbers.
func TestPublish_RingTracksSubscriberCount(t *testing.T) {
	h := New(testConfig(), discardLog{})

	// No subscribers yet → first publish records subscribers=0.
	h.Publish(testEvent())
	got := h.RecentEvents(10)
	if len(got) != 1 {
		t.Fatalf("ring size = %d, want 1", len(got))
	}
	if got[0].Subscribers != 0 {
		t.Errorf("subscribers = %d, want 0", got[0].Subscribers)
	}

	// Register an rApp subscribed to the data-access service.
	_, _ = h.Register("test", []string{ServiceDataAccess}, 8)
	h.Publish(testEvent())
	got = h.RecentEvents(10)
	last := got[len(got)-1]
	if last.Subscribers != 1 {
		t.Errorf("subscribers after register = %d, want 1", last.Subscribers)
	}
}

// TestRecentEventsRingBounded verifies the cap.
func TestRecentEventsRingBounded(t *testing.T) {
	cfg := testConfig()
	h := New(cfg, discardLog{})
	for i := 0; i < cfg.RecentEventEntries+10; i++ {
		h.Publish(testEvent())
	}
	got := h.RecentEvents(0)
	if len(got) != cfg.RecentEventEntries {
		t.Errorf("ring grew past cap: %d vs %d", len(got), cfg.RecentEventEntries)
	}
}

// TestPublishAlarmTagsService confirms the helper lands on the
// canonical ServiceAlarms category so subscribers configured for
// alarms (and only alarms) get it.
func TestPublishAlarmTagsService(t *testing.T) {
	h := New(testConfig(), discardLog{})
	_, ch := h.Register("collector", []string{ServiceAlarms}, 4)
	h.PublishAlarm(map[string]string{"sev": "MINOR", "src": "odu1"})
	select {
	case ev := <-ch:
		if ev.Service != ServiceAlarms || ev.Type != "alarm" {
			t.Errorf("event mis-tagged: %+v", ev)
		}
		if !strings.Contains(string(ev.Body), "odu1") {
			t.Errorf("body lost the source: %s", ev.Body)
		}
	default:
		t.Fatal("alarm not delivered to subscriber")
	}
}
