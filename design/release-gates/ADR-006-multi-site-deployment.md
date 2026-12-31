# ADR 006 · Several sites joined by a global NATS

**Accepted by the owner, 31 December 2026. Not implemented. Nothing in it has been
tested.** It was written at the owner's request on that day, and the premises below
were confirmed by the owner on that day. The 0.6.1 specification has no design for more
than one site, so this record adds one. It does not edit the
[0.6.1 snapshot](../../spec/README.md) and it changes no contract of the running line.

## Context

The owner's case is one company with several sites. Each site has its own Kubernetes
cluster and its own database. The sites are joined by a global NATS arrangement. Most
work runs inside the site that started it. The purpose is that a site keeps working
when it is cut off from the others.

The 0.6.1 text does not cover this. A search of its architecture, transport, operations,
security and identity documents found no multi-site or multi-region design, and the
prefix in
[`nats-topology.json`](../../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/nats-topology.json)
is `ts.v1.{tenant}.{namespace}`, with no site.

Premises confirmed by the owner on 31 December 2026:

1. The existing global NATS is a super-cluster, joined by gateways, with leaf nodes.
   This record assumes every site attaches to it as a leaf node, and that no site is
   itself a member cluster of the super-cluster.
2. The super-cluster may hold cross-site messages on its disks until they are delivered.
3. Tenant and namespace names are the same across the company. A site is a separate
   dimension.

## Decision

1. **One complete Tessora per site.** A site is one Kubernetes cluster with its own
   control plane, PostgreSQL, NATS cluster and workers. It holds one cell or several
   ([deployment guide](../../deploy/kubernetes/README.md)). Work inside a site depends
   on nothing outside it.
2. **One authority per run.** A run belongs to the site that started it. Only that
   site's kernel appends its history. No run state, database or stream is stretched
   across sites.
3. **Site is a deployment dimension, not a scope level.** The hierarchy tenant,
   namespace, case, run, task, attempt is unchanged. Each deployment gains one site
   identifier. It appears in cross-site messages, in workload identities and in
   exported audit data, and in no existing key. The same tenant and namespace can
   therefore exist in several sites.
4. **Each site's NATS is a leaf node with its own JetStream domain.** The site runs a
   NATS cluster of three servers and connects out to the nearest cluster of the
   super-cluster. A site is not joined to the super-cluster by a gateway.
5. **The account that Tessora uses inside a site does not cross the leaf connection.**
   A second account, bound to the leaf connection, carries the cross-site subjects and
   nothing else. Isolation rests on this account boundary and not on a naming
   convention.
6. **Local subjects and streams are unchanged.** They keep the forms of the
   specification and of the [Runtime contract](../runtime-contract.md), and gain no
   site token.
7. **Cross-site messages use their own prefix,**
   `tsx.v1.{toSite}.{fromSite}.{tenant}.{namespace}.{kind}`. The kinds are `call`,
   `reply`, `event` and `status`. On the super-cluster, the user a site connects as may
   publish only `tsx.v1.*.{itsSite}.>` and receive only `tsx.v1.{itsSite}.>`, so a site
   cannot name another site as the sender.
8. **One exchange stream on the super-cluster.** It captures `tsx.v1.>` and keeps
   messages for a limited time. The sending site's relay publishes from its outbox with
   the message identifier and marks the row sent only after the acknowledgement. The
   receiving site reads through its own durable consumer, commits to its inbox, then
   acknowledges. A message is at most 64 KiB and carries identifiers, digests and small
   inputs. Large data travels as an object storage reference.
9. **Every cross-site message is signed by the sending site.** The receiving site
   verifies it against a key it enrolled locally, in the way a Domain Pack publisher is
   enrolled and approved. A message never proves ownership, and the transport alone
   never proves which site sent it. The receiving site checks signature, sending site,
   tenant, namespace and entry point on receipt and again at the final dispatch fence.
