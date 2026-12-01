<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# odu/ — the O-DU role

The distributed unit of the O-RAN gNB split: **Go control plane over a C
data path**, with the PHY reached across the nFAPI boundary (SCF 222/225)
and the CU across F1. This is the component the repo grew up around —
the root [README](../README.md) describes the overall split and build.

```
   O-CU (ocu/)                Near-RT RIC (ric/)         SMO (smo/)
      │ F1-C (SCTP) + F1-U (GTP-U)   │ E2                   │ O1
      ▼                              ▼                      ▼
   ┌─────────────────────────── O-DU ───────────────────────────┐
   │ Go control plane: F1AP · E2AP+E2SM · O1/NETCONF · RRM · OAM │
   │ C data path:      MAC + scheduler + HARQ · RLC AM/UM ·      │
   │                   nFAPI P7 hot loop · GTP-U (F1-U)          │
   └───────────────────────────│────────────────────────────────┘
                               │ nFAPI P5/P7/P19 over UDP
                               ▼
                     External PHY (High-PHY → O-RU)
```

## Layout

| Path | What it is |
|---|---|
| `cmd/odu/` | the O-DU binary (config load → C data path bring-up → protocol tasks) |
| `internal/f1ap/` | F1AP procedures, DU role (TS 38.473) — setup, UE context, RRC transfer; tx correlation |
| `internal/e2ap/` | E2AP toward the Near-RT RIC, E2-Node role — subscriptions, indications, RIC control |
| `internal/rrm/` | radio resource management: cell/bearer admission, scheduler policy knobs |
| `internal/oam/` | O1/NETCONF server, CM/PM/FM toward the SMO; VES notifications |
| `internal/bridge/` | Go↔C seam: typed calls into the data path, indication up-calls back |
| `internal/webservice/` | local management/diagnostics UI |
| `internal/config/` | typed config + YAML/env/flag loader |
| `c/` | the data path: `src/` (mac, sched, rlc, nfapi, gtp, up, common), `include/` rollup headers, `test/` byte-vector unit tests, static archive `libodu_up.a` (cgo-linked) |

Shared at the repo root with `ocu/`, `ric/`, `smo/`: `codecs/` (generated
F1AP/E2AP/E2SM ASN.1 + nFAPI TLV packages), `libs/`, `internal/sctp`,
`specs/`. The CU side of F1AP lives in `ocu/internal/f1ap` — same
generated PDUs, opposite procedure role.

## Design bar

- **Spec-grounded**: every procedure and IE traces to its pinned spec
  revision (TS 38.473, O-RAN WG3 E2AP/E2SM, SCF 222/225); codecs are
  generated, never hand-written.
- **Hot loop in C, brains in Go**: the per-slot MAC/RLC/nFAPI-P7 path is
  deterministic C; procedures, state machines and management live in Go.
- **Byte-vector tested**: each C layer carries vector tests in `c/test/`;
  Go layers test against generated-codec round-trips.

## Build & run

From the repo root (see root README for the full matrix):

```bash
make odu        # builds the C archive, then cgo-links bin/odu
bin/odu --config deployments/dev-loopback/odu.yaml
```

`deployments/dev-loopback/` wires all four roles on localhost —
`setup.sh` there brings the full chain up.
