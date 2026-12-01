// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"errors"
	"testing"
	"time"
)

// stubSource lets tests drive the Manager without subprocess /
// filesystem dependencies. The pattern that any later EMS slice
// (handover, upgrade, …) should follow when porting from Flask.
type stubSource struct {
	temp       int
	tempErr    error
	sync, src  string
	syncErr    error
	cellRaw    []byte
	cellRawErr error
	ueRaw      []byte
	ueRawErr   error
	tempCalls  int
	cellCalls  int
}

func (s *stubSource) CPUTemperatureC() (int, error) { s.tempCalls++; return s.temp, s.tempErr }
func (s *stubSource) ClockSync() (string, string, error) {
	return s.sync, s.src, s.syncErr
}
func (s *stubSource) CellStatsRaw() ([]byte, error) { s.cellCalls++; return s.cellRaw, s.cellRawErr }
func (s *stubSource) UEStatsRaw() ([]byte, error)   { return s.ueRaw, s.ueRawErr }

func TestManagerGet_PopulatesFromSource(t *testing.T) {
	// 14-column row matching the gNB DU cell-stats file format. The
	// parser reads cols[6]=DL, cols[7]=UL, cols[10]=ActiveUEs (per
	// ems-gnb's well-known layout).
	cellRow := "1  c1  100  50  10  20  120.50  35.25  0  0  4  0  0  0\n"
	src := &stubSource{
		temp: 47, sync: "YES", src: "GPS",
		cellRaw: []byte("---------------------------------\n" + cellRow),
	}
	m := New(src, time.Second)
	st := m.Get()
	if st.CPUTemperature != 47 {
		t.Errorf("CPUTemperature = %d, want 47", st.CPUTemperature)
	}
	if st.ClockSynchronized != "YES" || st.TimeSource != "GPS" {
		t.Errorf("clock sync mismatch: %+v", st)
	}
	if st.ActiveMobiles != 4 {
		t.Errorf("ActiveMobiles = %d, want 4", st.ActiveMobiles)
	}
	if st.CurrentThroughput.DL != 120.5 {
		t.Errorf("DL = %v, want 120.5", st.CurrentThroughput.DL)
	}
	if st.CurrentThroughput.UL != 35.25 {
		t.Errorf("UL = %v, want 35.25", st.CurrentThroughput.UL)
	}
}

func TestManagerGet_TTLCachesProbeResults(t *testing.T) {
	src := &stubSource{temp: 50, sync: "YES", src: "PTP", cellRaw: []byte("")}
	m := New(src, time.Hour) // long TTL — second call should hit cache
	_ = m.Get()
	_ = m.Get()
	if src.tempCalls != 1 {
		t.Errorf("expected 1 temp probe (cached), got %d", src.tempCalls)
	}
}

func TestManagerGet_FallbacksWhenSourceErrors(t *testing.T) {
	src := &stubSource{
		tempErr:    errors.New("script missing"),
		syncErr:    errors.New("ptp2config not on PATH"),
		cellRawErr: errors.New("file not found"),
	}
	m := New(src, time.Second)
	st := m.Get()
	if st.CPUTemperature != 0 {
		t.Errorf("CPUTemperature = %d, want 0 fallback", st.CPUTemperature)
	}
	if st.ClockSynchronized != "N/A" || st.TimeSource != "N/A" {
		t.Errorf("expected N/A fallback, got %+v", st)
	}
	if st.ActiveMobiles != 0 {
		t.Errorf("ActiveMobiles = %d, want 0 fallback", st.ActiveMobiles)
	}
}

func TestParseStatsTables_HandlesSectionsAndHeaders(t *testing.T) {
	raw := []byte(
		"== Cell Stats ==\n" +
			"CellID  ActiveUEs  DLMbps\n" +
			"------  ---------  ------\n" +
			"1       3          120.5\n" +
			"2       0          0\n" +
			"\n" +
			"== Carrier Stats ==\n" +
			"Carrier  Power\n" +
			"-------  -----\n" +
			"C1       23.5\n",
	)
	tables := ParseStatsTables(raw)
	if len(tables) < 2 {
		t.Fatalf("expected ≥2 tables, got %d", len(tables))
	}
	if tables[0].Title != "Cell Stats" {
		t.Errorf("title[0] = %q, want Cell Stats", tables[0].Title)
	}
	if len(tables[0].Rows) != 2 {
		t.Errorf("rows[0] = %d, want 2", len(tables[0].Rows))
	}
}
