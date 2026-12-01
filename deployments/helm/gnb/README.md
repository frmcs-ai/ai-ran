<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# gnb Helm chart

Deploys the five gNB network functions — O-DU, O-CU-CP, O-CU-UP,
Near-RT RIC, SMO — as Kubernetes Deployments + Services + ConfigMaps.

## Build images

One image per NF, from the repo root:

```sh
for nf in odu ocu-cp ocu-up ric smo; do
  docker build -f deployments/docker/Dockerfile \
    --build-arg TARGET=$nf -t gnb-$nf:dev .
done
```

## Install

```sh
helm install rel1 deployments/helm/gnb \
  --set image.registry=myregistry/ --set image.tag=dev
```

## Endpoint consistency

Peer endpoints are templated from release-scoped Service DNS
(`<release>-ric`, `<release>-ocu-cp`, …), so a single install wires
F1 (DU→CU-CP), F1-U (DU→CU-UP), E1 (CU-UP→CU-CP), E2 (DU/CU→RIC) and
A1 (SMO→RIC) consistently — the mismatch class `gnbcheck` guards at
the file level cannot occur here because both sides derive from the
same Service name. The chart's rendered configs are checked against
`gnbcheck` in CI (see `deployments/helm/gnb_render_test.go`).

## Toggle NFs

Disable any NF via `--set components.smo.enabled=false`, override
replicas/resources per NF under `components.<nf>`.

## SMO topology state

The chart creates one release-owned PVC for `/var/lib/gnb` in the SMO pod and
copies `smo.topologySeed` to `/var/lib/gnb/smo/topology.json` only when that
file is absent. Pod restarts and chart upgrades therefore preserve topology
revisions and GUI changes.

The default seed is deliberately empty. A reusable chart cannot infer managed
gNB identities, reachable O1/observability endpoints, pinned host keys, or
credential-file references. Supply an explicit `smo.topologySeed`, set
`smo.o1CredentialsSecretName`, and reference a mounted key below
`/var/run/secrets/gnb/o1` from each component's `password_file` or
`private_key_file`. The chart rejects a non-empty component seed without
that Secret. To use an existing persistent volume, set
`smo.state.existingClaim`; otherwise configure `smo.state.storageClassName`,
`accessModes`, and `size` as needed.

`ric.httpBearerTokenSecretName` must name an operator-managed Secret with two
distinct keys: `ric-http-token` for RIC API requests and `a1-callback-token`
for RIC-to-SMO policy-status callbacks. The chart mounts both as read-only
files; token values never belong in Helm values or rendered ConfigMaps.

Every component observability contract must state `auth_mode` explicitly:
`none` requires an empty `bearer_token_file`, while `bearer-file` requires an
absolute protected-file reference. An `effective_config_instance` is required
exactly when `effective_config_url` is present. Helm rejects stale seed shapes;
the SMO then applies the complete canonical topology validation at startup.
The configured `dashboard.topology_reconcile_interval` drives periodic runtime
convergence from the durable topology and is independent of CM polling.
Preflight concurrency, redirect limits, and create/delete request limits are
also explicit under `dashboard.topology_*`; deployments do not inherit hidden
operational constants from handlers.
