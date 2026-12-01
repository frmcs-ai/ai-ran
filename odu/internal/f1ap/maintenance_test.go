// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"testing"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

func TestEncodeCauseRoundTrip(t *testing.T) {
	cases := []Cause{
		CauseRadio(3),
		CauseTransport(1),
		CauseProtocol(0),
		CauseMisc(int64(f1apgen.CauseMisc_HardwareFailure)),
	}
	for _, c := range cases {
		got := decodeCause(asPtr(encodeCause(c)))
		if got.Group != c.Group || got.Code != c.Code {
			t.Errorf("roundtrip: %+v != %+v", c, got)
		}
	}
}

func TestTimeToWaitSeconds(t *testing.T) {
	cases := map[int64]int{0: 1, 1: 2, 2: 5, 3: 10, 4: 20, 5: 60}
	for k, v := range cases {
		if got := timeToWaitSeconds(f1apgen.TimeToWait(k)); got != v {
			t.Errorf("TTW=%d: got %d want %d", k, got, v)
		}
	}
}

func TestUETableReset(t *testing.T) {
	tbl := newUETable()
	tbl.Insert(&UEContext{UEID: 1})
	tbl.Insert(&UEContext{UEID: 2})
	if tbl.Count() != 2 {
		t.Fatalf("Count=%d", tbl.Count())
	}
	tbl.Reset()
	if tbl.Count() != 0 {
		t.Fatalf("after Reset: Count=%d", tbl.Count())
	}
}

func asPtr(c f1apgen.Cause) *f1apgen.Cause { return &c }
