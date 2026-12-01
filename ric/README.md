<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# ric/ — the Near-RT RIC role

The Near-Real-Time RAN Intelligent Controller: terminates **E2** from
the E2 Nodes in this monorepo (O-DU, O-CU-CP), runs the E2 Service
Model consumers, hosts xApps, consumes **A1** policy from the Non-RT
RIC in `smo/`, and reports up over **O1**.

```
            SMO / Non-RT RIC (smo/)
               │ A1 (policy, EI)        │ O1
               ▼                        ▼
   ┌───────────── Near-RT RIC ──────────────┐
   │  E2AP server · E2SM consumers           │
   │  (schema-backed KPM · RC · NI)           │
   │  xApp surface (gRPC + HTTP) ·           │
   │  conflict mitigation · O1 agent         │
   └───────┬────────────────────────────────┘
           │ E2 (SCTP)
           ▼
     E2 Nodes: O-DU (odu/) · O-CU-CP (ocu/)
```

## Layout

| Path | What it is |
|---|---|
| `cmd/ric/` | the RIC binary entrypoint |
| `internal/e2ap/` | RIC-side E2AP server (O-RAN WG3 E2AP §7–8) — accepts E2 setup from E2 Nodes, manages subscriptions, dispatches indications, issues RIC control |
| `internal/e2sm/` | schema-backed consumers: KPM (metrics), RC (control), and NI (network interface); LLC/CCC remain unavailable until their current normative ASN.1/JSON wire paths are implemented and audited |
| `internal/xapp/` | hosted xApp API surface (gRPC + HTTP) |
| `internal/a1/` | A1 northbound consumer — policies and enrichment information from the Non-RT RIC (mirror of `smo/internal/a1`, the producer side) |
| `internal/conflict/` | locally configured conflict mitigation between competing xApp control actions; the local O-RAN WG3 conflict-mitigation source is an informative Technical Report, so operator policy remains explicit |
| `internal/oam/` | RIC-side O1 / FM / PM |
| `internal/config/` | typed RIC config + YAML/env/flag loader |

Shared at the repo root with `odu/`, `ocu/`, `smo/`: `codecs/` (the E2
protocol envelope in `codecs/gen/e2ap` is the same package the DU and
CU sides use — only the role and who-initiates differ), `libs/`,
`internal/sctp`, `specs/`.

## Build & run

From the repo root:

```bash
make ric
bin/ric --config deployments/dev-loopback/ric.yaml
```
