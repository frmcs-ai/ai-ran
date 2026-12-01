<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# ocu/ — the O-CU role

The centralised unit of the O-RAN gNB split, packaged as **two sibling
binaries**: O-CU-CP (control plane) and O-CU-UP (user plane), joined by
E1. The CU terminates NG toward the 5G core, Xn toward peer gNBs, F1
toward the DU (`odu/`), and E2 toward the Near-RT RIC (`ric/`).

```
        AMF / UPF (5G core)          peer gNB
           │ NG-C / NG-U                │ Xn-C / Xn-U
           ▼                            ▼
   ┌──────────────────── O-CU ─────────────────────┐
   │  ocu-cp: RRC · NGAP · XnAP · F1AP-CU · E1AP ·  │
   │          E2AP · CHO · slice admission · O1     │
   │  ocu-up: PDCP · SDAP · GTP-U (F1-U / NG-U) ·   │
   │          E1 bearer contexts                    │
   └───────────┬───────────────────────────────────┘
               │ F1-C (SCTP) + F1-U (GTP-U)
               ▼
             O-DU (odu/)
```

## Layout

| Path | What it is |
|---|---|
| `cmd/ocu-cp/` | O-CU-CP binary — NG-C, F1-C, Xn-C, E1, E2 |
| `cmd/ocu-up/` | O-CU-UP binary — F1-U, NG-U, E1 |
| `internal/rrc/` | RRC procedures + ASN.1 (TS 38.331) |
| `internal/ngap/` | NGAP toward the AMF (TS 38.413) |
| `internal/xnap/` | XnAP toward peer gNBs — handover, dual connectivity (TS 38.423) |
| `internal/e1ap/` | E1AP between CU-CP and CU-UP — bearer contexts, multi-CU-UP (TS 37.483) |
| `internal/f1ap/` | F1AP, CU role (cf. `odu/internal/f1ap` for the DU role) |
| `internal/pdcp/` | PDCP entities (TS 38.323) |
| `internal/sdap/` | SDAP QoS-flow ↔ DRB mapping (TS 37.324) |
| `internal/up/` | CU-UP user-plane engine incl. GTP-U tunnels (TS 29.281) |
| `internal/cho/` | conditional handover logic |
| `internal/e2ap/`, `internal/e2sm/` | E2 toward the Near-RT RIC, E2-Node (CU) role |
| `internal/sliceadm/` | per-slice admission control |
| `internal/orchestrator/` | CU-internal lifecycle/coordination of CP↔UP instances |
| `internal/cpcounters/` | CP-side PM counters |
| `internal/oam/` | CU-side O1 / FM / PM toward the SMO |
| `internal/config/` | typed config + YAML/env/flag loader |
| `c/` | CU-UP fast-path pieces in C (built like `odu/c`) |

Shared at the repo root with `odu/`, `ric/`, `smo/`: `codecs/`, `libs/`,
`internal/sctp`, `specs/`. The CU and DU sides of F1AP/E2AP import the
same generated PDU types and implement opposite procedure roles.

## Build & run

From the repo root:

```bash
make ocu        # = ocu-cp + ocu-up (builds the CU C lib first)
bin/ocu-cp --config deployments/dev-loopback/ocu-cp.yaml
bin/ocu-up --config deployments/dev-loopback/ocu-up.yaml
```
