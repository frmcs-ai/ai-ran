// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"testing"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
)

// buildBareRRMPolicy returns a Device with one GNBDUFunction and a
// RRMPolicyRatio whose Attributes container exists but leaves the
// default-carrying ratio leaves unset — the shape an operator sends
// when they create the policy and rely on schema defaults.
func buildBareRRMPolicy(t *testing.T) (*o1nrm.Device,
	*o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_RRMPolicyRatio_Attributes) {
	t.Helper()
	dev := &o1nrm.Device{}
	me, err := dev.NewManagedElement("odu1")
	if err != nil {
		t.Fatal(err)
	}
	du, err := me.NewGNBDUFunction("1")
	if err != nil {
		t.Fatal(err)
	}
	pol, err := du.NewRRMPolicyRatio("p")
	if err != nil {
		t.Fatal(err)
	}
	pol.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_RRMPolicyRatio_Attributes{}
	return dev, pol.Attributes
}

// TestPopulateDefaultsFillsUnsetLeaves — omitted default leaves are
// materialised: rRMPolicyMaxRatio=100, rRMPolicyMinRatio=0,
// rRMPolicyDedicatedRatio=0 per the model.
func TestPopulateDefaultsFillsUnsetLeaves(t *testing.T) {
	dev, attrs := buildBareRRMPolicy(t)
	if attrs.RRMPolicyMaxRatio != nil {
		t.Fatal("precondition: MaxRatio should be nil")
	}

	n := populateDefaults(dev)
	if n == 0 {
		t.Fatal("populateDefaults set nothing")
	}
	if attrs.RRMPolicyMaxRatio == nil || *attrs.RRMPolicyMaxRatio != 100 {
		t.Errorf("MaxRatio = %v, want 100", attrs.RRMPolicyMaxRatio)
	}
	if attrs.RRMPolicyMinRatio == nil || *attrs.RRMPolicyMinRatio != 0 {
		t.Errorf("MinRatio = %v, want 0", attrs.RRMPolicyMinRatio)
	}
	if attrs.RRMPolicyDedicatedRatio == nil || *attrs.RRMPolicyDedicatedRatio != 0 {
		t.Errorf("DedicatedRatio = %v, want 0", attrs.RRMPolicyDedicatedRatio)
	}
}

// TestPopulateDefaultsRespectsSetValues — an operator-set value is
// never overwritten by its schema default.
func TestPopulateDefaultsRespectsSetValues(t *testing.T) {
	dev, attrs := buildBareRRMPolicy(t)
	custom := uint8(55)
	attrs.RRMPolicyMaxRatio = &custom

	populateDefaults(dev)
	if attrs.RRMPolicyMaxRatio == nil || *attrs.RRMPolicyMaxRatio != 55 {
		t.Errorf("MaxRatio = %v, want operator value 55 preserved", attrs.RRMPolicyMaxRatio)
	}
	// The sibling that was unset still gets its default.
	if attrs.RRMPolicyMinRatio == nil || *attrs.RRMPolicyMinRatio != 0 {
		t.Errorf("MinRatio = %v, want default 0", attrs.RRMPolicyMinRatio)
	}
}

// TestPopulateDefaultsEnumLeaf — an unset enum leaf takes its schema
// default. PerfMetricJob.administrativeState defaults to LOCKED.
func TestPopulateDefaultsEnumLeaf(t *testing.T) {
	dev := &o1nrm.Device{}
	me, _ := dev.NewManagedElement("odu1")
	du, _ := me.NewGNBDUFunction("1")
	job, err := du.NewPerfMetricJob("j")
	if err != nil {
		t.Fatal(err)
	}
	job.Attributes = &o1nrm.X3GppCommonManagedElement_ManagedElement_GNBDUFunction_PerfMetricJob_Attributes{}

	populateDefaults(dev)

	// The schema default for a PerfMetricJob's administrativeState is
	// UNLOCKED (distinct from the seed's LOCKED choice).
	if job.Attributes.AdministrativeState !=
		o1nrm.X3GppCommonMeasurements_BasicAdministrativeState_UNLOCKED {
		t.Errorf("administrativeState = %v, want UNLOCKED default",
			job.Attributes.AdministrativeState)
	}
}

// TestPopulateDefaultsNilSafe — a nil tree is a no-op.
func TestPopulateDefaultsNilSafe(t *testing.T) {
	if n := populateDefaults(nil); n != 0 {
		t.Errorf("populateDefaults(nil) = %d, want 0", n)
	}
}

// TestEditCandidatePopulatesDefaults — the datastore edit path
// materialises defaults so a committed RRMPolicyRatio carries its
// ratio leaves even though the payload omitted them.
func TestEditCandidatePopulatesDefaults(t *testing.T) {
	d := NewDatastore()
	payload := []byte(`{
	  "_3gpp-common-managed-element:ManagedElement": [
	    {"id":"odu1","_3gpp-nr-nrm-gnbdufunction:GNBDUFunction":[
	      {"id":"1","RRMPolicyRatio":[
	        {"id":"p","attributes":{"resourceType":"PRB"}}
	      ]}
	    ]}
	  ]
	}`)
	if err := d.EditCandidate(payload); err != nil {
		t.Fatalf("EditCandidate: %v", err)
	}
	if err := d.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	run := d.Running()
	me := run.ManagedElement["odu1"]
	if me == nil {
		t.Fatal("ManagedElement odu1 missing")
	}
	du := me.GNBDUFunction["1"]
	if du == nil {
		t.Fatal("GNBDUFunction 1 missing")
	}
	pol := du.RRMPolicyRatio["p"]
	if pol == nil || pol.Attributes == nil {
		t.Fatal("RRMPolicyRatio p missing")
	}
	if pol.Attributes.RRMPolicyMaxRatio == nil ||
		*pol.Attributes.RRMPolicyMaxRatio != 100 {
		t.Errorf("MaxRatio = %v, want default 100 after edit-config",
			pol.Attributes.RRMPolicyMaxRatio)
	}
}
