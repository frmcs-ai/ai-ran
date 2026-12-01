<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# Examples — xApps and rApps

Reference applications that integrate with the Near-RT RIC (xApps) and
the SMO Non-RT RIC (rApps) via their HTTP APIs. These are the canonical
"hello world" integrations — copy and adapt for production xApps/rApps.

## xApps

### `kpm-monitor`

Registers with the RIC xApp Hub, subscribes to KPM Indications from
every E2 Node connected to the RIC, and tails the SSE stream of
Indications.

```bash
go build ./examples/xapps/kpm-monitor
./kpm-monitor --hub http://localhost:7080 --ran-fn-id 2 --name kpm-monitor
```

Flags:

| Flag           | Default                  | Description                          |
| -------------- | ------------------------ | ------------------------------------ |
| `--hub`        | `http://localhost:7080` | RIC xApp Hub HTTP base URL          |
| `--name`       | `kpm-monitor`            | xApp display name (Hub-side)        |
| `--ran-fn-id`  | `2`                      | RAN function ID to subscribe to     |

## rApps

### `policy-driver`

Registers with the SMO rApp Hub, tails the data-access event stream,
and publishes a slice-PRB-quota policy intent on a configurable
cadence. The SMO Non-RT RIC consumes the intent and forwards it as an
A1-P policy to its configured Near-RT RICs.

```bash
go build ./examples/rapps/policy-driver
./policy-driver --hub http://localhost:8080 --name policy-driver \
    --tick 30s --slice-sst 1 --slice-sd 100 --ratio 60
```

Flags:

| Flag            | Default                  | Description                          |
| --------------- | ------------------------ | ------------------------------------ |
| `--hub`         | `http://localhost:8080` | SMO rApp Hub HTTP base URL          |
| `--name`        | `policy-driver`          | rApp display name (Hub-side)        |
| `--tick`        | `30s`                    | Policy republish interval            |
| `--slice-sst`   | `1`                      | Slice SST (S-NSSAI)                  |
| `--slice-sd`    | `100`                    | Slice SD (S-NSSAI, 24-bit)          |
| `--ratio`       | `60`                     | PRB-quota ratio (percent)           |

## Logging + trace propagation

Both examples use the shared `libs/logger` and `libs/tracectx`
packages, so the trace ID generated in each binary is:

* attached to every log record (`trace_id=...`),
* injected as a W3C `traceparent` header on every outbound HTTP request,
* extractable on the SMO / RIC side via `tracectx.ExtractHTTP`.

The examples explicitly select text output in their logger configuration.
Change their `logger.Config.Format` to `json` for structured ingestion.
