# One cell on Kubernetes

This directory deploys the control plane `cmd/control` and its workers for **one tenant
and one namespace**, called a cell. Nothing in the images names a tenant, a namespace, a
worker pool or a Domain Pack. The operator supplies all of them here.

The base is a Kustomize directory. Copy it or lay an overlay on it. The end-to-end test
[`tests/staging/deployed.py`](../../tests/staging/deployed.py) is a complete worked
example: it deploys a cell `northwind/pilot` with a signed Pack, a worker on the Pack's
pool and incident review, on a real cluster. Run it with `sh tests/ci_suite.sh deployed`.

This is the `wf/v1` line. See [implementation status](../../docs/implementation-status.md)
for what the deployed composition does not have.

## Two images of the control plane

The control plane is one command in two builds
([ADR 008](../../design/release-gates/ADR-008-layering.md)). Each is a target of the
[`Dockerfile`](../../Dockerfile), and both put the binary at `/control`, so these manifests
run either one. Choose by replacing the image `registry.invalid/tessora/control` in an
overlay, everywhere it appears: the three Deployments, the `migrate` Job and the canary.

| Target | What the cell has |
|---|---|
| `control` | The orchestration core with the process management module. With `TESSORA_RECONCILIATION_KEY`, two people and a signed statement close an incident. One operator cannot close |
| `core` | The orchestration core alone. No human task, no case and no review by two people. One operator closes an incident as failed with the recovery action `close`, when nothing is outstanding on the run. The build refuses `TESSORA_RECONCILIATION_KEY`: a role with that key does not start |

Each role logs which build it is when it starts, as `"composition":"core"` or
`"composition":"bpm"`.

A scope that requires two people has a row in `wf.incident_policy`. The image `core` does
not serve such a scope: its roles stop being ready. To add process management to a cell
that started on the core, insert that row, add `TESSORA_RECONCILIATION_KEY` to the
ConfigMap `cell`, and change the image to `control`. The end-to-end test does exactly
this. The way back is not supported while the scope has reconciliation records, which
refer to the row.

## Configuration

Every role reads the ConfigMap `cell` once at startup. A missing or invalid required
value stops the role. Nothing has a default.

| Key | Meaning |
|---|---|
| `TESSORA_TENANT`, `TESSORA_NAMESPACE` | Required. The one scope this deployment serves. Lowercase letter first, then at most 30 lowercase letters, digits or underscores |
| `TESSORA_DOMAIN_PACK` | The exact edition to run, such as `inspection@1.0.0` |
| `TESSORA_PACK_FILE`, `TESSORA_PACK_SHA256` | The bundle, mounted from the ConfigMap `pack` at `/pack`, and its pin |
| `TESSORA_PACK_RELEASE`, `TESSORA_PACK_PUBLISHER` | The developer's signed release and public key. An unsigned bundle is refused |
| `TESSORA_PACK_PROOF`, `TESSORA_PACK_BUILDER` | The builder's attestation and public key. Both or neither. A new approval needs them |
| `TESSORA_OIDC_ISSUER`, `TESSORA_OIDC_CLIENT_ID`, `TESSORA_OIDC_REDIRECT_URL` | Member sign-in. All three together |
| `TESSORA_OIDC_SECRET_FILE` | The client secret, mounted from the Secret `oidc` at `/oidc` |
| `TESSORA_OIDC_CA_FILE` | The only authority trusted for a private issuer. Without it the public roots apply |
| `TESSORA_WORKFLOW_RECOVERY` | `1` mounts the operator's status and recovery routes. Needs sign-in |
| `TESSORA_RECONCILIATION_KEY` | The reconciliation authority's public key. Mounts incident review. Needs recovery. Only the image `control`: the image `core` refuses it |
| `TESSORA_RECOVER_OWN_RUN` | `1` lets the person who started a run recover it, when that person has the operator role. Off by default. Needs recovery. The review of an incident by two people keeps refusing the initiator |
| `TESSORA_SIDECAR_ONLY_POOLS` | Pool names separated by commas, without spaces. The Controller refuses an embedded Runtime for these pools. A name that is not a pool of the cell stops the start |
| `TESSORA_REPLY_ROLES` | Role names separated by commas, without spaces. Each names an outside system that may answer a wait of a flow ([ADR 008](../../design/release-gates/ADR-008-layering.md), section 8). The system calls `POST /v1/namespaces/NS/executions/RUN/replies` on the API with a certificate of the cell's authority whose role is `reply-` followed by the name. A flow decides which of its waits a role may answer, and with which outcomes. Without the setting the route is not mounted. The manifests here issue no such certificate and open no network path for it |
| `TESSORA_POOL_LIMITS` | A JSON object with one entry for each pool that departs from the defaults, such as `{"echo":{"leaseSeconds":120,"taskSeconds":600,"slots":8}}`. `leaseSeconds` is the length of a claim and of each renewal, 15 to 3600, default 60. `taskSeconds` is how long a task may run without a heartbeat, up to 86400, default 45. `slots` is how many tasks the pool's Runtimes are meant to hold at once, up to 512, default 1: the broker hands out at most twice as many dispatches that are not yet claimed. The Controller does not change a consumer in a deployed cell, so give the pool's consumer that size in step 3 below. An unknown field, a value out of range and a name that is not a pool of the cell stop the start. Every role must read the same value, so change it with a restart of the whole cell, and upgrade the workers of a pool before its task time is raised above its lease |

