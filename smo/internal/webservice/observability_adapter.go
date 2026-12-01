// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"time"

	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
)

// LocalObservabilitySource projects the SMO's already-wired OAM and log
// providers into the same schema as remotely polled CU/DU/RIC components.
type LocalObservabilitySource struct {
	OAM  OAMDep
	Logs LogsDep
}

func (s LocalObservabilitySource) Snapshot(target observability.Target, logLimit int) observability.Snapshot {
	now := time.Now().UTC()
	out := observability.Snapshot{
		Name: target.Name, Role: target.Role, Scope: target.Scope, Source: target.Source,
		GNBIDs:                append([]string(nil), target.GNBIDs...),
		EffectiveConfigStatus: "not-configured",
		Healthy:               s.OAM != nil && s.OAM.Healthy(), Status: "healthy", LastPollAt: now,
		Logs: []observability.LogEntry{}, KPIs: []observability.KPI{}, Faults: []observability.Fault{},
	}
	if s.OAM == nil {
		out.Status = "unavailable"
		out.LastError = "SMO OAM provider is not wired"
	} else if !out.Healthy {
		out.Status = "unhealthy"
	}
	if s.Logs != nil {
		for _, entry := range s.Logs.Tail(logLimit, time.Time{}) {
			projected := contract.FromLogger(entry)
			out.Logs = append(out.Logs, observability.LogEntry{
				Sequence: entry.Sequence, At: entry.At, Component: target.Name, Role: target.Role,
				Level: entry.Level, Layer: entry.Layer, Module: entry.Module, RunID: entry.RunID, GNBID: entry.GNBID,
				CorrelationID: entry.CorrelationID, Entity: projected.Entity, Association: projected.Association,
				MessageContext: projected.MessageContext, SFN: entry.SFN, Slot: entry.Slot, Message: entry.Message,
			})
		}
	}
	if s.OAM != nil {
		for _, series := range s.OAM.KPIs() {
			if len(series.Samples) == 0 {
				continue
			}
			latest := series.Samples[len(series.Samples)-1]
			out.KPIs = append(out.KPIs, observability.KPI{Component: target.Name, Role: target.Role, Name: series.Name, Value: latest.Value})
		}
		for _, alarm := range s.OAM.Alarms() {
			digest := sha256.Sum256([]byte(alarm.Source + "\x00" + alarm.EventType + "\x00" + alarm.Cause))
			out.Faults = append(out.Faults, observability.Fault{
				Component: target.Name, Role: target.Role,
				ID: hex.EncodeToString(digest[:12]), Severity: alarm.Severity,
				Source: alarm.Source, Problem: alarm.Cause, At: alarm.LastAt,
			})
		}
	}
	sort.Slice(out.KPIs, func(i, j int) bool { return out.KPIs[i].Name < out.KPIs[j].Name })
	sort.Slice(out.Faults, func(i, j int) bool { return out.Faults[i].At.After(out.Faults[j].At) })
	return out
}
