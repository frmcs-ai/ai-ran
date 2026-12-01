// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Ph 66 — per-UE data-path counters: the producer feed for UE-level
// KPM (E2SM-KPM Report Styles 3/4/5, IndMsg Format 2/3). The bridge
// is the natural tap: every DL SDU / DL RRC container passes through
// its cgo entry points, and UE lifecycle is driven through
// UEContextSetup/Release.
package bridge

import (
	"sync"
	"sync/atomic"
)

type ueCounters struct {
	dlSDUs  atomic.Uint64
	dlBytes atomic.Uint64
	dlRRC   atomic.Uint64
	ulTBs   atomic.Uint64
	ulBytes atomic.Uint64
}

var (
	ueStatsMu sync.RWMutex
	ueStats   = map[uint32]*ueCounters{}
)

func ueStatsFor(ueID uint32) *ueCounters {
	ueStatsMu.RLock()
	c := ueStats[ueID]
	ueStatsMu.RUnlock()
	if c != nil {
		return c
	}
	ueStatsMu.Lock()
	defer ueStatsMu.Unlock()
	if c = ueStats[ueID]; c == nil {
		c = &ueCounters{}
		ueStats[ueID] = c
	}
	return c
}

func ueStatsDrop(ueID uint32) {
	ueStatsMu.Lock()
	delete(ueStats, ueID)
	ueStatsMu.Unlock()
}

func noteDLSDU(ueID uint32, n int) {
	c := ueStatsFor(ueID)
	c.dlSDUs.Add(1)
	c.dlBytes.Add(uint64(n))
}

func noteDLRRC(ueID uint32, n int) {
	c := ueStatsFor(ueID)
	c.dlRRC.Add(1)
	c.dlBytes.Add(uint64(n))
}

func noteULTB(ueID uint32, n int) {
	c := ueStatsFor(ueID)
	c.ulTBs.Add(1)
	c.ulBytes.Add(uint64(n))
}

// PerUEStats snapshots every tracked UE's counters under
// local PM/E2SM-KPM registry names — the feed main folds into
// kpm.Source.SetUESample each granularity period.
func PerUEStats() map[uint32]map[string]uint64 {
	ueStatsMu.RLock()
	out := make(map[uint32]map[string]uint64, len(ueStats))
	for ue, c := range ueStats {
		out[ue] = map[string]uint64{
			"drb.ue.dlSDUs":  c.dlSDUs.Load(),
			"drb.ue.dlBytes": c.dlBytes.Load(),
			"srb.ue.dlRRC":   c.dlRRC.Load(),
			"drb.ue.ulTBs":   c.ulTBs.Load(),
			"drb.ue.ulBytes": c.ulBytes.Load(),
		}
	}
	ueStatsMu.RUnlock()
	// What the scheduler measured for each UE it holds (plan_ue_kpi); a UE
	// the scheduler does not hold keeps the data-path tallies only.
	for ue, m := range out {
		k, err := UEKPIOf(ue)
		if err != nil {
			continue
		}
		m["mac.ue.dlTBs"], m["mac.ue.dlRetx"], m["mac.ue.dlBytes"], m["mac.ue.dlPRBs"] = k.DLTBs, k.DLRetx, k.DLBytes, k.DLPRBs
		m["mac.ue.ulTBs"], m["mac.ue.ulRetx"], m["mac.ue.ulBytes"], m["mac.ue.ulPRBs"] = k.ULTBs, k.ULRetx, k.ULBytes, k.ULPRBs
		m["mac.ue.harqAck"], m["mac.ue.harqNack"] = k.HARQAck, k.HARQNack
		m["mac.ue.cqi"], m["mac.ue.ri"] = uint64(k.CQI), uint64(k.RI)
		m["mac.ue.dlMcs"], m["mac.ue.ulMcs"] = uint64(k.DLMCS), uint64(k.ULMCS)
		m["mac.ue.dlQueuedBytes"] = uint64(k.DLQueuedBytes)
	}
	return out
}
