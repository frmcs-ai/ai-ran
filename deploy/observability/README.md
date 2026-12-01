<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# Observability stack — mmt-studio-gnb

Local-dev observability for the five long-running binaries (ODU, OCU-CP,
OCU-UP, RIC, SMO). Ships:

* **OpenTelemetry Collector** — central ingest for traces, metrics, and
  logs over OTLP gRPC (`:4317`) and HTTP (`:4318`).
* **Prometheus** — scrapes the collector plus each component's own
  `/metrics` endpoint; evaluates the alert rules under `alerts/`.
* **Grafana** — pre-provisioned datasource + overview dashboard.

## Bring up

```bash
docker compose -f deploy/observability/docker-compose.yml up -d
```

* Grafana: <http://localhost:3000> (admin/admin)
* Prometheus: <http://localhost:9090>
* Collector own metrics: <http://localhost:8888/metrics>
* Collector → Prom exporter: <http://localhost:8889/metrics>

## Point the components at the collector

Each Go binary reads `OTEL_EXPORTER_OTLP_ENDPOINT` (and optionally
`OTEL_SERVICE_NAME`) at startup:

```bash
export OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4317
export OTEL_SERVICE_NAME=odu        # one of: odu, ocu-cp, ocu-up, ric, smo
./bin/odu --config odu/config.yaml
```

## Component metric ports

The Prometheus scrape config in `prometheus/prometheus.yml` expects
`/metrics` on:

| Component | Port  |
| --------- | ----- |
| ODU       | 9101 |
| OCU-CP    | 9102 |
| OCU-UP    | 9103 |
| RIC       | 9104 |
| SMO       | 9105 |

If you bind different ports in your component config, edit the scrape
targets to match.

## Alert rules

`alerts/mmt-studio-gnb.yml` covers:

* SCTP reconnect storms, RX drops, association down
* FM critical alarms active, alarm-raise rate elevated
* L1 heartbeat lost / stale
* RIC subscriptions without indications
* RRM cell at capacity

Plug an Alertmanager into `prometheus.yml > alerting > alertmanagers`
once you have one available.