The Compose file of the lab accepts the same keys, so a feature can be tried there first.
[`tests/test_compose.py`](../../tests/test_compose.py) keeps the two lists equal.

## What the operator provides

1. **Identities.** One Secret `<account>-identity` per ServiceAccount, with `tls.crt`,
   `tls.key` and `ca.crt`. The certificate carries one URI,
   `spiffe://tessora.internal/<tenant>/<namespace>/<role>`. A role is trusted only in its
   own cell.
2. **The database.** The `migrate` Job applies the migrations. Then, as the deployment
   owner, run [`tenant-isolation.sql`](../tenant-isolation.sql) and
   [`staging-binding.sql`](../staging-binding.sql) with `-v tenant=… -v ns=…`. The second
   binds the three runtime logins to this cell and to no other.
3. **The broker.** The streams `WORK` and `RESULTS`, one consumer
   `work-<tenant>-<pool>` per pool and `kernel-<tenant>`, and per-role permissions. A
   pool's consumer has a `max_ack_pending` of twice the pool's `slots` in
   `TESSORA_POOL_LIMITS`, which is 2 for a pool that sets none. No
   control role or worker can create a stream. Each pool's role may also send
   requests of the worker Runtime protocol under its own pool, and the `api` role
   answers them ([`runtime-contract.md`](../../design/runtime-contract.md#embedded-mode)).
   `nats_conf` and `fixture streams` in the end-to-end test show the exact set.

## Worker pools

The cell serves the built-in pools `echo` and `length`, and one pool for each task of the
configured Domain Pack. A Pack's pool name is derived from its signed release, so only
the approved image can serve it.

A worker for a pool is its own Deployment and ServiceAccount, with the role
`worker-<pool>` in its certificate. The control plane accepts a claim for a pool only from
that role. A Go worker calls `cell.Serve` from [`sdk/go/cell`](../../sdk/go/cell/cell.go),
which reads the cell and its identity from the same mounts as the built-in workers.

## A Domain Pack

Only a release signed by its developer runs here. Follow
[the provenance procedure](../../design/stabilization/pack-provenance-0.17.0.md): enroll
the developer and approve the build with [`pack-publisher.sql`](../pack-publisher.sql),
as a database operator who is not the scheduler. Put `pack.json`, `release.json` and
`proof.json` in the ConfigMap `pack` and set the keys above. The scheduler adopts the
edition when it starts. A host whose Pack differs from the adopted one stops serving.

Changing the active edition while the cell runs is not mounted. Replace the
configuration and restart the roles.

A Pack declares HTTP routes with `domainpack.Route`. The operator listener mounts each
one at `/v1/namespaces/<namespace>/packs/<pack>/<path>` and hands it to the
`store.RouteApplication` that the composition registered. No route in the platform
belongs to a particular Pack. `cmd/control` links no Pack code and registers no
application, so a bundle, which is data only, serves no route there yet.

## Operators

When sign-in is configured, the `api` role opens a second listener on port 8444. It asks
for no client certificate, because members hold none. Apart from sign-in itself, every
route on it needs a member session:

| Route | Needs |
|---|---|
| `GET /auth/login`, `GET /auth/callback` | The three sign-in keys |
| `POST …/registry/runs/{id}/recovery` | `TESSORA_WORKFLOW_RECOVERY=1`. Actions `status`, `tree`, `restart`, `waive`. The action `close` is refused with `403` here: this binary installs the process management module, where closing an incident takes two people |
| `POST …/registry/incidents` | `TESSORA_RECONCILIATION_KEY`. List, inspect, prepare, propose, approve, reject |
| `POST …/registry/runtimes` | The role `workflow-operator`. Pause, resume, drain, disable, slot limit and list of [worker Runtimes](../../design/runtime-contract.md#controlling-a-runtime) |

Incident review also needs the authority's key in `wf.incident_policy`, its evidence in
`wf.reconciliation_record` and two different operators with the role
`workflow-operator` in `wf.member`.

The NetworkPolicy `operator` admits port 8444 only from pods labelled
`operator-gateway: allowed`. Put the gateway that members reach in such a pod. The
default policy denies all egress, so add a policy that lets `api` reach the identity
provider.
