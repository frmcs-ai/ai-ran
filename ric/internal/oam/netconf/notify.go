// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"fmt"
	"io"
	"sync"
	"time"
)

// Notification is one server-emitted NETCONF notification (RFC 5277
// §4). XMLBody is the inner <notification>'s payload — the notifier
// wraps it in the envelope and frames it.
type Notification struct {
	At      time.Time
	XMLBody string
}

// Notifier is the multiplexer that fans server-side events
// (FM/PM/CM) out to every active <create-subscription> session.
//
// Sessions register a channel during create-subscription; the notifier
// dispatches every Publish() onto every registered channel. Channels
// are bounded; full channels drop oldest events to keep the fan-out
// non-blocking.
type Notifier struct {
	mu   sync.RWMutex
	subs map[uint32]chan<- Notification
}

// NewNotifier returns an empty multiplexer.
func NewNotifier() *Notifier {
	return &Notifier{subs: make(map[uint32]chan<- Notification)}
}

// Subscribe registers a session's inbox. Returns an unsubscribe fn the
// session calls on close.
func (n *Notifier) Subscribe(sessID uint32, ch chan<- Notification) func() {
	n.mu.Lock()
	n.subs[sessID] = ch
	n.mu.Unlock()
	return func() {
		n.mu.Lock()
		delete(n.subs, sessID)
		n.mu.Unlock()
	}
}

// Publish fans the notification out to every subscribed session.
// Non-blocking — full inboxes drop on the floor.
func (n *Notifier) Publish(ev Notification) {
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	n.mu.RLock()
	chs := make([]chan<- Notification, 0, len(n.subs))
	for _, ch := range n.subs {
		chs = append(chs, ch)
	}
	n.mu.RUnlock()
	for _, ch := range chs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// PublishAlarm is a convenience that wraps a fault/alarm as an
// IETF alarm notification XML payload and Publishes it.
func (n *Notifier) PublishAlarm(source, alarmType, severity, detail string) {
	body := fmt.Sprintf(
		`<alarm-notif xmlns="urn:ietf:params:xml:ns:yang:ietf-alarms"><resource>%s</resource><alarm-type-id>%s</alarm-type-id><perceived-severity>%s</perceived-severity><alarm-text>%s</alarm-text></alarm-notif>`,
		xmlEscape(source), xmlEscape(alarmType), xmlEscape(severity), xmlEscape(detail))
	n.Publish(Notification{XMLBody: body})
}

// PublishCounter wraps a PM counter sample as a notification payload
// and Publishes it (a lightweight VES-counter-style event).
func (n *Notifier) PublishCounter(name string, value int64) {
	body := fmt.Sprintf(
		`<counter-notif xmlns="urn:mmt:params:xml:ns:yang:mmt-pm"><name>%s</name><value>%d</value></counter-notif>`,
		xmlEscape(name), value)
	n.Publish(Notification{XMLBody: body})
}

// writeNotification frames a single <notification> element onto `w`.
// Reused by session.go for the subscription pump.
func writeNotification(w io.Writer, ev Notification) error {
	wrapped := fmt.Sprintf(`<notification xmlns="urn:ietf:params:xml:ns:netconf:notification:1.0"><eventTime>%s</eventTime>%s</notification>`,
		ev.At.Format(time.RFC3339Nano), ev.XMLBody)
	return writeFrame(w, []byte(wrapped))
}
