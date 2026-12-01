// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// Notification — one NETCONF notification (RFC 5277). XML is left
// raw so YANG-typed consumers can re-decode against the model they
// care about (the SMO event bus is opaque-XML at this layer).
type Notification struct {
	At  time.Time
	XML string // full <notification>…</notification> payload
}

// Subscribe issues `<create-subscription>` and pumps inbound
// `<notification>` frames into `consumer` until the session drops
// or ctx is cancelled. Returns the underlying error (nil on clean
// close).
//
// The notification stream is the same one VES collects in parallel;
// the difference is push (NETCONF here) vs. periodic file/HTTP
// (VES). We keep both — operators choose per managed function.
func (c *Client) Subscribe(ctx context.Context, consumer EventConsumer) error {
	started := time.Now()
	// RFC 5277 §2.1 — default stream covers all notifications.
	id, ch, err := c.sendRPC(
		`<create-subscription xmlns="urn:ietf:params:xml:ns:netconf:notification:1.0"/>`)
	if err != nil {
		return err
	}
	reply, err := c.waitRPC(ctx, ch)
	if err != nil {
		c.rpcMu.Lock()
		delete(c.rpcs, id)
		c.rpcMu.Unlock()
		return err
	}
	if isRPCError(reply) {
		return errors.New("o1/netconf: create-subscription rejected by peer")
	}
	c.log.Infof("[o1/netconf] notification subscription active target=%s addr=%s message_id=%s consumer_wired=%t",
		c.target.Name, c.target.Addr, id, consumer != nil)
	c.setNotifyConsumer(consumer)

	c.readyMu.Lock()
	done := c.done
	c.readyMu.Unlock()
	var streamErr error
	select {
	case <-ctx.Done():
		streamErr = ctx.Err()
	case <-done:
		streamErr = errors.New("o1/netconf: session closed")
	}
	c.setNotifyConsumer(nil)
	c.log.Debugf("[o1/netconf] notification subscription stopped target=%s addr=%s uptime=%s error=%v",
		c.target.Name, c.target.Addr, time.Since(started), streamErr)
	return streamErr
}

// notifyState is module-private state holding the wire consumer.
var notifyState struct {
	mu       sync.RWMutex
	byClient map[*Client]EventConsumer
}

func init() { notifyState.byClient = make(map[*Client]EventConsumer) }

func (c *Client) setNotifyConsumer(consumer EventConsumer) {
	notifyState.mu.Lock()
	defer notifyState.mu.Unlock()
	if consumer == nil {
		delete(notifyState.byClient, c)
		return
	}
	notifyState.byClient[c] = consumer
}

// onNotification is called by client.go runReader when a frame
// looks like a notification.
func (c *Client) onNotification(frame string) {
	notifyState.mu.RLock()
	consumer := notifyState.byClient[c]
	notifyState.mu.RUnlock()
	if consumer == nil {
		c.log.Warnf("[o1/netconf] notification dropped target=%s addr=%s bytes=%d reason=no-consumer",
			c.target.Name, c.target.Addr, len(frame))
		return
	}
	at := extractEventTime(frame)
	if at.IsZero() {
		at = time.Now()
		c.log.Warnf("[o1/netconf] notification eventTime invalid target=%s addr=%s bytes=%d received_at=%s",
			c.target.Name, c.target.Addr, len(frame), at.UTC().Format(time.RFC3339Nano))
	}
	c.log.Debugf("[o1/netconf] notification received target=%s addr=%s event_time=%s bytes=%d",
		c.target.Name, c.target.Addr, at.UTC().Format(time.RFC3339Nano), len(frame))
	consumer.OnNotification(c.target.Name, Notification{At: at, XML: frame})
}

// extractEventTime peels `<eventTime>…</eventTime>` out of a
// notification frame. RFC 5277 §4 mandates this element.
func extractEventTime(frame string) time.Time {
	i := strings.Index(frame, "<eventTime>")
	if i < 0 {
		return time.Time{}
	}
	rest := frame[i+len("<eventTime>"):]
	j := strings.Index(rest, "</eventTime>")
	if j < 0 {
		return time.Time{}
	}
	v := strings.TrimSpace(rest[:j])
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		t, err = time.Parse(time.RFC3339, v)
	}
	if err != nil {
		return time.Time{}
	}
	return t
}
