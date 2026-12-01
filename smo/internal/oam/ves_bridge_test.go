// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"testing"
	"time"
)

func TestIngestVES_Fault_LandsAsAlarm(t *testing.T) {
	corr := NewAlarmCorrelator(0)
	kpi, err := NewKPIEngine(32)
	if err != nil {
		t.Fatal(err)
	}
	aud := NewAudit(8)
	ev := VESEvent{
		Domain:     "fault",
		EventName:  "linkDown",
		SourceName: "odu1",
		Severity:   "Major",
		Cause:      "F1-C SCTP heartbeat missed",
	}
	rec, ok := IngestVES(ev, corr, kpi, aud)
	if !ok {
		t.Fatal("fault didn't produce an alarm record")
	}
	if rec.Source != "odu1" || rec.EventType != "linkDown" {
		t.Errorf("alarm shape wrong: %+v", rec)
	}
	if rec.Severity != "major" {
		t.Errorf("severity not normalized: %q", rec.Severity)
	}
	if len(corr.Snapshot()) != 1 {
		t.Errorf("correlator snapshot wrong: %v", corr.Snapshot())
	}
}

func TestIngestVES_Measurement_LandsAsKPI(t *testing.T) {
	corr := NewAlarmCorrelator(0)
	kpi, err := NewKPIEngine(32)
	if err != nil {
		t.Fatal(err)
	}
	aud := NewAudit(8)
	ev := VESEvent{
		Domain:     "measurement",
		SourceName: "odu1.NRCellDU-1",
		Measurements: []VESMeasurement{
			{Name: "PrbUsageDl", Value: 0.72},
			{Name: "ActiveUEDl", Value: 42},
		},
	}
	if _, ok := IngestVES(ev, corr, kpi, aud); ok {
		t.Error("measurement event shouldn't return an alarm")
	}
	series := kpi.Snapshot()
	if len(series) != 2 {
		t.Fatalf("series = %d, want 2: %+v", len(series), series)
	}
	for _, s := range series {
		switch s.Name {
		case "odu1.NRCellDU-1.PrbUsageDl":
			if s.Samples[len(s.Samples)-1].Value != 0.72 {
				t.Errorf("PrbUsageDl wrong: %+v", s)
			}
		case "odu1.NRCellDU-1.ActiveUEDl":
			if s.Samples[len(s.Samples)-1].Value != 42 {
				t.Errorf("ActiveUEDl wrong: %+v", s)
			}
		default:
			t.Errorf("unexpected series: %s", s.Name)
		}
	}
}

func TestIngestVES_OtherDomain_LandsAsAudit(t *testing.T) {
	corr := NewAlarmCorrelator(0)
	kpi, err := NewKPIEngine(32)
	if err != nil {
		t.Fatal(err)
	}
	aud := NewAudit(8)
	ev := VESEvent{
		Domain:     "heartbeat",
		EventName:  "tick",
		SourceName: "odu1",
	}
	if _, ok := IngestVES(ev, corr, kpi, aud); ok {
		t.Error("heartbeat event shouldn't return alarm")
	}
	snap := aud.Snapshot()
	if len(snap) != 1 || snap[0].Action != "ves" {
		t.Errorf("audit shape wrong: %+v", snap)
	}
}

func TestEpochToTime_ZeroFallsBackToNow(t *testing.T) {
	got := epochToTime(0)
	if time.Since(got) > 1*time.Second {
		t.Errorf("zero epoch should resolve to now-ish, got %v", got)
	}
}
