<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# Full-stack gNB bring-up against OAI L1 — one command

`run-full-gnb.sh` brings up the **entire** O-RAN gNB estate against OAI's
real L1 and an OAI rfsim UE, registering through the live mmt-5gc core.
Runtime values are read from local configuration; the launcher fails if any
required file or key is missing.

Create the ignored local rig configuration once and fill every lab-only
subscriber and PDU-session placeholder. The launcher renders the OAI UE
libconfig atomically at mode 0600; no UE identity or authentication material is
tracked in the repository or kept in a shared `$LAB/ue.conf`:

```bash
if [ ! -e deployments/oai-pnf/rig.env ]; then
  install -m 0600 deployments/oai-pnf/rig.env.example deployments/oai-pnf/rig.env
fi
chmod 0600 deployments/oai-pnf/rig.env
$EDITOR deployments/oai-pnf/rig.env
bash deployments/oai-pnf/run-full-gnb.sh      # Ctrl-C tears the estate down
```

For multi-UE runs, `rig.env` also owns `TWO_UE_SECONDARY_IMSI`,
`NUE_IMSI_PREFIX`, `NUE_IMSI_START`, `UE_MNC_SIZE` and the complete
`UE_PDU_SESSION_*` set. `deployments/aws-devbox/multi-ue.env` intentionally
contains load and observation policy only. Both multi-UE launchers reject a
symlinked, wrong-owner or group/world-accessible `rig.env`.

The AWS profile requires both the instance private IPv4 (listener bind) and
the exact public IPv4 or DNS name used by operators. The launcher creates a
self-signed certificate with that public value as an IP/DNS SAN, protects its
key as mode `0600`, and exposes the authenticated dashboard only as
`https://PUBLIC_HOST:PORT/`. The browser must explicitly trust the self-signed
certificate.

`SMO_DASHBOARD_TLS_CERTIFICATE_POLICY=initialize-missing` creates the first
certificate and then preserves it. If an EC2 public address changes, set the
policy to `replace` for one deliberate run, verify the new certificate, and
return the policy to `initialize-missing`. A missing half, expired certificate,
or SAN mismatch stops bring-up; it never falls back to plaintext HTTP.

A1 status callbacks use a separate bearer-protected loopback listener and two
component-owned mode-`0600` token files. The callback is not mounted on the
public dashboard router and its generated bearer never appears in `rig.env`,
process arguments, or logs.

## Slice identity contract

The UE and O1 CM inputs describe the same lab slice: **SST 1 with no
associated SD**. OAI UE libconfig represents no-SD as the numeric 24-bit
sentinel `0xFFFFFF`; the O-DU's initial O1 datastore in the VNF package
(`nf-deployment-packages/aws-oai-rfsim-2x2/o-du-1/o1-datastore.json`)
represents the same octets as `FF:FF:FF`. This is an encoding difference, not two slice identities. The
checked-in sources are TS 23.003 v19.7.0 section 28.4.2 and TS 24.501 v19.7.0
sections 6.4.1.2 and 9.11.2.8.

## What it orchestrates

```
 SMO(127.0.0.1)   Near-RT RIC(127.0.0.2)
        │                  ▲ E2
        │ O1               │
 ┌──────┴─────┐   F1   ┌───┴────┐   N2   ┌─────────────┐
 │   O-DU     ├───────►│ O-CU-CP├───────►│  mmt-5gc AMF │ (k3d core)
 │ (127.0.0.5)│        │127.0.0.3│  E1   └─────────────┘
 └──┬─────────┘        └────┬────┘◄──┐
    │ nFAPI                 │        │ O-CU-UP(127.0.0.4)
    │ P5 SCTP :50001        │ E3
    │ P7 UDP  :50010/11     ▼
 ┌──┴──────────────┐   dApps(E3)
 │ OAI nr-softmodem │  (real L1 / PNF, --rfsim)
 │      (PNF)       │◄── rfsim :4043 ── OAI nr-uesoftmodem (UE)
 └──────────────────┘
```

