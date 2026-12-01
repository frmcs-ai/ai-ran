// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package access

import (
	"testing"
	"time"
)

func TestPendingRARequiresExplicitPolicy(t *testing.T) {
	if _, err := NewPendingRA(0, time.Second); err == nil {
		t.Fatal("zero capacity accepted")
	}
	if _, err := NewPendingRA(1, 0); err == nil {
		t.Fatal("zero TTL accepted")
	}
}

func TestPendingRATakeConsumesDefensiveCopy(t *testing.T) {
	cache, err := NewPendingRA(2, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	input := []byte{1, 2, 3}
	cache.Put(0x1234, input)
	input[0] = 9

	got, ok := cache.Take(0x1234)
	if !ok || got[0] != 1 {
		t.Fatalf("Take() = %v, %v", got, ok)
	}
	got[0] = 8
	if _, ok := cache.Take(0x1234); ok {
		t.Fatal("Take did not consume entry")
	}
}

func TestPendingRAEvictsOldestDeterministically(t *testing.T) {
	cache, err := NewPendingRA(2, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	cache.Put(1, []byte{1})
	cache.Put(2, []byte{2})
	cache.Put(3, []byte{3})

	if _, ok := cache.Take(1); ok {
		t.Fatal("oldest entry was not evicted")
	}
	if got, ok := cache.Take(2); !ok || got[0] != 2 {
		t.Fatalf("second entry = %v, %v", got, ok)
	}
}

func TestPendingRAExpiresAndRefreshes(t *testing.T) {
	cache, err := NewPendingRA(2, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(100, 0)
	cache.now = func() time.Time { return now }

	cache.Put(1, []byte{1})
	now = now.Add(9 * time.Second)
	cache.Put(1, []byte{2})
	now = now.Add(2 * time.Second)
	if got, ok := cache.Take(1); !ok || got[0] != 2 {
		t.Fatalf("refreshed entry = %v, %v", got, ok)
	}

	cache.Put(2, []byte{2})
	now = now.Add(10 * time.Second)
	if _, ok := cache.Take(2); ok {
		t.Fatal("expired entry returned")
	}
}
