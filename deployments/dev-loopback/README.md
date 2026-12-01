# dev-loopback — run all five binaries on one workstation

A complete spec-port-correct deployment of SMO + RIC + OCU-CP +
OCU-UP + ODU on a single Linux host, using loopback aliases so
each binary owns its own IP and the standard TS 38.4xx /
O-RAN ports stay unmodified.

## IP layout

| IP | Binary | Why |
|---|---|---|
| 127.0.0.1 | SMO | dashboard at the canonical loopback so `http://127.0.0.1:7090` works out of the box |
| 127.0.0.2 | Near-RT RIC | E2AP listener on the well-known 36421 |
| 127.0.0.3 | O-CU-CP | F1AP 38472 + E1AP 38462 + XnAP 38422 listeners |
| 127.0.0.4 | O-CU-UP | GTP-U 2152 (N3 + F1-U) without colliding with the DU |
| 127.0.0.5 | O-DU | F1AP listener for the DU + its own GTP-U 2152 |

Each IP gets the full standard port set per the YAMLs in this
folder — so configs read like production.

## Quick start

```bash
# One-time: add loopback aliases (needs sudo; survives until reboot)
./setup.sh

# Build all binaries from the repo root
( cd ../.. && go build -o /tmp/smo    ./smo/cmd/smo )
( cd ../.. && go build -o /tmp/ric    ./ric/cmd/ric )
( cd ../.. && go build -o /tmp/ocu-cp ./ocu/cmd/ocu-cp )
( cd ../.. && go build -o /tmp/ocu-up ./ocu/cmd/ocu-up )
( cd ../.. && go build -o /tmp/odu    ./odu/cmd/odu )

# Run each in its own terminal (or tmux pane):
/tmp/smo    -config smo.yaml
/tmp/ric    -config ric.yaml
/tmp/ocu-cp -config ocu-cp.yaml
/tmp/ocu-up -config ocu-up.yaml
/tmp/odu    -config odu.yaml

# All five up? Dashboards:
#   SMO       http://127.0.0.1:7090
#   RIC       http://127.0.0.2:9999/logs?html=1
#   OCU-CP    http://127.0.0.3:5080
#   OCU-UP    http://127.0.0.4:5080
#   ODU       http://127.0.0.5:5080
```

## Teardown

```bash
./teardown.sh   # removes the loopback aliases
```

(System reboot also removes them — they're not persistent across
boots by default. Use `systemd-networkd` / NetworkManager if you
want them to stick.)

## Why loopback aliases instead of Docker?

For dev work on one machine:

- **Spec-correct ports** — no need to rewrite `f1ap_bind: 38472`
  per instance. Configs look like production.
- **No container runtime tax** — SCTP, DPDK, hugepages all
  Just Work on bare metal.
- **Inspect via `ss -tlnp`** — each row shows a different IP
  bound to the same well-known port. Easy to read.
- **No Docker SCTP gymnastics** — `--network=host`,
  `--privileged`, kernel modules etc.

When you need real isolation or K8s parity, switch to
`deployments/docker-compose/` (TODO) or per-binary K8s pods.

## What's in each YAML

The five files in this folder set:

- `log_level: INFO` + `log_file: /var/log/gnb/<binary>/<binary>.log`
- Each protocol enable flag + `local_addr` / `bind_addr` /
  `remote_addr` field — pre-wired with the right loopback IP
  so the binaries find each other on boot.
- Dashboard listeners (5080 / 7090 / 9999) on the binary's IP.
- NETCONF listeners on port 830 — needs root or
  `setcap cap_net_bind_service` on the binary. Use 8830 if you
  don't want to deal with caps.

The log paths default to `/var/log/gnb/...` — `setup.sh` creates
those directories. If you'd rather log under `$HOME/.local/log/`
edit the `log_file:` line in each YAML.

## SCTP requirement

You need the `sctp` kernel module loaded:

```bash
sudo modprobe sctp
lsmod | grep sctp
```

Without it, F1AP / NGAP / XnAP / E1AP / E2AP will fail at boot
with `socket: protocol not supported`.

## NETCONF port 830

Binding to port < 1024 needs root or the
`cap_net_bind_service` capability. Easiest dev path:

```bash
sudo setcap 'cap_net_bind_service=+ep' /tmp/ocu-cp
sudo setcap 'cap_net_bind_service=+ep' /tmp/ocu-up
sudo setcap 'cap_net_bind_service=+ep' /tmp/odu
sudo setcap 'cap_net_bind_service=+ep' /tmp/ric
```

Or change the `netconf_bind:` line in each YAML to `:8830`.

## Common gotchas

- **macOS**: `ip addr` doesn't exist. Use `sudo ifconfig lo0 alias 127.0.0.2`
  (and `… 127.0.0.3`, etc.).
- **GTP-U raw socket on CU-UP / DU**: may need
  `setcap cap_net_raw=+ep` depending on how the C bridge opens its socket.
- **AMF/UPF endpoints**: this deployment doesn't include an AMF
  or UPF. Either point the CU-CP at an external AMF
  (Open5GS, free5GC) by editing `ngap.amfs:` in `ocu-cp.yaml`,
  or stub it out with `ngap.enable: false`.
