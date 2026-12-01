// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package fm

import (
	"strings"
	"testing"
)

func TestSubscribeRequiresExplicitQueueEntries(t *testing.T) {
	s := NewStore()
	for _, entries := range []int{0, -1} {
		if _, err := s.Subscribe(entries); err == nil ||
			!strings.Contains(err.Error(), "queue entries") {
			t.Fatalf("Subscribe(%d) error = %v, want queue policy error", entries, err)
		}
	}
}

func TestSubscribeUsesConfiguredQueueEntries(t *testing.T) {
	s := NewStore()
	ch, err := s.Subscribe(7)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if got := cap(ch); got != 7 {
		t.Fatalf("channel capacity = %d, want 7", got)
	}
}
