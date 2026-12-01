// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package oam is the SMO's *internal* observability surface — not to
// be confused with O1, which is the SMO's *external* OAM toward
// managed RAN functions. The SMO itself is a network function that
// needs its own FM/PM/health/audit:
//
//   - Health  — readiness + liveness probes for cmd/smo.
//   - Metrics — Prometheus exposition: per-subsystem counters
//     (A1 policies in flight, O1 sessions up, O2dms
//     deployments pending, R1 rApps connected).
//   - Audit   — append-only log of policy + lifecycle decisions
//     (who/what/when on every A1 policy push, NfDeployment
//     change, rApp registration).
//
// Layout:
//
//	oam.go           — HTTP listener (health + metrics + audit) and Manager.
//	correlation.go   — alarm correlation window.
//	kpi.go           — KPI series engine; pmingest.go feeds it from PM.
//	ves_bridge.go    — VES events to alarm and KPI rows.
//	audit.go, logring.go, structuredlog.go, retry.go, httpclient.go.
package oam
