// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"testing"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

func TestEncodeCauseRoundTripE2AP(t *testing.T) {
	cases := []Cause{
		{Group: CauseGroupRICRequest, Code: 1},
		{Group: CauseGroupRICService, Code: 0},
		{Group: CauseGroupE2Node, Code: 0},
		{Group: CauseGroupTransport, Code: 1},
		{Group: CauseGroupProtocol, Code: 3},
		{Group: CauseGroupMisc, Code: 2},
	}
	for _, c := range cases {
		enc := encodeCause(c)
		got := decodeCause(&enc)
		if got.Group != c.Group || got.Code != c.Code {
			t.Errorf("roundtrip: %+v != %+v", c, got)
		}
	}
}

func TestE2TimeToWaitSeconds(t *testing.T) {
	if got := e2TimeToWaitSeconds(e2apgen.TimeToWait(2)); got != 5 {
		t.Errorf("TTW=2: got %d want 5", got)
	}
}

func TestSubscriptionTableAll(t *testing.T) {
	tbl := newSubscriptionTable()
	tbl.Add(&Subscription{ID: SubID{RequestorID: 1, InstanceID: 1}})
	tbl.Add(&Subscription{ID: SubID{RequestorID: 2, InstanceID: 1}})
	if got := len(tbl.All()); got != 2 {
		t.Fatalf("len(All)=%d", got)
	}
}
