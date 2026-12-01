// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cpcounters

import "testing"

func TestRRCConnLifecycle(t *testing.T) {
	c := &Counters{}
	c.OnRRCConnAttempt()
	c.OnRRCConnAttempt()
	c.OnRRCConnSuccess() // 1 active
	c.OnRRCConnSuccess() // 2 active
	c.OnRRCConnRelease() // 1 active
	s := c.Snapshot()
	if s["RRCConnEstabAttempts"] != 2 {
		t.Errorf("attempts=%d", s["RRCConnEstabAttempts"])
	}
	if s["RRCConnEstabSuccess"] != 2 {
		t.Errorf("success=%d", s["RRCConnEstabSuccess"])
	}
	if s["RRCConnActive"] != 1 {
		t.Errorf("active=%d", s["RRCConnActive"])
	}
	// Release-when-zero must not underflow.
	c.OnRRCConnRelease()
	c.OnRRCConnRelease() // should be no-op
	if c.Snapshot()["RRCConnActive"] != 0 {
		t.Errorf("active should clamp at 0")
	}
}

func TestAssociation(t *testing.T) {
	c := &Counters{}
	c.SetAssociation("ng", true)
	c.SetAssociation("f1", true)
	c.SetAssociation("e2", true)
	s := c.Snapshot()
	if s["NGAssociationUp"] != 1 || s["F1AssociationUp"] != 1 || s["E2AssociationUp"] != 1 {
		t.Errorf("flags not set: %v", s)
	}
	if s["XnAssociationUp"] != 0 || s["E1AssociationUp"] != 0 {
		t.Errorf("unrelated flags moved")
	}
	c.SetAssociation("f1", false)
	if c.Snapshot()["F1AssociationUp"] != 0 {
		t.Error("f1 toggle off didn't apply")
	}
}

func TestSnapshot_ContractMatchesKPM(t *testing.T) {
	var src interface {
		Snapshot() map[string]uint64
	} = (&Counters{})
	if src.Snapshot() == nil {
		t.Fatal("Snapshot returned nil")
	}
}

func TestNilSafety(t *testing.T) {
	var c *Counters
	c.OnRRCConnAttempt() // must not panic
	c.OnHOFailure()
	c.SetAssociation("ng", true)
	if c.Snapshot() == nil {
		t.Error("nil snapshot")
	}
}
