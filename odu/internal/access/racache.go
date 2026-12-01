// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package access

import (
	"container/list"
	"fmt"
	"sync"
	"time"
)

// PendingRA holds CCCH Msg3 payloads until the F1 UE context exists. 3GPP
// defines the random-access and F1 procedures, but not this implementation
// cache's memory budget or retention time; both are explicit deployment policy.
type PendingRA struct {
	mu       sync.Mutex
	capacity int
	ttl      time.Duration
	now      func() time.Time
	entries  map[uint16]*list.Element
	order    *list.List
}

type pendingEntry struct {
	rnti      uint16
	ccch      []byte
	expiresAt time.Time
}

// NewPendingRA constructs a deterministic oldest-entry-first cache.
func NewPendingRA(capacity int, ttl time.Duration) (*PendingRA, error) {
	if capacity <= 0 {
		return nil, fmt.Errorf("pending RA capacity must be greater than zero")
	}
	if ttl <= 0 {
		return nil, fmt.Errorf("pending RA TTL must be greater than zero")
	}
	return &PendingRA{
		capacity: capacity,
		ttl:      ttl,
		now:      time.Now,
		entries:  make(map[uint16]*list.Element, capacity),
		order:    list.New(),
	}, nil
}

// Put stores a defensive copy and refreshes an existing RNTI's lifetime.
func (c *PendingRA) Put(rnti uint16, ccch []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	c.removeExpired(now)
	payload := append([]byte(nil), ccch...)
	if elem, ok := c.entries[rnti]; ok {
		entry := elem.Value.(*pendingEntry)
		entry.ccch = payload
		entry.expiresAt = now.Add(c.ttl)
		c.order.MoveToBack(elem)
		return
	}
	if c.order.Len() == c.capacity {
		c.remove(c.order.Front())
	}
	elem := c.order.PushBack(&pendingEntry{
		rnti:      rnti,
		ccch:      payload,
		expiresAt: now.Add(c.ttl),
	})
	c.entries[rnti] = elem
}

// Take atomically consumes an unexpired entry and returns a defensive copy.
func (c *PendingRA) Take(rnti uint16) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	c.removeExpired(now)
	elem, ok := c.entries[rnti]
	if !ok {
		return nil, false
	}
	entry := elem.Value.(*pendingEntry)
	payload := append([]byte(nil), entry.ccch...)
	c.remove(elem)
	return payload, true
}

// Delete removes state after the UE context has been established.
func (c *PendingRA) Delete(rnti uint16) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[rnti]; ok {
		c.remove(elem)
	}
}

func (c *PendingRA) removeExpired(now time.Time) {
	for elem := c.order.Front(); elem != nil; {
		next := elem.Next()
		if !now.Before(elem.Value.(*pendingEntry).expiresAt) {
			c.remove(elem)
		}
		elem = next
	}
}

func (c *PendingRA) remove(elem *list.Element) {
	if elem == nil {
		return
	}
	delete(c.entries, elem.Value.(*pendingEntry).rnti)
	c.order.Remove(elem)
}
