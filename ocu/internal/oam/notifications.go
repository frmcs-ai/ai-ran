// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"sync"
	"time"
)

// Notification is one RFC 5277 NETCONF notification or VES event.
type Notification struct {
	EventTime time.Time
	Kind      string // "alarm" | "counter"
	Source    string
	Body      any
}

// notifier manages NETCONF notification subscribers. Each subscribed
// session gets a channel of Notification; PublishAlarm / PublishCounter
// fan out via this list. RFC 5277 push semantics; per-subscription
// stream filtering is the SSH dispatcher's job.
type notifier struct {
	mu           sync.RWMutex
	subs         map[uint64]chan Notification
	nextID       uint64
	queueEntries int
}

func newNotifier(queueEntries int) *notifier {
	return &notifier{
		subs:         make(map[uint64]chan Notification),
		queueEntries: queueEntries,
	}
}

// Subscribe returns a fresh subscription ID + channel. Caller must
// call Unsubscribe when done.
func (n *notifier) Subscribe() (uint64, <-chan Notification) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.nextID++
	id := n.nextID
	ch := make(chan Notification, n.queueEntries)
	n.subs[id] = ch
	return id, ch
}

func (n *notifier) Unsubscribe(id uint64) {
	n.mu.Lock()
	if ch, ok := n.subs[id]; ok {
		close(ch)
		delete(n.subs, id)
	}
	n.mu.Unlock()
}

func (n *notifier) publish(ev Notification) {
	n.mu.RLock()
	subs := make([]chan Notification, 0, len(n.subs))
	for _, ch := range n.subs {
		subs = append(subs, ch)
	}
	n.mu.RUnlock()
	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
			// Drop on full — slow subscribers must keep up.
		}
	}
}
