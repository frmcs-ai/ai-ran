<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# smo/ — the SMO role

Service Management and Orchestration — the topmost northbound function
in the monorepo, sibling of `odu/`, `ocu/`, and `ric/`. The SMO
terminates **O1** (toward managed O-DU/O-CU/O-RU functions), **O2**
(toward the O-Cloud), and produces **A1** (toward the Near-RT RIC). It
hosts the Non-RT RIC framework (long-loop control, rApp lifecycle, A1
policy production), the Network Function Orchestrator, and the R1
surface that rApps consume.

```
      operators / rApps / intent
               │ R1 · web UI · smoctl
               ▼
   ┌──────────────── SMO ─────────────────┐
   │  Non-RT RIC · NFO · inventory ·       │
   │  intent · CM store · audit · auth     │
   └──┬──────────────┬──────────────┬─────┘
      │ O1 (NETCONF/  │ O2 (ims/dms) │ A1 (policy, EI, ML)
      │  VES, CM/PM/FM)│              │
      ▼               ▼              ▼
   O-DU · O-CU     O-Cloud       Near-RT RIC (ric/)
```

## Layout

| Path | What it is |
|---|---|
| `cmd/smo/` | the SMO binary entrypoint |
| `cmd/smoctl/` | operator CLI against the running SMO |
| `internal/o1/` | O1 NETCONF/SSH client + VES collector + PM file fetch; CM/PM/FM toward managed functions (O-RAN WG10 O1-Interface) |
| `internal/o2/` | O2ims (inventory, monitoring) and O2dms (SOL 003 vnflcm) clients toward the O-Cloud (O-RAN WG6) |
| `internal/a1/` | A1 (O-RAN WG2 A1AP/A1TD, `specs/oran/wg2`): A1-P Consumer toward the Near-RT RICs through the generated `codecs/gen/a1/policy` client, receiver of their policy status notifications, and A1-EI Producer server (`codecs/gen/a1/ei`) offering A1TD EI types |
| `internal/nonrtric/` | Non-RT RIC framework: operator intents realised as A1 policies (A1TD policy type identifier + PolicyObject) on every RIC, closed loop over the reported enforcement status |
| `internal/rapp/` | R1 interface + rApp hosting surface (O-RAN WG2 R1-GAP) |
| `internal/nfo/` | Network Function Orchestrator — RAN NF lifecycle across the O-Cloud |
| `internal/targets/` | process-local runtime projection of active canonical topology plus connection state |
| `internal/cmstore/` | configuration-management store backing O1 CM |
| `internal/intent/` | intent-based management layer above raw CM |
| `internal/notify/` | notification fan-out (alarms, events, subscriptions) |
| `internal/auth/`, `internal/audit/` | operator authentication + audit log |
| `internal/webservice/` | SMO web UI |
| `internal/oam/` | SMO-internal observability (health probes, self FM/PM) |
| `internal/config/` | typed SMO config + YAML/env/flag loader |

Shared at the repo root with `odu/`, `ocu/`, `ric/`: `codecs/`, `libs/`,
`internal/sctp`, `specs/`. The O1 YANG models (`codecs/gen/o1`) are
shared with the managed side (`odu/internal/oam`, `ocu/internal/oam`) —
only the role (server on the managed function vs client on the SMO)
differs.

## Build & run

From the repo root:

```bash
make smo
bin/smo --config deployments/dev-loopback/smo.yaml
```