10. **A workflow calls a workflow.** This is the main form of cross-site work. The
    rules are in [Cross-site work](#cross-site-work).
11. **Publication.** A workflow definition or Domain Pack is an immutable, signed
    artifact that is built in one place. Each site fetches it and adopts it by its own
    local approval, then keeps it in its own database. A site that is cut off keeps
    running what it adopted. The first step distributes the files through deployment
    configuration, which needs no code change.
12. **Identity stays per site.** Members and roles are stored in each site. Each site
    has its own certificate authority for workload identities. The person who caused a
    cross-site call travels with it as evidence only. The called site runs the work
    under a local service principal that it authorized itself. A call from one tenant
    to another is refused in the first version.
13. **Status and audit.** The authoritative records stay in the owning site. A global
    view is read-only, may lag, and shows for each site the time its data is current
    to. Restart, waive and incident review happen only at the owning site. Only
    identifiers, states, times and digests leave a site.

## Global NATS

| Subject | Gateway, as a member of the super-cluster | Leaf node |
|---|---|---|
| Connection | Both clusters must accept connections from each other | The site dials out on one connection and opens no inbound port |
| JetStream | A stream's replicas stay in one cluster. A gateway carries interest, not stream copies | With its own domain the site has an independent JetStream and its own Raft groups |
| While cut off | Creating or changing a stream or consumer needs a majority of the meta group. The side without it can only use what already exists | Local publish and subscribe, request and reply, and JetStream keep working |
| Isolation | Routes and gateways widen where a message can go and form no boundary | With a dedicated account, only the subjects that account imports and exports cross the link |

The leaf node is chosen for the third and fourth rows.

- A leaf that has no domain of its own collides with the hub's JetStream. A leaf that
  shares the hub's system account and sets no domain extends the hub's JetStream, so a
  stream created in the site may be placed on the hub.
- The exchange stream lives in one cluster of the super-cluster, because replication
  stays inside one cluster. Its placement is chosen when it is created. While that
  cluster is down, cross-site exchange pauses, local work continues and outgoing
  messages wait in the sender's outbox.
- A site reaches the exchange stream through the domain prefix `$JS.{domain}.API`. When
  the two domains differ, the leaf connection denies `$JS.API.>`, `$KV.>` and `$OBJ.>`
  in both directions. Permissions are set on the hub, on the user the leaf connects as,
  and must name the prefixed form.
- A site lists several servers of its nearest cluster, so the loss of one server only
  causes a reconnect.

## Cross-site work

| Form | How it works | While the link is down | Use |
|---|---|---|---|
| A. A workflow calls a workflow | The run in site A reaches a remote call step, sends a request and waits at that step. Site B verifies the request, starts a run under its own authority and replies when it completes | The run in A waits at that step and every other run in A continues. The request waits in A's outbox or in the exchange stream and takes effect once after the link returns. A durable timer in A turns a long wait into an incident or an alternative branch | Cooperation that needs a result |
| B. One-way event | Site A publishes a business event. A trigger in site B starts a run. There is no reply | The event arrives late. A does not wait | Notification, loose coupling |
| C. Dispatch to a worker in another site | A worker Runtime in site B connects to the Controller of site A. Claim, renewal and result all cross sites | Renewal runs every 20 seconds against a 60-second lease. A longer cut redispatches the task, so the business action can run twice. A finished result is kept in the pod and resent, and a late stale result is fenced | A small location with no control plane, or shared special hardware. The work must be safe to repeat |
| D. One run shared by several sites | A database or a stream stretched across sites | The side without a majority stops | Not adopted |

Rules for form A:

- Each site keeps its own history. One call identifier links the two.
- Site B removes duplicates by the call identifier. One identifier starts one run.
- After a timeout, site A asks for the status under the original identifier. It does
  not send a new call. This is the existing rule that an ambiguous external write is
  looked up and never replayed.
- Cancellation is a best-effort notice. A run that site B already started finishes or
  compensates by its own definition.
- Budgets, human tasks and external writes happen in the site that owns the run, and
  are recorded there. The first version reserves no budget across sites.
- The caller names an entry point and a contract version that site B publishes. Site B
  decides which release serves it, so sites may run different releases.
- Which entry points site A may call is a list that site B approved locally.

Form C is not the default. It puts the link between sites on the path of every task,
three times: claim, renewal and result. The work runs in site B while its record exists
only in site A. It also needs every worker to use the Runtime of
[ADR 005](ADR-005-worker-runtime-modes.md), which no worker on `main` does yet.

## What `main` has and lacks

Read at `main` `8d5b7ef`.

| Subject | `main` | For several sites |
|---|---|---|
| Deployable unit | A cell carries its own control plane, database roles, streams and workers ([`cmd/control`](../../cmd/control/config.go)) | Supported. Each site deploys its own cells |
| Outbox and inbox | A transition and its outgoing message commit together. Publishing carries the message identifier and receipt removes duplicates ([`broker.go`](../../internal/transport/broker.go)) | Supported. The exchange can reuse it |
| Durable timers, `call`, `wait`, signals | Present. `call` starts a child run in the same namespace and transaction ([`children.go`](../../internal/store/children.go)) | A base for the remote call |
| Stream replicas | `cmd/control` uses three replicas | Supported. Each site needs three NATS servers |
| NATS connection | One NATS system and the default JetStream domain | Fine locally. Reaching the exchange stream needs a named domain |
| Stream and subject names | Fixed stream names. Subjects carry no site | No collision once domains and accounts are separate. With a shared account, the `WORK` stream of one site captures the work of another |
| Workload identity | The trust domain `tessora.internal` is fixed in [`workload.go`](../../internal/workload/workload.go) and has no site | Assumes one site. Until it changes, each site uses its own certificate authority |
| Site identifier | None | Missing |
| Domain Pack | The signed release names one tenant and one namespace ([`release.go`](../../sdk/go/pack/release.go)). It is loaded at startup. `cmd/control` cannot change the edition while running | One release serves every site, because the names are the same. Distribution is by deployment |
| Remote call and one-way event | None. Triggers exist only in `cmd/server` | Missing |
| Message signing | Results and the Runtime envelope are not signed | Missing for cross-site messages |
| Worker to Controller | The SDK claims and renews over HTTP. The sidecar runs in tests only | Form C waits for the Runtime to be in use |
| Retry after failure | No waiting state. A reported failure opens an incident | Retry of a remote call waits for phase 3 |
| Hash chain | Starts only after a root run passes 256 events | Cross-site audit waits for item 19 of the work list |
| Global status view | None. Each cell has its own operator routes ([`operator.go`](../../internal/transport/operator.go)) | Missing |
| Several tenants | One cell serves one tenant. Shared scheduling exists only in `cmd/server` | Several tenants across several sites waits for item 8 of the work list |

## Order of work

The capability the owner asked for first, sites that run on their own and survive a
cut, needs no new code. Cross-site work comes after the first release.

| When | What |
|---|---|
| Phase 2 | A verification only. A site's NATS is attached as a leaf with its own domain. While the link is cut, work inside the site completes, and a local work subject published in one site does not arrive in another. The [work list](../worklist.md) owns the item |
| Phase 3 | No addition. Retry, configurable leases and the hash chain for every run are prerequisites of the remote call and of cross-site audit |
| Phase 4 | The first release is for one site. The deployment guide gains a section on several independent sites: leaf and domain configuration, one certificate authority per site, and distribution of a Pack by deployment |
| After phase 4 | The proposals below |

Proposed, in order of dependency. Accepting this record did not schedule them. None of
them is on the work list, and each needs the owner's approval before work starts.

| | Item | Done when |
|---|---|---|
| M1 | Site identity: a site value per deployment, a configurable trust domain that carries the site, and the site in exported audit data | A certificate issued in site A is refused in site B |
| M2 | Cross-site exchange: the exchange stream and a permission template, the signed envelope, local enrollment of peer keys, the receiving inbox | A message that names another site as sender is refused. A message sent while the hub is unreachable takes effect once after it returns |
| M3 | Remote call and one-way event, forms A and B | A run in site A calls a workflow in site B and receives its result. With the link cut for 30 minutes during the call, each side ends with one run, and other runs in A complete meanwhile |
| M4 | Global status view and forwarding of detail queries | One view lists the runs of each site with the time the data is current to, and marks a site that cannot be reached |
| M5 | Distribution of Packs and definitions through the global NATS, with a change of edition while running | Considered with the rest of item 6 of the work list |
| M6 | Several tenants across several sites | Considered with item 8 of the work list |
| M7 | A worker pool in another site, form C | Only on a real need |

## Considered and not adopted

- **Each site as a gateway member of the super-cluster.** It makes one JetStream system
  of all sites and forms no isolation boundary.
- **A site token in local subjects.** It would need a new edition of the topology
  contract. The account boundary already isolates the sites.
- **Copying the exchange stream into each site with a source or a mirror.** NATS
  supports it and resumes after a disconnect. Its permission list is long, and the
  documentation notes that a missing reply permission stops the flow without an error.
  The sender's outbox already keeps the message durably.
- **Sending checkpoints of each site's hash chain to the hub as a witness.** Outside
  witnessing was dropped on 30 December 2026
  ([scope decisions](../../docs/architecture.md#scope-decisions-of-30-december-2026)).
  This record does not bring it back.

## Consequences

- All traffic between sites passes the super-cluster. A site that loses its leaf
  connection also loses the other sites, and traffic does not find another route.
- Two sites cannot add a direct link while both keep their hub link. NATS rejects the
  cycle. A path that avoids the hub needs a regional hub.
- The super-cluster stores cross-site messages for a time. The owner accepted this.
- Sites run different releases during a rollout. A cross-site call binds to an entry
  point and a contract version, never to a release digest.
- The control plane reads the OIDC issuer's configuration when it starts. A site that
  is cut off from the company's identity system keeps existing sessions, as far as the
  code shows, and cannot sign in new operators. Full autonomy needs an endpoint of the
  identity system inside the site.
- Two sites that share a certificate authority and have the same tenant and namespace
  accept each other's worker certificates. One authority per site avoids it today.

## Open questions

These change scope and order, not the direction.

1. Does form A cover the real cross-site needs, or does some location need form C?
2. Does "several tenants" mean business units of one company, or outside customers? The
   second may need isolation on the hub as well, with one hub account per tenant.
3. Is the company's identity system reachable from a site that is cut off?
4. Must sites reach each other while the hub is down?
5. Does the first multi-site version need the global status view?

## Not verified

- No test was run for this record. NATS behaviour is taken from documentation, and
  Tessora behaviour from reading code and documents.
- Whether the meta group of a super-cluster spans all its clusters. The official pages
  read for this record do not say so directly.
- Whether one site can attach as a leaf to two clusters of the same super-cluster.
- The exact permission list for reaching another domain's JetStream through the hub.
  It has to be confirmed entry by entry on a real configuration.
- That local JetStream keeps working while a leaf is cut off. The statement comes from
  vendor material. The phase 2 verification checks it. Checked since: `TestSiteBehindLeaf`
  in `internal/transport/site_test.go` completes a run inside a site whose link is cut,
  and shows that the site's account does not cross the leaf connection.
- Whether a definition compiled in two sites yields the same release digest. The source
  names its namespace, and the names are the same in every site.

## Sources

NATS documentation, read on 31 December 2026:
[gateways](https://docs.nats.io/running-a-nats-service/configuration/gateways),
[super-clusters](https://docs.nats.io/learn/topologies/super-clusters),
[leaf nodes](https://docs.nats.io/learn/topologies/leaf-nodes),
[leaf node configuration](https://docs.nats.io/running-a-nats-service/configuration/leafnodes),
[JetStream on leaf nodes](https://docs.nats.io/running-a-nats-service/configuration/leafnodes/jetstream_leafnodes),
[JetStream in a cluster](https://docs.nats.io/learn/topologies/jetstream-in-a-cluster),
[Raft and leaders](https://docs.nats.io/learn/clustering/raft-and-leaders),
[putting it together](https://docs.nats.io/learn/topologies/putting-it-together),
[cross-account subjects](https://docs.nats.io/reference/2.12/jetstream/cross-account-subjects),
[source and mirror streams](https://docs.nats.io/nats-concepts/jetstream/source_and_mirror),
[ADR-59](https://github.com/nats-io/nats-architecture-and-design/blob/main/adr/ADR-59.md).

Vendor material from Synadia, used for the behaviour of a leaf that is cut off, for the
limits of the topology and for what stops without a meta group majority:
[leaf nodes in disconnected environments](https://www.synadia.com/blog/nats-ddil-leaf-nodes),
[meta quorum lost](https://www.synadia.com/insights/checks/nats-meta-quorum-lost),
[disaster recovery across two clusters](https://www.synadia.com/blog/jetstream-disaster-recovery-two-kubernetes-clusters).
