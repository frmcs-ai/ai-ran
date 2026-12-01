// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// CU-CP leg of the live PDCP COUNT bridge: the CU-UP's E1
// gNB-CU-UP Counter Check (TS 37.483 §8.3.9) delivers the data
// path's per-DRB COUNTs; the orchestrator caches them per UE and
// (a) answers the XnAP SN-side count lookups, (b) triggers the
// MN-side XnAP S-NG-RAN node Counter Check toward DC peers
// (TS 38.423 §8.3.8).
package orchestrator

import (
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/xnap"
)

// SetDCCounterCheck installs the hook main uses to fan the counter
// check out to Xn DC peers. Called with the UE's Xn ID and the
// bearer COUNT list whenever fresh CU-UP counts arrive.
func (o *Orchestrator) SetDCCounterCheck(fn func(xnUE uint32, bearers []xnap.BearerCount)) {
	o.counterMu.Lock()
	o.dcCounterCheck = fn
	o.counterMu.Unlock()
}

// OnE1CounterCheck is registered on the E1AP manager. It caches the
// CU-UP-observed COUNTs on the UE record and pushes them toward DC
// peers for verification.
func (o *Orchestrator) OnE1CounterCheck(cucp e1ap.UEID, drbs []e1ap.DRBCount) {
	rec := o.findByE1(cucp)
	if rec == nil {
		o.log.Warnf("[orch] E1 counter check cucp=%d: no UE record", cucp)
		return
	}
	o.mu.Lock()
	if rec.PDCPCounts == nil {
		rec.PDCPCounts = make(map[uint8]e1ap.DRBCount, len(drbs))
	}
	for _, d := range drbs {
		rec.PDCPCounts[d.DRBID] = d
	}
	xnUE := uint32(rec.CUUEF1ID)
	o.mu.Unlock()
	o.log.Infof("[orch] PDCP counts cached cucp=%d drbs=%d", cucp, len(drbs))

	o.counterMu.Lock()
	fn := o.dcCounterCheck
	o.counterMu.Unlock()
	if fn == nil || xnUE == 0 {
		return
	}
	bearers := make([]xnap.BearerCount, 0, len(drbs))
	for _, d := range drbs {
		bearers = append(bearers, xnap.BearerCount{DRBID: d.DRBID, UL: d.UL, DL: d.DL})
	}
	fn(xnUE, bearers)
}

// PDCPCountsFor answers the XnAP SN-side lookup (xnap.PDCPCountSource
// shape): resolve the UE by its Xn ID (== CU UE F1AP ID convention)
// and return the cached data-path COUNTs for the DRB.
func (o *Orchestrator) PDCPCountsFor(xnUE uint32, drbID uint8) (ul, dl uint32, ok bool) {
	rec := o.findByXnUEID(int64(xnUE))
	if rec == nil {
		return 0, 0, false
	}
	o.mu.RLock()
	defer o.mu.RUnlock()
	d, ok := rec.PDCPCounts[drbID]
	if !ok {
		return 0, 0, false
	}
	return d.UL, d.DL, true
}
