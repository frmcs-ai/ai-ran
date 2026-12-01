// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"encoding/json"
	"strings"
	"time"
)

// VESEvent is the minimal subset of ONAP VES Common Event Format the
// bridge cares about. The full struct lives in smo/internal/o1 — we
// re-declare the minimum here to keep oam free of a circular import.
type VESEvent struct {
	Domain         string
	EventID        string
	EventName      string
	EventType      string
	SourceName     string
	Severity       string
	Cause          string
	StartEpochUs   int64
	LastEpochUs    int64
	FaultFields    json.RawMessage
	Measurements   []VESMeasurement
}

// VESMeasurement is one name/value pair lifted out of the
// `measurementFields` envelope. The CEF supports a richer schema
// (counters arrays, histogram-style fields); for the dashboard's
// /pm tab a flattened (name, value) list is sufficient.
type VESMeasurement struct {
	Name  string
	Value float64
}

// IngestVES routes a VES event into the right sink:
//   - "fault"        → AlarmCorrelator.Ingest
//   - "measurement"  → KPIEngine.Observe per measurement
//   - everything else → audit (kind="ves")
//
// Returns the alarm record produced (if any) so callers can log or
// fan-out.
func IngestVES(
	ev VESEvent,
	corr *AlarmCorrelator,
	kpi *KPIEngine,
	aud *Audit,
) (AlarmRecord, bool) {
	domain := strings.ToLower(strings.TrimSpace(ev.Domain))
	switch domain {
	case "fault":
		if corr == nil {
			return AlarmRecord{}, false
		}
		rec := AlarmRecord{
			Source:    ev.SourceName,
			EventType: ev.EventName,
			Severity:  strings.ToLower(ev.Severity),
			Cause:     ev.Cause,
			FirstAt:   epochToTime(ev.StartEpochUs),
			LastAt:    epochToTime(ev.LastEpochUs),
		}
		out := corr.Ingest(rec)
		return out, true
	case "measurement":
		if kpi == nil {
			break
		}
		for _, m := range ev.Measurements {
			if m.Name == "" {
				continue
			}
			full := m.Name
			if ev.SourceName != "" {
				full = ev.SourceName + "." + m.Name
			}
			kpi.Observe(full, m.Value)
		}
	default:
		if aud != nil {
			aud.Record(AuditRecord{
				At:     time.Now(),
				Action: "ves",
				Actor:  ev.SourceName,
				Target: ev.EventName,
				Detail: ev.Domain,
			})
		}
	}
	return AlarmRecord{}, false
}

// epochToTime converts a VES microsecond-since-epoch field to time.Time,
// using time.Now when the field is zero so the bridge produces stable
// rows for partial events.
func epochToTime(us int64) time.Time {
	if us <= 0 {
		return time.Now()
	}
	return time.Unix(us/1_000_000, (us%1_000_000)*1000)
}
