// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"encoding/json"
	"strconv"

	"github.com/mmt/mmt-studio-gnb/smo/internal/o1"
	"github.com/mmt/mmt-studio-gnb/smo/internal/oam"
)

// vesBridge translates inbound VES events delivered by the
// o1.VESCollector into the oam.IngestVES form. Fault events become
// alarms, measurement events become KPI samples, everything else
// lands as an audit record.
type vesBridge struct {
	corr *oam.AlarmCorrelator
	kpi  *oam.KPIEngine
	aud  *oam.Audit
	log  interface {
		Infof(string, ...any)
		Warnf(string, ...any)
		Errorf(string, ...any)
	}
}

func newVESBridge(
	corr *oam.AlarmCorrelator,
	kpi *oam.KPIEngine,
	aud *oam.Audit,
	log interface {
		Infof(string, ...any)
		Warnf(string, ...any)
		Errorf(string, ...any)
	},
) *vesBridge {
	return &vesBridge{corr: corr, kpi: kpi, aud: aud, log: log}
}

// OnVESEvent is the o1.VESConsumer hook. We translate the typed
// header + opaque body fields into the oam-side shape and ingest.
func (b *vesBridge) OnVESEvent(ev o1.VESEvent) {
	h := ev.Event.CommonEventHeader
	bridged := oam.VESEvent{
		Domain:       h.Domain,
		EventID:      h.EventID,
		EventName:    h.EventName,
		EventType:    h.EventType,
		SourceName:   h.SourceName,
		StartEpochUs: h.StartEpochMicrosec,
		LastEpochUs:  h.LastEpochMicrosec,
	}
	switch h.Domain {
	case "fault":
		var f struct {
			AlarmSeverity   string `json:"alarmSeverity"`
			AlarmCondition  string `json:"alarmCondition"`
			SpecificProblem string `json:"specificProblem"`
		}
		if len(ev.Event.FaultFields) > 0 {
			_ = json.Unmarshal(ev.Event.FaultFields, &f)
		}
		bridged.Severity = f.AlarmSeverity
		bridged.Cause = f.SpecificProblem
		if bridged.Cause == "" {
			bridged.Cause = f.AlarmCondition
		}
		bridged.FaultFields = ev.Event.FaultFields
	case "measurement":
		bridged.Measurements = flattenMeasurements(ev.Event.MeasurementFields)
	}
	_, _ = oam.IngestVES(bridged, b.corr, b.kpi, b.aud)
}

// flattenMeasurements lifts (name, value) tuples out of the VES
// measurementFields envelope. Supports the common shapes:
//
//   - additionalMeasurements: [{"name":"x","hashMap":{"k":"v"}}]
//   - additionalFields: {"k":"v"}
//
// Unknown shapes are silently skipped — we'd rather show fewer KPIs
// than crash on a malformed event.
func flattenMeasurements(raw json.RawMessage) []oam.VESMeasurement {
	if len(raw) == 0 {
		return nil
	}
	var body struct {
		AdditionalMeasurements []struct {
			Name    string            `json:"name"`
			HashMap map[string]string `json:"hashMap"`
		} `json:"additionalMeasurements"`
		AdditionalFields map[string]string `json:"additionalFields"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil
	}
	var out []oam.VESMeasurement
	for _, m := range body.AdditionalMeasurements {
		for k, v := range m.HashMap {
			if f, ok := parseFloat(v); ok {
				out = append(out, oam.VESMeasurement{Name: m.Name + "." + k, Value: f})
			}
		}
	}
	for k, v := range body.AdditionalFields {
		if f, ok := parseFloat(v); ok {
			out = append(out, oam.VESMeasurement{Name: k, Value: f})
		}
	}
	return out
}

func parseFloat(s string) (float64, bool) {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return f, true
}