Steps, each health-gated:
1. Ensure the configured k3d cluster + core are up; **read the AMF NGAP
   address and named port live** and patch only that endpoint into the staged
   CU-CP config.
2. Provision the configured lab subscriber into UDR (idempotent).
3. Run the configured deployment's `setup.sh` for local network prerequisites.
4. Stage dev-loopback configs for RIC/SMO/CU-CP/CU-UP and copy
   `deployments/oai-pnf/odu.yaml` unchanged. That file is the complete,
   strict 40 MHz/106-RB 2x2 O-DU profile; no YAML is generated or patched by
   the launcher.
5. Launch RIC → SMO → CU-CP → CU-UP → O-DU (ordered).
6. Launch the OAI PNF (real L1), then the rfsim UE.
7. Verify: E2 nodes at the RIC, N2 NG Setup at the AMF, F1 at the O-DU,
   UE SIB1/RRC/registration.

## Baseline result (2026-08-15)

Green in one command — the full control-plane estate wires end to end:

| Interface | Signal | Status |
|---|---|---|
| P5 nFAPI | `pnf_param/config/start ok` → `PNF RUNNING` | ✅ |
| P7 nFAPI | PNF-driven slot clock, SSB emitting | ✅ |
| N2 (CU-CP↔AMF) | AMF logs `NG Setup accepted, name=dev-cu-cp` | ✅ |
| E2 (×3↔RIC) | CU-CP `003039`, CU-UP `00303a`, O-DU `00303b` connected | ✅ |
| F1 (O-DU↔CU-CP) | `association up to 127.0.0.3:38472` | ✅ |
| E1 (CU-UP↔CU-CP) | up | ✅ |
| E3 (dApps) | agent up | ✅ |
| OAI UE | initial PBCH sync (MIB decode over our nFAPI) | ✅ |
| UE registration | SIB1 → PRACH → RA → RRC → REGISTERED | ⏳ rfsim-timing |

## The rfsim bootstrap deadlock (not a code defect)

Registration does not close **deterministically** in one shot over
rfsim, and it is **not** a stack regression: `git diff 54882c8..HEAD`
across the entire DL emission path (`l2_worker.c`, the golden
`oai_*_tmpl.h`, `nfapi_io.c`, `nfapi_p7.c`) is **empty** — byte-identical
to the commit that provably registered (`54882c8`, M5 stage 2c).

Mechanism, confirmed from the wire + OAI source
(`phy_procedures_nr_gNB.c:286`, `no corresponding tx_data.request …
(out of 0)`):

- With no UE connected, the rfsim PNF's L1 **free-runs several × real
  time**, flooding `SLOT.ind` faster than the O-DU services it. Only
  ~25 SSB occasions get emitted against thousands of PNF frames, so the
  SSB is too **sparse** for the UE to hold PBCH lock.
- The UE therefore never sustains sync long enough to start the rfsim
  sample exchange that would **pace the PNF back to real time** — a
  bootstrap deadlock. Where the UE does briefly lock, the per-slot
  DL_TTI+TX_Data pair for the *current* slot races behind the PNF's
  pointer, so SIB1's PDSCH payload (`TX_req->Number_of_PDUs == 0`) is
  missing.

### Levers to make it deterministic (next)
- Pace the PNF from t0 (don't let the L1 free-run before the UE
  connects), or throttle O-DU→PNF so the nFAPI slot handshake keeps the
  PNF in lockstep instead of dropping inbound `SLOT.ind`.
- Emit SSB/SIB1 with a slot **lead** relative to the PNF pointer (as the
  PRACH/RAR/Msg4 paths already do) so DL_TTI+TX_Data land together ahead
  of processing — bounded by the SSB's fixed SFN.
- This lands with the planned surgery (real slot scheduler + live Msg4 +
  SRB1 RLC-AM) that replaces the golden-template splices.
