// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package orchestrator

import (
	"testing"

	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/xnap"
)

// TestOrch_E1CounterCheck_CachesAndFansOut covers the CP leg of the
// Ph 63 bridge: cache the CU-UP counts, answer the SN-side lookup,
// and fan out toward DC peers.
func TestOrch_E1CounterCheck_CachesAndFansOut(t *testing.T) {
	o, _, _, _ := newTestOrch(t)
	const ran, cucp = uint64(100), e1ap.UEID(9)
	o.mu.Lock()
	rec := o.byRAN[ran]
	rec.CUCPUEE1ID = cucp
	rec.CUUEF1ID = f1ap.UEID(7)
	o.mu.Unlock()

	var fanXnUE uint32
	var fanBearers []xnap.BearerCount
	o.SetDCCounterCheck(func(xnUE uint32, bearers []xnap.BearerCount) {
		fanXnUE = xnUE
		fanBearers = bearers
	})

	o.OnE1CounterCheck(cucp, []e1ap.DRBCount{
		{PDUSessionID: 1, DRBID: 1, UL: 11, DL: 22},
	})

	if fanXnUE != 7 || len(fanBearers) != 1 || fanBearers[0].UL != 11 {
		t.Errorf("DC fan-out wrong: xnUE=%d bearers=%+v", fanXnUE, fanBearers)
	}
	ul, dl, ok := o.PDCPCountsFor(7, 1)
	if !ok || ul != 11 || dl != 22 {
		t.Errorf("PDCPCountsFor: got ul=%d dl=%d ok=%t", ul, dl, ok)
	}
	if _, _, ok := o.PDCPCountsFor(7, 2); ok {
		t.Error("unknown DRB should not resolve")
	}
}
