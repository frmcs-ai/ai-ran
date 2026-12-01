// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rc

import "testing"

type strictTestLog struct{}

func (strictTestLog) Infof(string, ...any)  {}
func (strictTestLog) Warnf(string, ...any)  {}
func (strictTestLog) Errorf(string, ...any) {}

type strictTestSlices struct{ got []SlicePRBQuota }

func (c *strictTestSlices) SetSlicePRBQuota(q []SlicePRBQuota) error {
	c.got = append([]SlicePRBQuota(nil), q...)
	return nil
}

func TestHostDispatcherRejectsUnwiredActions(t *testing.T) {
	h := NewHostDispatcher(strictTestLog{})
	checks := []struct {
		name string
		call func() error
	}{
		{"qos", func() error { return h.SetDRBFiveQI(1, 1, 9) }},
		{"rrm", func() error { return h.SetSlicePRBQuota([]SlicePRBQuota{{SST: 1, MaxPct: 50}}) }},
		{"handover", func() error { return h.PrepareHandover(1, 1) }},
		{"admission", func() error { return h.SetAdmissionPolicy(8) }},
		{"dual-connectivity", func() error { return h.SetDualConnectivity(1, 1) }},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			if err := check.call(); err == nil {
				t.Fatal("unwired action was acknowledged")
			}
		})
	}
}

func TestHostDispatcherPassesSliceIdentityAndRatio(t *testing.T) {
	slices := &strictTestSlices{}
	h := NewHostDispatcher(strictTestLog{})
	h.SetSliceSink(slices)
	want := SlicePRBQuota{SST: 2, SDPresent: true, SD: 0xA0B0C0, MinPct: 10, MaxPct: 37}
	if err := h.SetSlicePRBQuota([]SlicePRBQuota{want}); err != nil {
		t.Fatalf("SetSlicePRBQuota: %v", err)
	}
	if len(slices.got) != 1 || slices.got[0] != want {
		t.Fatalf("slice policy changed at dispatcher boundary: %+v", slices.got)
	}
}
