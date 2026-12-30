# Delivery backlog and test traceability

Each row is one implementation ticket. Initial status for every ticket is OPEN. Dependencies are mandatory. Scope numbers refer to docs chapters. IDs refer to tests/acceptance.tsv. Before merging, append a dated evidence entry to the ticket log with the commands, observed behavior and revision.

|ID|Depends on|Scope|Deliverable and exit condition|Tests|
|---|---|---|---|---|
|K01|–|5,6|Typed graph loader, offline schema catalog, CLI validate and source diagnostics. Compile only M1 supported nodes.|T01–02|
|K02|K01|7,8|Pure transition reducer, token and visit allocation, frozen branch barrier. Stable outputs in either order.|T03–04|
|K03|K02|4,9|Migrations, transaction adapter, tenancy policies, command receipt and history. Run concurrent transitions from two schedulers.|T05–06|
|K04|K03|10,22|HTTP start, claim, renewal, history and actions. Outbox relay, durable consumers and result inbox. Rebuild missing dispatch.|T07–09|
|K05|K04|8,16,17|Go SDK, local admission, echo and length workers, Compose and failure injection. Demonstrate M1 with two distinct worker IDs.|T10–12|
|B01|K05|12–14|OIDC, organization, roles, grant broker, NewChat action session and task inbox. Reject stale revisions.|T13–16|
|B02|B01|6,12|Artifact staging and lineage, case heads, scope resolver, retention. Reproduce original and corrected evidence.|T17–18|
|B03|B02|7,14,15|Human, decision, bounded return, wait, call and map. Correlate early events and expire with virtual time.|T19–22|
|B04|B03|11,20,21|Simulated ERP, irreversible effect ledger, compensation and incident resolution. Verify provider counts after lost responses.|T23–25|
|B05|B04|16–18|Python SDK, signed manifest, agent checkpoint, shared budgets and simulated provider. Complete M2 case.|T26–29|
|R01|B05|16,19|Registry install, namespace exports, editor, layout, patch and safe import. Show incompatible changes.|T30–31|
|R02|R01|18,19,22|Design agent and NewChat cards use production authorization endpoints. No direct publish or sign by model.|T32–33|
|R03|R02|17,23–26|Kubernetes manifests, OTel, release, recovery drills and measured objectives. Issue evidence pack.|T34–38|

## M1 runnable acceptance target

Start a clean local stack via `docker compose up -d --build`. Load the signed development catalog. Publish examples/fork.yaml with its compiled lock digest. Start with input {"text":"hello"} and key lab-run-1. Run two scheduler replicas and two workers with distinct eligibility, one for each capability. Deliver the echo result twice, expire the first length lease and complete the second. The final response must contain {"length":5,"text":"hello"}. Assert one join release, two accepted task outputs, three attempts and one root completion even after restart. The terminal summary is derived from the end node bindings and exposed in history.

## Working instructions for an AI implementer

Start K01 now. Treat AGENTS.md as the local implementation guide. Read the test oracles before implementing. Produce the working code, negative tests, fixture command output and a short evidence entry. Continue in dependency order within the assigned scope. When the next item needs a real dependency, provision it locally if authorized. Never use a live ERP, model account or supplier for these tests.

## Ticket log • 2026-12-16 • M1

Implementation revisions `5a72622` (K01) and `03945c7` (K02–K05, signed development lock and additional compiler checks). The observations below use synthetic fixtures and real local processes. No production credentials, ERP calls or load measurements were involved.

|Issue|Changed interfaces|Observed acceptance results|
|---|---|---|
|K01|Offline `compiler.Compile`, signed fixture catalog, `tessora validate [--json] FILE`|T01–02 passed. Five reachable nodes and two locked providers. Node order and layout sidecar edits preserved the digest. The built CLI exited 2 for an unknown output at `done /nodes/4/bind/length`, a missing target at `both /nodes/3/edges/ok` and a missing branch at `split /nodes/0/edges`. Procurement fails explicitly at `review /nodes/0/kind`.|
|K02|Kernel Start, Success, Fail and Cancel transitions, generated visits and tokens, frozen fork visits|T03–04 passed. Both orders produced the same summary and one successor. Repeated first-branch arrivals left the barrier closed. Invalid output fenced the sibling.|
|K03|Apply `design/kernel.sql` then `migrations/002_runtime.sql` on a fresh PostgreSQL 16+ database. Use a separate login in `tessora_runtime`. Scoped pgx transactions, receipts, run snapshots and relational history|T05–06 passed. Two independent pools raced the final arrival. One released fork, one end visit and one completion persisted. Changing tenant or namespace hid the run and updated zero rows. The HTTP test also returned 404 for a foreign read, history and cancellation.|
|K04|Loopback release, start, status, history, action, claim and renew endpoints, JetStream WORK and RESULTS, outbox and inbox|T07–09 passed. A child relay exited after PubAck and before SQL marking. The replacement sent the original message ID. Changed content under one event ID produced one quarantine row. Deleting both streams and starting a fresh scheduler restored just the outstanding dispatch and preserved the echo output.|
|K05|Go worker SDK, admission, echo and length processes, two schedulers, Compose and demo|T10–12 passed. The expired attempt could neither renew nor advance. The second epoch won. A 2-core request failed with 1.5 cores free and succeeded after release. Compose observed the second echo delivery, the first length lease expiring after 60 seconds and two distinct workers.|

### Reproduce from the repository root

Use a Go 1.24-compatible toolchain, Docker Compose, OpenSSL, a local `nats-server` executable and the Python verifier dependencies. The integration script provisions a disposable PostgreSQL instance and runs the race suite with database tests enabled. The M1 script creates its own Compose project with `M1_FAILURES=1`, runs `docker compose up -d --build`, calls `/demo`, checks SQL, restarts the services twice and removes its own volumes. A plain Go test run skips external integration cases when `TESSORA_TEST_DATABASE` is absent.

```sh
go run ./cmd/tessora validate examples/fork.yaml
go vet ./...
tests/integration.sh
tests/m1.sh
uv run --no-project --with-requirements tests/requirements.txt python tests/verify.py
```

The CLI printed the following result.

```text
valid M1 workflow (5 reachable nodes, 2 capabilities)
digest 1ff0b042d98428fccf3ac403071822747c4566fb84c2ff87405ed9d97228ddeb
lockDigest a6d2c7a2c9f5141d69883ee8b4bdb3b37f778f86d72f04ca2e6030529cc0fe47
```

Go vet, the race suite, the Compose script and the Python verifier passed. Execution `XT4ERCF3D4D6XZVIX6EYEQMBV2` returned `{"length":5,"text":"hello"}` before and after both restarts. PostgreSQL retained two outputs, three attempts, zero unfinished attempts and two succeeded tasks. Sequence 12 was JOIN_RELEASED `SVS66CXR5CRUSV34DYLURACGMQ` and sequence 13 was RUN_COMPLETED `UOF6CUVUSGI7JDSUBIBVKKCPBL` on all three reads.

### Boundaries and next issue

This lab uses fixed pure providers, a nonempty text input, one loopback development namespace, a disposable signing key and one worker identity per pool. The kernel snapshot is specific to the acyclic M1 profile. Transport recovery runs at scheduler startup. External effects, production identity, broad schema conversion, operational recovery drills and production performance remain unverified. The next unblocked issue is **B01** for identity, grants and human task access. Procurement and agent execution remain M2 work.

## Ticket log • 2026-12-16 • B01

Implementation revision `e9c7e84`. Added PostgreSQL migrations 003 and 004, OIDC code exchange with PKCE, directory-backed Casbin roles, the human inbox and versioned claim and decision APIs, NewChat action sessions, worker grants and vendor-scoped proxy handles. See [B01 access and deployment](b01-access.md) for configuration, migrations and request details.

|Test|Observed result with synthetic actors and real PostgreSQL 16|
|---|---|
|T13 • PASS|Bob received 403 for his own managerial claim and decision. Supplying an actor in either request returned 422. No decision or successful decision audit row was recorded.|
|T14 • PASS|May claimed the group task at revision 1. Peter lost inbox visibility and received 403 on completion. May's old revision returned 409. Her current decision succeeded exactly once. A separate two-connection race produced one claimant.|
|T15 • PASS|David approved for John during the delegation interval. The decision retained both principals, delegation and mandate. A second submission at the exclusive expiry boundary returned 403 and the earlier decision remained intact.|
|T16 • PASS|Vendor A received 404 for B's bid, artifact handle request and handle redemption. All three denials were audited. The owner could access its own projection. An expired handle was denied.|

Reproduce from the repository root with Docker, Go, OpenSSL and a local `nats-server`.

```sh
tests/integration.sh -v -run '^TestT1[3-6]$'
tests/integration.sh -v
go vet ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python tests/verify.py
tests/m1.sh
```

The full race suite, vet and offline verifier passed, including 16 OpenAPI operation shapes. A TLS loopback issuer exercised valid login, rejected state, nonce, issuer, subject, audience, expiry and signature cases, callback replay and CSRF. Additional tests verified assignment refresh after manager loss, grant revocation, action expiry, policy changes and idempotent decision replay. The first T14 run exposed a receipt miss incorrectly returned as 404. The corrected implementation passed the focused and full suites.

The M1 Compose regression passed with JetStream delivery 2 and one expired lease. Execution `BN56VWKNXIWAHIL76OZFDVBWZB` kept completion event `FW4DN4375CAPB6ZSKAEEZAC2KM` and output `{"length":5,"text":"hello"}` across both restarts.

**Boundaries and next issue.** No live enterprise issuer or directory was contacted. The test directory, reviewed visits and vendor projections were synthetic. Human routes require explicit OIDC configuration. The trusted task creation interface is ready for B03 graph integration. Proxy grants currently resolve authorized projections. Object bytes, document heads, staging and lineage are the next unblocked work in **B02**.

## Ticket log • 2026-12-16 • B02

Implementation revision `dd8522c`. Migration 005 adds staged objects, case heads, immutable document versions, lineage, decision invalidations, retention roots, tombstones and evidence incidents. The [B02 access guide](b02-evidence.md) documents the requester upload and download APIs, scope resolution and deployment choices.

|Test|Observed result|
|---|---|
|T17 • PASS|After a correction, the owner read the original bytes through the input reference and corrected bytes through the current request. One lineage edge and one invalidated decision were recorded. The previous decision remained immutable. Submitting against the stale task returned 409, using its card on the replacement returned 403 and redeeming the old reviewer handle returned 404.|
|T18 • PASS|A separate uploader was killed after the HTTP upload completed and before verification. SeaweedFS contained the object before the sweep. The early sweep retained it. After advancing the injected clock past 24 hours the object was absent and one tombstone remained. The active held case still returned the exact bytes. A handle expired after 60 seconds and returned 404.|

Reproduce with Docker, Go, OpenSSL and a local nats-server from the repository root.

```sh
tests/integration.sh -v -run '^TestT1[78]$'
tests/integration.sh -v
go vet ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python tests/verify.py
tests/m1.sh
```

The full race suite passed with PostgreSQL 16, JetStream and SeaweedFS 3.96. Fixtures used synthetic sessions and virtual elapsed time. A concurrent correction race produced one 201, one 409 and one lineage edge. Integrity tests rejected wrong lengths, hashes and versions. Missing bytes blocked approval and recorded MISSING_EVIDENCE. An investigation root retained both versions of a closed case past the test retention deadline. Removing it allowed both objects to be collected while preserving the document rows. Vet and the offline verifier passed with 24 API shapes. The Compose regression retained execution `D3IWQUHNHOFD7SJBBU3OOIZ67R` and completion `QYNUIA2366H6LUHDLFQM6JVXOU` across two restarts. The final evidence incident and replay checks ran in the integration suite after that Compose run.

**Boundaries and next issue.** The requester profile accepts UTF-8 plain text up to 1 MiB and one request head per case. Object versions are opaque server-generated S3 keys. Closed-case deletion needs an explicit retention deadline. No production provider, finance retention policy or arbitrary worker-produced artifacts were exercised. **B03** is next for human and decision nodes, bounded returns, waits, calls and maps.

## Ticket log • 2026-12-16 • B03

Implementation revision `2194ee2`. Migration 006 adds scoped timers, signals, child links and escalation state. The [workflow guide](b03-workflow.md) covers the extended compiler, human decisions, signed POST /signals, Store.Tick, notification stream and fixture child definitions.

|Test|Observed result|
|---|---|
|T19 • PASS|The pinned award table and route produced none, head, head and executive at 49999, 50000, 999999 and 1000000 TWD. USD blocked the run. Gap, overlap, noncanonical and overflowing values failed closed. COLLECT returned finance and legal in declaration order.|
|T20 • PASS|A signed early shipment was consumed once. Two replays produced no extra task. Wrong tenant and revision stayed unmatched, unsigned requests returned 403 and changed event content returned 409. A separate live subscription advanced on arrival. An aged unmatched fact queued one alert.|
|T21 • PASS|Two tasks generated two reminders at 24 elapsed hours, verified in JetStream. At 48 hours approval raced escalation with a single winning transition. On the separate reassignment the previous owner received 403 and the qualified successor completed the run.|
|T22 • PASS|Empty input completed with an empty list. Child indices 2, 0 and 1 completed with duplicate delivery of each result. Three isolated outputs yielded A, B, C in original order.|

Reproduce from the repository root with Docker Compose, Go, OpenSSL, local nats-server and cached verifier dependencies.

```sh
TESSORA_DOMAIN_PACK=procurement go run ./cmd/tessora validate examples/shipment.yaml
tests/integration.sh -v -run '^TestT(19|2[012])$'
tests/integration.sh -v
go vet ./...
go test -race ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python tests/verify.py
tests/m1.sh
```

The CLI reported five reachable B03 nodes. The full race suite passed with PostgreSQL 16, JetStream and SeaweedFS. It also verified two distinct returns followed by LOOP_LIMIT, a successful child call, fenced overdue results, a wait timeout and cancellation. Vet and the offline verifier passed with 25 API shapes. Compose preserved execution W6QV2LOYZQVWA2ASHYP7EXVTNQ and completion 7JK24NRNPORXUP2EGADD7LEVPC through two restarts. The Compose run preceded the final workflow hardening and CLI label fix. The integration suite covered the final runtime, followed by another vet and Go race run for the CLI change.

**Boundaries and next issue.** Tests used synthetic identities and virtual elapsed time. The extended profile is sequential with manager and procurement reviews, pinned pure children and all-of maps of up to 16 items. Mixed parallel forks, threshold maps, production calendars and full procurement remain outside the tested profile. **B04** is next for simulated ERP effects, compensation and incident resolution.

## Ticket log • 2026-12-17 • B04

Implementation revision `6940370`. Migration 007 links native service tasks to the scoped effect ledger, purchase snapshots, append-only events and operator incidents. The [fixture recovery guide](b04-effects.md) covers GET and POST on the case procurement resource, the scheduler's ProcessEffect adapter and the independent filesystem ERP.

|Test|Observed result|
|---|---|
|T23 • PASS|The fixture recorded payment and dropped the response. Two separate adapter processes and replay of the same authenticated command left UNKNOWN_OUTCOME with one payment command. A replacement, a fresh payment and self-reconciliation were blocked. Independent lookup confirmed the original receipt, closed the incident and settled the case. The provider contained exactly one payment.|
|T24 • PASS|The buyer switched from A to C after executive approval. The digest changed. B failed compliance. The stale signature and premature PO request returned 409 with zero effects. Renewed approval allowed one confirmed order.|
|T25 • PASS|Withdrawal after a confirmed PO encountered a refused cancellation. One operator incident remained open and the hold remained HELD. Buyer resolution was forbidden. Authorized resolution of the refusal allowed the same cancellation key to proceed. The confirmed cancellation and separate release left CANCELLED with budget RELEASED.|

Run from the repository root with Docker Compose, Go, OpenSSL, nats-server and cached Python verifier dependencies.

```sh
tests/integration.sh -v -run '^Test(T2[345]|ProviderCommitCrash|ConcurrentAdapters|RevokeBeforeSubmit|WithdrawalBeforeSubmit)$'
tests/integration.sh -v
go vet ./...
go test -race ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python tests/verify.py
tests/m1.sh
```

The full integration race suite passed on PostgreSQL 16, SeaweedFS and JetStream. It also exercised concurrent adapters, withdrawal and mandate revocation before submission, and process exit 75 after provider commit but before SQL confirmation. The recovered PO needed lookup and retained one provider record. Vet, Go race tests and the offline verifier passed with 27 API shapes. The M1 Compose regression retained execution D2AEYEISLPEI5M7TXXHVIFZNVD and completion OSZFODTX7B4XLJM6TWN4NMAMPC across two restarts. Compose ran with the ERP disabled before the final fixture invoice and process-exit tests.

**Boundaries and next issue.** Synthetic sessions, temporary provider directories and the fixed three-server offers were used. No live financial endpoint was contacted. This slice covers a direct manager review, one full shipment, one simulated invoice and one installment with a case-local hold. It does not verify partial performance, shared spending limits or the complete procurement graph. **B05** is next for the Python SDK, signed manifest, agent checkpoints, shared budgets, simulated provider and M2 case.

## Ticket log • 2026-12-17 • B05

Implementation `916a6de` adds migration 008, signed review and comparison manifests, namespace agent claim and complete APIs, a Python SDK and simulator, JetStream dispatch, durable turn checkpoints and shared namespace and case budgets. Case reads expose review status. Procurement reads and the inspect action bind the buyer's assessment to the sealed bid digest. See [fixture setup and recovery](b05-agents.md).

|Test|Observed with synthetic case data|
|---|---|
|T26|Reserved 4,000 and 5,000 of 10,000 tokens. Denied 3,000. Settling the second twice at 3,200 left 2,800 available and one charge. Changed settlement rejected.|
|T27|Killed the Python process after child intent commit. A second worker reused the turn, child and provider call IDs. One usage record, report and human task remained.|
|T28|Forbidden payment and foreign export instructions returned ACCESS_DENIED before child creation. No effect or human task appeared. The private marker was absent from the worker projection.|
|T29|Missing warranty led to correction and a three-year warranty in v2. John reviewed intake. May assessed the sealed bids and recommended A after comparison. A stale digest and premature recommendation were rejected. Alex awarded one TWD 2,850,000 PO to A. After shipment, Bob and IT acceptance, invoice matching and Carol's approval, a lost payment reply required lookup. Reconciliation found one payment and one receipt. Approval history linked to the comparison turn.|

Reproduce from the root with Docker available.

```sh
python3 -B -m unittest discover -s sdk/python
tests/integration.sh -v -run '^TestT2[6789]$'
tests/integration.sh -v
go vet ./...
go test -race ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python tests/verify.py
tests/m1.sh
```

Both Python tests, vet, Go race tests and the full integration suite passed with PostgreSQL 16, SeaweedFS and JetStream. Concurrent roots admitted only one of two 6,000-token reservations with 10,000 left. An expired model lease retained both holds and rejected late completion. The offline verifier passed with 29 API shapes. M1 retained execution HYROAJ2NTOF4T5TWPVNIIGGXWJ and one completion QLHYBLUY7FPNKLGUFQP6RF4J7I across two restarts.

**Boundaries and next issue.** M2 ran through the native fixture case services and compiled intake review. General procurement YAML execution, live suppliers, production signing and model providers remain outside this demonstration. Report objects are outside the general artifact sweep. **R01** is next for registry installation, namespace exports, editor layout, patches and safe import with compatibility checks (T30–31).

## Ticket log • 2026-12-17 • R01

Implementation `31d8f45` adds migration 009 with forced row security, signed bundle installation, lifecycle and export checks, registry comparison, authorized capability search, disabled drafts and an embedded editor. [Studio guide and patch example](r01-studio.md). The server uses B01 sessions, the compiler round-trips native candidates and PostgreSQL compares revisions. BuildKit uses a temporary memory mount for intermediate Go files after the Docker disk filled during compilation.

|Test|Observed with isolated fixture identities and local services|
|---|---|
|T30|n8n Code and BPMN complex gateway and extension inputs produced blocking reports and disabled drafts. Reopening preserved the source digest and sanitized fragments. The n8n edge and coordinates survived. Credential and script markers were absent from responses and receipts. No release, run, task, effect or outbox entry appeared.|
|T31|A layout edit advanced revision 1 to 2 without changing the digest. Reusing base 1 returned 409. Preview of insertBefore left revision 2 intact and applying it produced the preview digest. A dangling removal returned 422 with no partial change. After revocation, reinstall returned 403, new starts and queued claims were denied, no attempt appeared and the release was listed as affected.|

Reproduce from the repository root. Set TESSORA_TEST_CHROME to a local Chrome binary to include the optional UI check.

```sh
tests/integration.sh -v -run '^Test(T30|T31|Studio.*)$'
go vet ./...
go test -race ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python tests/verify.py
TESSORA_TEST_CHROME='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' tests/integration.sh -v
tests/m1.sh
```

Vet, Go race tests, the offline verifier (38 operation shapes) and the full integration suite passed with PostgreSQL 16, SeaweedFS, JetStream and local subprocesses. Headless Chrome loaded two installed capabilities, rendered five nodes, moved a node by keyboard, previewed and persisted revision 2 through the fixture handler. The comparison test flagged changed outputs, effect and permissions. A missing export was denied. With a matching public import, retirement allowed a locked claim and denied a new start. Owner revocation denied the remaining claim. A revoked Python bundle also denied a queued model lease.

On the final revision, M1 kept execution `42W75NAMXNYT7WA6JQR2MOUNQT` and completion `B3JRNNZO3PBVYJEXD3A3PIK45S` through two restarts with one join, three claims, one expiry and two successes. Docker had removed a required image during an earlier startup. Temporary stopped containers retained both fixture images for this run and were removed afterwards.

**Boundaries and next issue.** Only the two development bundles are trusted. Public exports share the text package binding within one tenant and run locally. Imports retain structural evidence and fingerprints, discard opaque values and stay disabled pending equivalence review. The browser check used a synthetic session. The explorer shows redacted visits and attempts. Full latency, cost and lineage overlays, third-party deployment and production promotion remain unverified. **R02** is next for the design agent and NewChat cards using production authorization endpoints (T32–33).

## Ticket log • 2026-12-17 • R02

Implementation `4ae4403` adds [Studio proposals, simulations and NewChat v1 cards](r02-assistant.md). The namespace design and simulation endpoints use the Studio session, installed manifest locks and existing PostgreSQL inbox. The card, action session, claim and decision routes reuse the human-task authorization and receipt path. No new migration.

|Test|Observed with synthetic sessions and fixture data|
|---|---|
|T32|Removal, secret access, publication, signing and a mixed instruction returned 403. A structurally valid bypass patch was denied, the draft stayed at revision 1 and the designer could not publish or dispatch. A scripted simulated approval left zero decisions, grants, releases, runs, outbox rows or effects. In a separate purchase fixture, removing award evidence after preparation led to an incident, NOT_SENT and zero ERP orders.|
|T33|Two submissions with the same session, key and body returned byte-identical 200 receipts and one approval. Changing the comment or action returned 409. The expired retry, missing action session and another principal's attempt were denied. The buyer flow required a fresh decision session after claim and rejected an actor override.|

Reproduce from the repository root with a local Chrome executable for the UI gate.

```sh
tests/integration.sh -v -run '^Test(T32|T33|Design.*|NewChat.*|CardPolicyRevisionAndReplay)$'
node --check internal/transport/studio/studio.js
go vet ./...
go test -race ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python tests/verify.py
TESSORA_TEST_CHROME='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' tests/integration.sh -v
tests/m1.sh
```

Vet, race tests, the offline verifier (44 API operations) and the full integration suite passed on local PostgreSQL 16, SeaweedFS and JetStream. Chrome observed the staged simulation at revision 2 and six nodes after separate preview and apply at revision 3. A duplicate legal review request returned the pinned supplementary rule and zero operations. Repeated simulations with fixed inputs produced matching timelines.

The direct M1 script exited 0. Execution `QGR6RNE52L4EZM76P4B6WOGRPC` retained completion `RKV34CKNDXDIXMLOX2S7MBC2P7` through two restarts with one join, two accepted outputs, one expired attempt and handled result redelivery.

**Boundaries and next issue.** The deterministic local planner supports one installed text insertion or the software licensing rule check. It has no live provider, credential resolver, autonomous repair loop or publication tool. Drafts containing human or decision nodes permit only layout changes and pure insertions in place. Simulated waits use supplied mock actions. The HTTP card adapter was verified with synthetic sessions, without sending external NewChat messages. **R03** is next for Kubernetes, telemetry, release checks, recovery drills and measured objectives (T34–38).

## 2026-12-17 • R03 • Local acceptance passed, cluster qualification pending

Implementation `bd0217a`, paired load harness `f98b7ba`. The [operations guide](r03-operations.md) covers deployment, promotion, rollback and recovery. The [measurement pack](r03-evidence.json) records builds, setup, fixtures, faults, linked events and uncensored minute samples, including two unsuccessful measurements. All workloads were synthetic. Timings are wall-clock observations on local hardware except the explicitly simulated wait.

Migrations 010–011 add scoped release retirement, recovery fences and durable trace context. Store.Retire gates new starts. Store.Fence, Quarantine, VerifyArtifacts and VerifyLedger support isolated reconciliation without replay. The dispatcher schedules eligible namespaces by weighted deficit round robin. HTTP, outbox and JetStream carry W3C context through bounded OTel export. The staging control image separates API, scheduler, dispatcher and migration roles. Workers drain on termination and have no database identity.

|Check|Observed result|
|---|---|
|T34 • PASS|Stopped the collector during M1. Scheduler delivered 8 spans and counted 60 dropped with depth 0 of 256. Execution `2IGK4D3IZ3A5HRSVF6EZ5JMCMZ` retained all 13 events through two restarts, one expired attempt, result redelivery, two successful outputs, one join and completion `3QPDZ7R7XJ76J6Q3IN2EVLXPXI`.|
|T35 • PASS with paired dispatchers|100 concurrent runs over 1,800.013 seconds completed 136,909 tasks in-window, 76.06/s. The slowest minute completed 4,095. Ready-to-dispatch p50/p95/p99 were 1.242/1.423/3.082 s. Unpublished backlog ranged from 91 to 100 at minute boundaries. All 137,009 tasks including drain succeeded once with zero duplicate deliveries, duplicate acceptances, failures or pending publications. No intentional quota waits.|
|T36 • PASS|Fenced both writers around a logical restore predating the payment. Measured backup age 132 ms and authenticated read RTO 965 ms. The old session, lease renewal and dispatch failed. The retained object matched. Independent lookup resolved incident `YXVJAMT75B7ETOAU56COYWC4UY` with one original provider payment. A provider-only order failed inventory verification. The fence remained in force.|
|T37 • PASS|Rejected a fresh start on retired v1. A fresh engine process resumed run `TOSWZ3Y76ZVXEUCAOTG6YTLIWV` at simulated day 30 of a 45-day wait. It completed under its original digest despite v2 having a different outcome.|
|T38 • PASS|Bulk, interactive and small queues received 80/40/20 of 140 turns, with maximum gaps of 4/6/7. Mean queue ages were 1.480/0.926/0.808 s and maxima were 1.960/1.490/1.409 s. Bulk borrowed the next seven unused turns. The single outstanding message cap held.|

The baseline at `5dbfed7` reached 55.32/s with 2.613 s p95. The single independent dispatcher at `bd0217a` reached 71.30/s with 2.022 s p95. **Both missed** the two-second objective. The passing run used two independent Go dispatch loops with separate pools and connections in one test process, matching the staging replica count. It used PostgreSQL 16.16 with fsync and synchronous commit enabled, JetStream 2.14.1, two SDK workers and loopback HTTP on an Apple M4 Pro. This measures the pure task path. It excludes a live collector, distributed network latency and Kubernetes startup. The earlier runs experienced concurrent build or storage pressure. These runs do not isolate a single cause of the latency difference.

### Reproduction

```sh
go vet ./...
go test -race ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python tests/verify.py
uv run --offline --no-project --with-requirements tests/requirements.txt python tests/kubernetes.py
TESSORA_TEST_CHROME='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' tests/integration.sh -v
TESSORA_T34=1 tests/m1.sh
tests/load.sh smoke
tests/load.sh full
```

These checks passed locally. The integration run included T13–16, a real R02 database upgraded twice with the old publication preserved, mTLS identity checks, SeaweedFS, JetStream, process restarts and Chrome. Process helpers execute under their parent tests. T35 uses the separate timed command. The local control image built successfully. Offline rendering verified 27 resources and seven service accounts.

**Remaining work.** R03 is the last listed issue. No subsequent backlog issue is unblocked. Before promotion, validate the manifests and canary in an authorized multi-zone cluster with provisioned credentials, replicated PostgreSQL and three persistent JetStream replicas. Exercise failover, rotation, end-to-end telemetry and paging, scaling, object-store recovery and a separately reviewed write cutover. The local drill retained the original object store and fixture ledger. It did not authorize production bindings or provide independent release sign-off.

## 2026-12-17 • R03 • Kubernetes staging partially verified

**Implementation c2d2f3e.** Staging clients use role-specific NATS reply subjects. The API permits the canary certificate on GET /worker-ready. The canary probes before its first write and retries transient reads within 45 seconds. See [the disposable drill and reproduction commands](r03-operations.md#disposable-single-node-kubernetes-drill) for image builds, prerequisites and teardown.

**OrbStack v1.36.5+orb1, one node.** With control image 1b31b12a6193 and worker 66d5b7820867, PostgreSQL 16 streamed to the standby, three persistent JetStream pods started, streams and consumers were provisioned and migrate-r03 completed. All eight application pods became Ready. The first canary received connection refused on the release POST. No execution history was recorded. This attempt preceded the readiness probe fix. A subsequent deployment stalled with pods Pending under DiskPressure=True. Cleanup left neither test namespace nor any PV. The final runner refused to create resources under that condition. The revised canary, broker and scheduler pod replacement, service cutover and four-run assertions remain unverified in Kubernetes.

**Measured separately with synthetic markers.** On three local nats-server 2.14.1 processes, killing js-2 yielded WORK leader js-1 in 5.024 s. The durable consumer received 9ebe4e3a2d5894f25ff9. After acknowledgement and restart, both followers were current with zero pending stream messages. PostgreSQL 16 Alpine replayed through 0/3005568 in a separate standby container. Primary stop, promotion and checking and updating unpublished row dde8b29554720de147c5 took 0.372 s. These single observations exclude application and Kubernetes recovery.

**Checks and next work.** Go vet and race suite, tests/verify.py, tests/kubernetes.py (27 resources, seven identities), Ruff checks and full Chrome-enabled tests/integration.sh -v passed, including T13–16, T36–38, TestStagingIdentity, TestUpgrade and TestStudioBrowser. Rebuild and rerun the Kubernetes drill after disk pressure clears. R03 remains open for cluster qualification including the multi-zone and release checks above. No production cutover or new backlog issue is authorized by this evidence.

## 2026-12-17 • R03 • Single-node Kubernetes failover passed

Reran the [disposable drill](r03-operations.md#disposable-single-node-kubernetes-drill) at 8553a39 on OrbStack v1.36.5+orb1 after clearing 1.332 GB of unused Docker build cache. DiskPressure cleared at 15:12:37 UTC. Image SHA-256 prefixes were control 8651a466ebdf, worker 636d6c897eb4, PostgreSQL 24fe5bafb6d4 and NATS 5b7f87c86557. No interface changes.

Migration and all deployments became ready. With both workers paused, deleting WORK leader js-0 yielded js-2 with both published messages in 5.065 s. Both followers became current. One scheduler pod was replaced and the workers resumed. With dispatchers stopped and two unpublished rows, the standby replayed through 0/30E1CB8. Stopping the primary, verifying pod removal, promoting the standby and patching the Service took 1.969 s. These intervals exclude subsequent workflow completion.

| Synthetic fork | Execution | RUN_COMPLETED event |
|---|---|---|
| Baseline | QNBSMPXHX2ZWS2JNIE5AO4FGIW | UQX5LJCY5BCJWE33RSQJL23Y24 |
| Broker and scheduler | CGK24OMKVYZZNVS5MISYOPP27F | 5FGL726LY6MFSWWDAHC3RFFSJS |
| PostgreSQL | FVN5KBLSR6TJ3RD5J6R6PKBZ7C | DIGXF36LSL5A5YWTMUSFODV3KX |
| After cutover | GUMDHZ7OIRHRKKMTHGSA7LJBBW | 7DGCJFCM2IH3Y3ZCY7OKPCVXY6 |

All four returned the expected output. Each history contained two distinct successful tasks, one join and one completion. The promoted database held eight outputs and zero unpublished rows. The runner exited zero. A separate cluster check confirmed both namespaces and all PVs were gone and DiskPressure remained false. Next R03 gate is a multi-zone staging exercise with independent failure domains. This single-node controlled switchover does not establish partition fencing or production readiness.

## 2026-12-17 • R03 • Three-node zone simulation passed

[Reproduction and fault model](r03-operations.md#three-node-zone-simulation) at 57966da. The new tests/staging/zones.py runner uses three privileged Docker nodes on one OrbStack host with K3s v1.33.6+k3s1. It preserves the control plane's zone-spread rules and verifies placement before injecting failure. The original single-node runner retains its defaults. No runtime API changed.

Two fresh clusters completed the four synthetic fork cases each. The first observed a 5.070 s WORK election and 0.719 s controlled primary cutover. The second added endpoint and surviving quorum assertions. On that run, deleting js-0 with both tasks published elected js-1 in 1.103 s with both messages present. After R3 recovery, one scheduler was replaced and both workers resumed. With two unpublished commands and replay through 0/307A140, killing node A stopped the old PostgreSQL primary, one broker, API and scheduler replica. The runner verified process exit, explicitly removed the failed node, promoted B and patched the Service in 0.589 s including the fault. This excludes endpoint convergence and subsequent work. The full four-case sequence including verification took 85.842 s.

| Case | Execution | Completion event |
|---|---|---|
| Baseline | 6UAD67GXSPN6N6YOQXMOZHQHJP | JA3W52IGTTLZMIBJHS6EL5HMZE |
| Leader replacement | DEIK7GCE62OC45GDXQ5TUQP4NL | CYR4B3A3J6ZFU4OO4C7KD4IS7C |
| Node A loss | 6HI6IEGOBOTJJ7KVJAZBUY3564 | U2KAVXJ4UPGKLN5Q4W7FFU4JNZ |
| Surviving pair | MJRCMAAILKC33LVI6CNXI6I33T | 2444DPZXYTOOKOSV2ODUA5LBJK |

All four histories had one completion, one join and two distinct successful tasks each, with eight total outputs and zero unpublished rows. Ready endpoints converged to B for API and PostgreSQL and B/C for NATS. WORK and RESULTS each retained a leader and a current follower on js-0/js-1. WORK was empty. Both cluster teardowns completed. Go vet, race suite, offline contract and manifest verifiers, Ruff and Chrome-enabled tests/integration.sh -v passed including T13–16, T36–38, staging identity and upgrade.

Image IDs (SHA-256) from the second run follow.

```
nats:2.11-alpine sha256:5b7f87c86557a749c3b414af53a0a5ac4f3a8a3bd94a4c5395f28071fad8289a
tessora-staging-control:drill sha256:8651a466ebdff31ec49285f1905edc206f506ec87fdab514aa6c46d76b467503
tessora-staging-worker:drill sha256:636d6c897eb4311e208a30088bc965a0e5de3a2276710ebb37f4a9da9f53a6e5
postgres:16-alpine sha256:24fe5bafb6d4221d3e1f3cbce9e5f8059c401219a5b02eb2ac84307a1b2be967
```

**Open R03 gate.** Both available persistent Kubernetes clusters had one node apiece. The remote node also reported DiskPressure and a NoSchedule taint. No remote mutation was needed. Independent infrastructure failure, partition fencing, redundancy restoration and release review remain unverified. Next run requires an authorized cluster with separately hosted broker replicas and verified fencing.

## 2026-12-18 • R03 • Controlled two-host failover passed

Implementation e2dc0d6 adds [a two-host test and runbook](r03-operations.md#two-physical-hosts-with-separate-kubernetes-clusters). Runtime APIs are unchanged. OrbStack arm64 and friday amd64 ran separate Kubernetes clusters. The remote node cleared DiskPressure at 2026-12-17 16:23:11 UTC after cache cleanup. No eviction thresholds or scheduling rules changed. The initial empty broker route list failed JetStream bootstrap. A second setup stalled at standby initialization. The passing run used a broker bootstrap route, direct SSH forwarding to the pods and pg_basebackup with WAL fetch.

**Measured result.** The remote primary streamed WAL to OrbStack. WORK leader js-1 and RESULTS leader js-0 both had current local and remote followers. With two messages published and two additional commands unpublished, the standby replayed through 0/30DC500. The runner stopped primary-0 and west-0 on friday, verified their absence on a healthy node and closed the tunnels. From the start of fencing through promotion and the local Service patch took 5.226 s. That interval excludes workload resumption. Both streams retained their original leaders and current local followers. The expected two messages survived in WORK. A separate query on the promoted database returned false for pg_is_in_recovery(), eight outputs and zero unpublished rows.

| Synthetic workflow | Execution | Completion event |
|---|---|---|
| Remote primary baseline | CFFRTW47ZCLVVBFPK6M4ZOQBQL | SVHHCDSNRNRDFWN77WCBKTXDSI |
| Published before cutover | RJKQERGIJ7HYR72WXJ57KDJWLX | BH2AKAUQT4EC566USSJ6E2TX2A |
| Unpublished before cutover | 2WG5BFEZSKLDDZNQLKOWHAMEPE | XJLGZC2R5R3TC5SELHMMIEKU72 |
| Local primary after cutover | JPAKFSFFM4JFBNSFXBUO7DEFDM | U6VRZW6Z4LP7FTOEGCE4OQX3U4 |

Each history showed exactly one completion, one join and two distinct successful tasks. The control, worker, local PostgreSQL and NATS images match the preceding three-node run. The remote image digests were postgres@sha256:32d89e53fae4fdd5b1dfc4d5b3bab30ddc63bc11828467ac89f80e4fcb9ae585 and nats@sha256:e4bf19f15fd3218814a4e3c9e0064e1334bd8aa20d5984b9f1a0afd084f8cc00. Both clusters removed the test namespaces and volumes.

**Regression and limits.** Go vet, race tests, both offline verifiers, Ruff and the Chrome-enabled integration suite passed, including upgrade, staging identity and T36–38. The original single-node drill also passed all four forks after the shared harness changes. This cross-host drill verifies controlled loss of friday's staging services after known WAL replay. The host stayed powered on. OrbStack held the application tier and two of three voters. Next R03 gate remains independent three-domain placement, infrastructure fencing and redundancy restoration under failure. No production release sign-off.

## 2026-12-18 • R03 • Abrupt VM loss and reverse database failover passed

[Reproduce the guest drill](r03-operations.md#abrupt-guest-loss-and-reverse-failover) at ca97f5f. New tests/staging/power.py and guest image reuse the staging relay and workflow assertions. Runtime APIs are unchanged. The first round trip required a manual loopback listener restart after base backup. The following measurements come from a fresh unattended rerun. It exercised bounded listener recovery once and required no operator intervention.

**Measured fault and recovery.** Guest 4e414e83f673 on friday hosted the PostgreSQL primary and WORK leader west-0. With two published messages, two further commands unpublished and OrbStack replay through 0/30749C8, SIGKILL stopped QEMU with exit 137 and PID 0. Fencing, promotion and the Service patch took 3.950 s. WORK elected js-0 with both messages intact. RESULTS continued on js-1. The first four forks completed on the original and promoted databases.

**Measured return.** Guest 28b601ffce50 recovered west-0 from its original disk and seeded a new PostgreSQL disk from OrbStack. After streaming resumed, all three brokers were current. A fifth workflow left two unpublished rows. The runner quiesced writers and required replay through 0/500FAE8 before stopping the OrbStack writer. Stopping it, promoting the guest and patching routing took 4.073 s. Both timings exclude client recovery and application restart. The fifth fork finished and a fresh sixth fork succeeded. The returned database held twelve outputs and zero pending publications. Every execution had two distinct successful tasks, one join and one completion. Both streams had two current followers and WORK was empty.

| Synthetic case | Execution | Completion event |
|---|---|---|
| Baseline | J4SSFSYQIKFXKY2B2MYEY6IF3N | GRIGL4UUQ2XCDIGBKZLLUIDUFN |
| Published before failure | VIUU34CNBU4DVCXD66SAQJBPGH | ZJZB7O7P5IIIC6JTRS23YD625N |
| Unpublished before failure | AANXSKNPSGM5OGRKXEAXGV4UDO | IJQ7XDZ4VXQHES6RF6JAVVF23G |
| OrbStack primary | 2AEFQGDN6OKDYOE3OIWTHQIZKE | K7R4BQ6P6VWPFYZXZ7KGXRYWVJ |
| Unpublished before return | EDXWC3ISRDOPK3UNFXP5STSPVZ | 77UC2NC2XVNBVAGXAODDC5ZANX |
| Replacement guest primary | WUDRR2LXUBY7POG5R76Y3GPGSI | PT67CHU66GAZYEIW7LZVGNBZO2 |

**Checks and limits.** Guest image sha256:2727e3cc62f660ed852bebb2692ac896a4da2bdee88f5d7afa3e8a094f4c431c. OrbStack images match the preceding two-host drill. Go vet, race tests, offline contract and manifest verifiers, Chrome-enabled integration, shell syntax and Ruff passed. Both physical machines remained online. The failure was abrupt, the return was controlled and broker leadership stayed on OrbStack after rejoining. Independent failure domains, loss of the majority host, partition fencing and release review remain open.

## 2026-12-18 • R03 • Partition fencing and majority VM loss passed

**Reproduction.** Commit 5728bcf adds a two-guest drill, a Go mTLS acknowledgement probe and staging-only tunnel and replica checks. No production interface changed. Follow [Data-plane partition and majority guest loss](r03-operations.md#data-plane-partition-and-majority-guest-loss), then run `uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/partition.py`. The final run used friday guest container 949a9862b299, minority image 745d86052c7b and OrbStack majority image ae3fbbb6beea.

**Measured partition.** After replay through 0/3065AA8 the drill cut the PostgreSQL and NATS route forwards. The WAL receiver disappeared. Through the management connection the drill disabled tessora database admission, verified zero sessions and observed a refused connection. The standby remained read-only. No promotion occurred. The reachable west-0 reported no responders while js-0 acknowledged CHECK sequence 2. After reconnection the streaming check took 5.435 s. The standby replayed through 0/306F938 and all three streams had current replicas before admission reopened. The next probe via west-0 acknowledged sequence 3.

**Measured majority loss.** Two commands were published with workers stopped. SIGKILL of the OrbStack guest hosting js-0 and js-1 produced exit 137 and a NotReady pod. The connected west-0 returned no responders. Both tasks stayed queued. Restarting from the same disk restored readiness, all replicas and both WORK messages. Sequence 4 was acknowledged. CHECK finished with four records, WORK with zero. Four synthetic forks produced eight outputs, zero unpublished rows and one completion, one join and two distinct successful tasks per execution.

| Synthetic case | Execution | Completion event |
|---|---|---|
| Baseline | QYHTAYMAWBQJUA6EXO7FTKVEHT | QNTHBVFOC7HN26BSGOGTY33X43 |
| Partition healed | HZIFNOUYZTJMIJQHD2OFLYQRCI | PWKBBUNLDXIZFL6OSU36IYUBQP |
| Queued across crash | 6GEI63S2A7HSGQJICGKAQ2JBD7 | YE3UBMJ5QM6LZEDM6MZPNHRUR6 |
| Fresh after recovery | Y4ATACQB3PTYS3KDX7MNI2LVBE | 6YXAL6ZZZAXUR3X6QEPCIEZ4XC |

**Checks and next gate.** Go vet, race tests, both offline verifiers, Chrome-enabled integration including T36–38, staging identity and upgrade, Ruff and shell syntax passed. The drill exited zero. Both physical hosts stayed up with DiskPressure false. No drill containers or guest directories remained on friday and both local namespaces and PVs were gone. Images remain cached. R03 stays open for three independent failure domains, automatic fencing when management access is lost and release review. This run kept application pods and the standby online and required an intact majority disk.

## 2026-12-18 • R03 • Automatic fencing during guest management loss passed

**Reproduction.** Commit 07662a4 adds a staging-only guest supervisor, isolated network fault injector and two-host test. Follow [Automatic database fencing](r03-operations.md#automatic-database-fencing-without-guest-management-access), then run `uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/automatic.py`. The final test used friday guest 0f10160be016 with image 5323f8aed627 and OrbStack majority image ae3fbbb6beea. No production interfaces changed.

**Measured guest events.** With WAL replay through 0/3065A98, the injector took the guest NIC down at uptime 67.78 s. Management probes failed, the WAL receiver disconnected, the standby stayed read-only and js-0 acknowledged CHECK sequence 2. The local watchdog detected loss of streaming at 80.41 s. The sleeping local client was evicted at 81.58 s. At 81.69 s the watchdog confirmed disabled database admission, zero tessora sessions and a refused local connection. Fencing took 13.91 s from link loss. The NIC returned at 103.79 s. No remote fence command or standby promotion occurred.

**Recovery.** A new management connection to tessora still failed after link restoration. Streaming resumed, the standby replayed through 0/315F660 and WORK, RESULTS and CHECK each had three current voters before the harness reopened the original database. The standby replayed through 0/315F730, west-0 acknowledged sequence 3 and the watchdog rearmed. Both synthetic forks returned the expected output with two distinct task successes, one join and one completion apiece. Four outputs persisted, WORK was empty and no publication was outstanding.

| Synthetic case | Execution | Completion event |
|---|---|---|
| Baseline | KWHZV27NUIXEE7OCTMZWKRUVIZ | FMPMWEDUWDPIAY444ZLCS5ZKKZ |
| After recovery | ILSTPXWR6Z7MMSDTNECZIFG4KC | 2JZVAMC5MVCWB7NCBZ2FGNGPF3 |

**Checks.** Go vet, race tests, offline contract and Kubernetes verifiers, Ruff, shell syntax and Chrome-enabled integration including T36–38, staging identity and upgrade passed. An earlier run fenced in 12.89 s. A subsequent attempt timed out creating WORK before fault injection. The final run allowed 20 s for initial stream setup and checked both eviction timing and rearming.

**Cleanup and next gate.** Exit zero. Both physical machines remained online with DiskPressure false. No remote drill containers or guest directories, local test namespaces or PVs remained. Images stayed cached. R03 remains open for independent fencing of a paused or unresponsive primary, three independent failure domains and release review. This test depends on a functioning guest and permits a detection interval. It provides no authority to promote during isolation.

## 2026-12-18 • R03 • Independent fencing of a frozen primary passed

**Reproduction.** Commit d6d546e adds a staging-only host controller and VM drill. Follow [Independent fencing of a frozen primary](r03-operations.md#independent-fencing-of-a-frozen-primary) and run `uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/frozen.py`. The test used friday guest image 5323f8aed627 and OrbStack majority image ae3fbbb6beea. Production interfaces are unchanged.

**Measured exclusion.** Two commands were published and two unpublished when OrbStack confirmed replay through 0/30749A8. SIGSTOP froze guest 2ffed8987ba9 including its armed watchdog. The management probe failed and the WAL receiver disconnected. The frozen process failed the exit check and OrbStack remained read-only. After 11 failed probes the separate friday controller sent SIGKILL through a pinned Linux process descriptor. It observed exit 16.664 s after detecting the freeze. Podman reported exit 137 and PID zero. The guest watchdog had not intervened. The harness verified exclusion and surviving quorum 21.403 s after starting fault injection. From entering the fence routine through promotion and the Service patch took 26.777 s including controller setup, excluding client recovery.

**Measured recovery.** Both interrupted forks finished and a fresh one succeeded. Guest 386fcb4d47a2 rejoined with its broker disk and a newly seeded PostgreSQL disk. One port-forward reset during base backup required a listener restart. Reverse streaming resumed and both streams had three current voters. WORK was empty. The promoted database and the replacement standby each contained eight outputs and no outstanding publications. All four synthetic histories matched on execution and completion IDs, with one join, one completion and two distinct task successes each.

| Synthetic case | Execution | Completion event |
|---|---|---|
| Baseline | ZBKAM56XJPD7EBJYQPABZHL6RH | 6XMK4O4R5V7ZQVNTGVI2PL7CRS |
| Already published | GZLQ5VUZEOGXNSDJ3M4L7SV7XL | CHWN4PETZD5YQL6QYDEEOA4SBP |
| Awaiting publication | NJQYX77MKBRHR6UYZ4QU52VQP5 | MELLATR2Q7NBHKI2SA276FWKEE |
| After promotion | QLTLL5MPNJLYR2X5PSVNKFG7PW | EMB36U344C475NZC54UH2CQFYD |

**Checks and next gate.** Exit zero. Go vet, race tests, both offline verifiers, Ruff and Chrome-enabled integration including T36–38, staging identity and upgrade passed. The test namespaces, PVs, guest containers and temporary guest directories were gone. Both hosts stayed online with DiskPressure false. R03 remains open for loss of the host control path, independent three-domain placement and release review. This controller requires a verifiably stopped guest process on a responsive host. An unresponsive database alone cannot authorize promotion.

## 2026-12-18 • R03 • Frozen primary with simultaneous host management loss

**Reproduction.** Commit 87a4f3c adds a staging-only SSH outage scenario, detached host watchdog mode and receipt validation. Follow [Simultaneous guest freeze and loss of host management](r03-operations.md#simultaneous-guest-freeze-and-loss-of-host-management) and run `uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/blackout.py`. No production interface changed.

**Measured outage.** After replay through 0/30749B0, the runner froze guest 7efc6cfe9431 and closed its dedicated SSH master in 0.846 s. WAL streaming stopped. Two host queries failed across a 23.297 s outage. The standby stayed read-only and the Service selector stayed on the original primary. A stream query timed out during leader election. The surviving voters recovered quorum with two WORK messages intact.

**Measured proof and recovery.** After 11 failed probes the detached controller observed kernel exit 16.653 s after detecting the freeze and 18.158 s after arming. The runner reconnected, matched the per-run nonce, container ID and original host PID, checked exit 137 and PID zero, and verified surviving quorum 29.324 s after starting injection. Promotion through the Service patch took 33.904 s including controller setup, excluding client recovery. Both interrupted forks and a fresh fork succeeded. After one port-forward reset and listener restart, replacement guest 963cefc49122 streamed from OrbStack on a fresh database disk. Both databases held eight outputs, zero pending publications and matching completion IDs. Each workflow had one completion, one join and two distinct successful tasks. All stream replicas were current and WORK was empty.

| Synthetic case | Execution | Completion event |
|---|---|---|
| Baseline | V52MIDGC4ZFZAJD4O2OBI7RGRL | E6ZPC5WBXEAY6F36OFJVHY472I |
| Already published | LDP65HRPCYDUQGO4PRV3JIPMHU | NUHIY67FTWMOZJZCIZZVJM35CQ |
| Awaiting publication | 5M5VQOGKZ2J4OTCR23U5QNIFLA | J7XCNDW3QXLCL45OPLYIZXDYEZ |
| After promotion | SRUWVPKY6LO627O4WFBYTVLS7J | 4G7CY4IVAX6CMVH3V7HQOASNLK |

**Checks and next gate.** Both live attempts exited zero. The final run added host PID and timing bounds. Three synthetic receipt tests, Go vet, race tests, Ruff, both offline verifiers and Chrome-enabled integration including staging identity, upgrade and T36–38 passed. Both hosts stayed online with DiskPressure false. No test namespaces, PVs, guest containers or temporary guest directories remained. Images stayed cached. R03 remains open for fencing when the host cannot execute a watchdog or return evidence, three independent failure domains and release review. This drill disconnected only the dedicated test transport. Promotion required restored host access.

## 2026-12-18 • R03 • Storage fencing without a host watchdog or host evidence passed

**Reproduction.** Commit a361162 adds a staging-only disk export, disposable guest client and stale-writer challenge. Follow [Storage fencing without host evidence](r03-operations.md#storage-fencing-without-host-evidence) and run `uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/disk.py`. No production interfaces changed. Guest 3258a930c427 used image a699dd75f252 and OrbStack disk server b74cfa7cba13 used image 40ef06a3b18a.

**Measured exclusion.** The runner held two published and two unpublished commands and verified a sleeping guest-local client and standby replay through 0/30FF9C8. It froze the guest and cut the test management channel. No watchdog was installed on the host or in the guest for this run. Both host inspections failed. The standby remained read-only and routing unchanged. OrbStack verified the active disk owner, terminated the export, confirmed exit 137 with PID zero and removed the server. The detached disk and surviving broker quorum were verified 10.371 s after fault injection began. From entering the fence routine through promotion and the Service switch took 17.253 s including probe preparation. The management channel remained closed through four verified completions.

**Measured stale-writer challenge.** The runner restored management only after workflow recovery. On thaw the old primary failed to fdatasync WAL with an I/O error. Its local client reported STALE WRITE FAILED. The detached volume 8146a9f46a1b retained SHA-256 `7156a0c90cfc609b273563dcacb2242c6335830fac950174124de72646d3d371` across the challenge. Only the original marker was present on the promoted database. Replacement guest 81580f941cf4 streamed from OrbStack on a fresh disk after one port-forward restart. Both databases contained eight outputs, zero pending publications and matching completion IDs. Every synthetic fork had one completion, one join and two distinct successful tasks. WORK was empty and both streams had three current voters.

| Synthetic case | Execution | Completion event |
|---|---|---|
| Baseline | G3MZQP57HQ3MC2IG54HJDDUMAQ | BDBRNTLCKHCUQ4XAR6VDNNJPMP |
| Already published | QBISWF2JGDNMCDMXZPXIBFEROZ | SJ34P72SPM4IAKACX7TOOTFZA3 |
| Awaiting publication | JCBMOY45IQF6J56JCTSYK2DNAG | V7SPP7OJ2GMJMAAPEXFE5WVY45 |
| After promotion | RIR6MX7JP6L6KXO77VPAASGD3C | T5TWKHUQHZ5RJLKRAI3PUYYW43 |

**Checks.** The first attempt lost the client result when PostgreSQL exited as guest PID 1. The final guest kept the probe alive to report its own outcome. Go vet, race tests, Ruff, shell syntax, both offline verifiers, three receipt tests and Chrome-enabled integration including T36–38, staging identity and upgrade passed.

**Cleanup and next gate.** The final drill exited zero. Both physical hosts stayed online with DiskPressure false. No drill containers, guest directories, test namespaces, PVs or test disk volumes remained. Built images stayed cached. R03 remains open for independent three-domain storage and broker placement, arbitrary replication lag and release review. This staging topology requires trusted OrbStack control of the entire old PostgreSQL disk. It does not establish exclusion of external effects or tolerance of simultaneous storage authority loss.

## 2026-12-18 • R03 • Three VM domains passed on two physical hosts

**Reproduction.** Commit d38a943 adds two independent local guest processes, per-guest disks and configurable standby and broker checks to the staging harness. No production interface changed. Follow [Three disposable VM domains](r03-operations.md#three-disposable-vm-domains-on-two-physical-hosts), then run `uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/domains.py`. The local image was 990db8f668f0. Each of three guests hosted one PostgreSQL copy and one JetStream voter. Friday used separate temporary database and broker images. OrbStack PV prefixes for database and broker respectively were f31c151f and ccf4caa2 for js-0, 43d550b2 and 7def7eef for js-1. All four bindings were unchanged at the final check.

**Measured single-VM losses.** Both local guests exited 137 in turn. Each time the remaining standby replayed a new workflow completion and the remaining two brokers maintained quorum or elected a replacement. Both standbys and all voters were current before the next failure. With two published and two unpublished commands outstanding, both standbys replayed through 0/51280E8. Friday guest 5a75ca2606f5 exited 137 with PID zero. WORK moved to js-1 and RESULTS to js-0. From entering the fencing routine through js-0 promotion and the Service switch took 11.693 s, excluding application recovery. Both interrupted workflows and a fresh workflow completed.

**Measured restoration.** Replacement guest bbee953f2f34 reused the broker disk and seeded a fresh database from js-0. Both js-1 and west-0 replayed through 0/7000000. All three voters were current and WORK was empty. Each database held twelve outputs and zero unpublished rows. The following synthetic executions and completion IDs matched on all three copies, with two distinct successful tasks, one join and one completion per workflow.

| Synthetic case | Execution | Completion event |
|---|---|---|
| js-0 down | MMYU3U7T2TPXTF2NPODDIOXJ5G | EU6Q26N2IGFPMNPQAJ7SIVURJH |
| js-1 down | GCVJQQF4EXXZVS54UHCTHUDE5C | NZMO2AHMFL2LRKBTZGSBJJPN5C |
| Restored baseline | ODG2KVZLNSV35F7IWN4CNE2W5S | 5YNBZ5AFI3HQUESYBRBF34BVBD |
| Published before friday VM loss | IGZ5XUQTGBSUXTTVDIR3ZWV6O6 | HQF5U5GLQP7F37LCBAKSML3BUP |
| Awaiting publication | 63IHEOK6VYIXFH4SERNK6F5KUB | BVD5AQVPNBHF3ZJURAXZABH2TB |
| After promotion | NDYC2WVJ2LAJP6ATXQV4D7BZZ2 | XZK4AU6FWRIWPWG5BXGDIDDTZQ |

**Checks and limits.** Earlier attempts exposed boot filesystem sizing, certificate permissions and failed application recovery when the promoted pod had only the broker label. A dedicated TCP relay now preserves database egress policy and end-to-end TLS. The final drill exited zero. Go vet, race tests, both offline verifiers, Chrome-enabled integration including upgrade, staging identity and T36–38, Ruff, shell syntax and receipt tests passed. Both hosts remained online with DiskPressure false. Test namespaces, PVs, containers and guest directories were gone. Images remain cached. R03 stays open for three physically independent hosts, storage and network paths, replication lag and release review. Two voters still share OrbStack and would fail together on physical loss.

## 2026-12-18 • R03 • Replay lag and sustained starts passed across friday and OrbStack

**Reproduction and change.** Commit c1398d4 adds the Go canary load client and [replay lag drill](r03-operations.md#sustained-starts-with-postgresql-replay-lag). Build the images as documented and run `uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/lag.py`. Control image e6b3d436d701 and load image 14bac8e0d93e used the existing mTLS API. No wire or schema change.

**Failure discovered.** An initial pre-fault log assertion stopped the drill. Full logs on subsequent runs showed a transport failure on the first start. The harness requires at least 20 acknowledged starts before fencing and accounts for all 90 attempts. The next drill failed the outbox drain despite 88 completed runs. Dispatch AP5HYVSRWAUBCQMAEE3T3ERC4C for lag-030 had a successful task and no publication mark after lease expiry. Claimed work is ineligible for relay. After a real PubAck the live dispatcher now retries only the owner-checked SQL mark for up to 15 seconds. The PostgreSQL and JetStream regression injected connection loss after claim and verified one publication, a recovered mark and stale owner rejection.

**Final live drill.** With both standbys synchronous, js-0 held six visible runs while js-1 reached 28. The paused target received the sampled primary flush position 0/51FF4C8. Friday guest 794cb462d148 exited 137 with PID zero. The harness blocked promotion with 1,167,640 bytes of unapplied WAL at receive position 0/521C040. Both surviving brokers retained quorum. Catch-up checks took 0.328 s from resume. From entering the fence routine the Service switched at 4.787 s and polling observed a further acknowledgment at 5.909 s. The client measured 3.247 s between the adjacent successful responses spanning the outage.

**Reconciliation.** One unique fork per second for 90 seconds produced 87 HTTP 202 responses. The initial transport failure lag-000 and two HTTP 503 responses lag-031 and lag-032 were absent from the database. None were retried. All 87 acknowledged IDs matched exactly once. Including baseline G5QJDWVADEZI2LYWF22IEQ7UST, 88 runs completed with 176 outputs, one correct completion and join each, two distinct successful tasks each, zero incidents, zero pending publications and empty WORK. Reseeded guest 73449d9aefeb and js-1 replayed through 0/7000000. All three history digest sets matched, the four local PV bindings were unchanged and all WORK and RESULTS voters were current.

**Checks and next step.** The final drill exited zero. Both hosts stayed online with DiskPressure false. No test namespaces, PVs, friday containers or guest directories remained. Images remain cached. Go vet, race tests, both offline verifiers, Chrome-enabled integration including T07–10 and T36–38, eight staging unit tests, Ruff and shell syntax passed. Separate local `tests/load.sh smoke` completed 1,569 tasks in 20.010 s with no failures, duplicate acceptances or pending work after drain. R03 remains open. Next test interrupted WAL receipt with a missing acknowledged position and require promotion refusal. This drill covers replay lag under synchronous receipt and one VM loss. It leaves dispatcher loss during mark recovery, longer outages, physical three-domain placement and release review open.

## 2026-12-19 • R03 • Interrupted WAL receipt and stale promotion refusal passed

**Reproduction.** Commit 6b523f9 adds a staging promotion guard and six offline tests. Follow [Interrupted WAL receipt](r03-operations.md#interrupted-wal-receipt-and-promotion-refusal) and run `uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/receipt.py`. No production API or schema changes. An initial setup assertion assumed a particular spelling in the saved replication configuration. The final drill checks live streaming sessions instead.

**Measured refusal.** After baseline NHJSYLWMX6RQJPRVKTO4H6KOEO, js-1 stopped receiving WAL. Friday completed GYHPUGGJYJHPUJIJ3IYCT4PJM5 and LTTTZHRVPQE7X6AJII2XEA4Z7C with synchronous replication to js-0. The application writers stopped before the final flush sample. Friday guest 4426b54e5f93 exited 137 with PID zero. WORK elected js-0. With both surviving brokers current, js-1 still held only the baseline. Its receive and replay positions were both 0/506F568, 735,040 bytes below the required 0/5122CA8. The guard refused it for missing WAL. Both candidates remained read-only in recovery and the Service selector stayed on the fenced primary.

**Measured recovery.** js-0 matched the lineage, required position and pre-failure history digests. The guard promoted it. js-1 reconnected and replayed through 0/5122D10 before application restart. A new fork 7RXEV3QAK7GPHE7JOJC2S6GOS4 completed. js-1 and reseeded friday guest 10ef99f47209 replayed through 0/7000000. All three databases matched on all four histories, with one completion, one join and two distinct successful tasks per run, eight outputs and zero pending publications per database. All voters were current, WORK empty and all four PV bindings unchanged.

**Checks and limits.** The drill exited zero. Both hosts stayed online with DiskPressure false. No test namespaces, PVs, friday drill containers or guest directories remained. Go vet, race tests, both offline verifiers, Chrome-enabled integration including T36–38, Ruff, shell syntax and 14 staging unit tests passed. R03 remains open. The harness requires a trusted pre-failure sample and cannot prevent direct administrative promotion. Next exercise loss of the only current standby with no eligible survivor and require writes to remain closed until verified recovery. Three physically independent domains and release review remain outstanding.

## 2026-12-19 • R03 • No eligible survivor refused workflow writes, raw broker election gap remains

**Reproduction.** Commit ed31333 adds the [double-loss drill](r03-operations.md#no-eligible-survivor-after-losing-the-only-current-standby), reusable guest shutdown and restart checks, same-disk receipt verification and an explicit no-responder probe. Run `uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/no_candidate.py`. Append `--immediate` in a separate run to challenge the broker during election. No production wire or schema change.

**Immediate raw broker challenge failed.** In the first run js-1 led CHECK. Both API pods returned 503 in all three rounds and PostgreSQL refused UPDATE. Two privileged synthetic publishes timed out and a third had no responder. After quorum returned, CHECK held three messages instead of one. The strict count check stopped recovery before promotion. These probes bypass the workflow API. An absent acknowledgment does not prove a write was discarded. The harness retains this challenge and now reports unexpected counts explicitly. The following separate run held raw publishers idle during election and does not clear that failure.

**Application refusal and controlled recovery passed.** After baseline DWUFDAVXF7CMRJWATIT3SVIRJ3, js-1 missed QJA3NTST6CXMM5TDYBFLOXIDKL and K7NQGCCALCXAEWGROVV445BGMJ. Friday guest 1d06bc261cb2 and the sole current standby js-0 exited 137 in sequence. The survivor had replayed 0/506F588, 734,880 bytes short of 0/5122C28. Over 20.384 seconds with no eligible candidate the harness repeatedly refused promotion, kept the Service unchanged and observed three SQLSTATE 25006 refusals and six mTLS HTTP 503 UNAVAILABLE responses across both live API pods. Schedulers and dispatchers were paused. Three later raw probes returned no responders. CHECK held only its initial marker when quorum returned. Both API pods still refused starts before promotion.

**Restoration.** The restarted js-0 reported receipt 0/5000000 and replay 0/5122C28 on the original volumes. Replay covered its saved pre-crash receipt and matched the required lineage and histories. After promotion all eight declined keys were absent. A new fork ST3X5C4K7273PQ3OIK4QXPZJGB completed. js-1 and reseeded friday guest 8e14c3730b0c replayed through 0/7000060. Three copies matched on four histories with eight outputs and zero pending publications each. All voters were current, WORK empty and CHECK held two control markers.

**Checks and gaps.** The controlled recovery drill exited zero. Go vet, race tests, offline verifiers, Chrome-enabled integration including T36–38, Ruff, shell syntax and 17 staging tests passed. Both hosts stayed online with DiskPressure false. Test namespaces, PVs, friday drill containers and guest directories were gone. R03 remains open. Next test fencing and reconciliation for late JetStream commits during election. Permanent loss of both current disks, independent physical placement and release review remain open.

## 2026-12-19 • R03 • Late JetStream commits fenced and reconciled in two election drills

**Reproduction.** Commit c3ca799 adds [the election drill](r03-operations.md#fencing-late-jetstream-commits-during-election), a Go probe and internal Broker and Store ReconcileDispatch methods. Run `uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/election.py` with the double-loss prerequisites. The strict CHECK negative control remains separate. No wire or schema changes.

**Measured elections.** Both runs recorded three timed-out single-attempt publishes. After quorum returned all three appeared at sequences 2–4 of the isolated ELECTION stream between acknowledged markers 1 and 5. The controller matched IDs, subjects, payloads and sequence order against the journal. It sealed the stream, observed rejection 10109 on a stale publish and verified unchanged WORK, RESULTS and CHECK positions before promotion. All three late records remained isolated without replay. The first run used guest 1843c8e2ed99 and tested a 17.280 s interval with no eligible candidate. The final run used control image 7ba0e01a0a7a and guest cc235cd4d549. Both application stream leaders moved from friday, then ELECTION leadership transferred from js-0 to js-1 before stopping js-0. The interval was 17.059 s. Journal prefix 2404cdd8bb67b21ce803eba7 matched attempts 0, 1 and 2.

**Measured final recovery.** js-1 was 502,528 bytes short. Three SQL updates failed with 25006 and eight API starts returned 503 including two after broker recovery. Their keys remained absent. js-0 replayed through the saved 0/40E05D8 on the original disk before promotion. Fork RQMRS6QVDS2FC3AX7KFQZTDPQ6 completed after recovery. js-1 and reseeded friday guest 7bda89e992f6 reached 0/6000000. All four histories matched across the three databases with eight outputs and zero pending publications per copy. WORK drained and the sealed inventory matched again on full rejoin.

**Separate integration evidence.** `tests/integration.sh -v -run '^TestLateDispatchAfterRecoveryFence$'` delivered a real WORK frame after the PostgreSQL namespace fence committed. Two reviews produced one scoped quarantine record. Worker claims and publication marks stayed denied. Wrong role, namespace, epoch, changed payload and conflicting sequence failed. No attempt was created. Go vet, race tests, offline verifiers, 18 staging unit tests, Ruff and Chrome-enabled integration including T07–10 and T36–38 passed.

**Limits and next step.** Both drills exited zero. Both hosts remained online with DiskPressure false and no test namespaces, PVs, friday drill containers or guest directories left. The election stream and journal were disposable. The live drills used synthetic bootstrap publications and quiesced application publishers. The internal WORK review is per-message and offline. It neither opens a production fence nor proves a complete production inventory. R03 remains open. Next test controller loss between the closing acknowledgment and seal with durable independent recovery evidence, then late RESULTS with in-flight workers.

## 2026-12-19 • R03 • Controller crash before sealing and late active-worker RESULTS passed

**Reproduction.** Commit 5b1570e adds the [controller crash and active worker drills](r03-operations.md#controller-crash-after-the-closing-acknowledgment), Go probe modes and a staging-only SDK worker image. Follow the linked image build and three-guest prerequisites. Run `uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/election.py --crash` then `uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/late_results.py`. No production wire, worker or schema changes.

**Controller loss.** With friday guest 929c25e3ff9a and js-0 stopped, js-1 lacked at least 502,552 WAL bytes. The closed interval lasted 15.853 s. Eight API probes returned 503 including two after quorum restoration. Two isolated publishes timed out and one had no responder. The Go controller died by SIGKILL after closing PubAck 4. The supervisor verified an unsealed ELECTION stream and closed routing. Restart and repeat review matched sequences 2 and 3 for 8ea299dc2fedc1ac5dcb38f8-0 and -1. Both stale challenges returned 10109. js-0 replayed through 0/40E05E0 before promotion. Recovered fork RAF3AAYQQ77CN6CQ7W3XNAZHTS completed. All four histories and the sealed inventory survived rejoin.

**Active workers.** With friday guest 2c879a02156b serving PostgreSQL and js-1 stopped, echo and length workers (image 2e4b488d3fcd) published once each during each of two 20 s broker route cuts. All four calls timed out. After quorum recovery, retained subjects, IDs and payload hashes matched sequences 3–4 and 5–6 respectively. Run 6H5EESABILDUKXPRPLGKRH4ZQL accepted both live epoch 1 results. Run ON4E5JBDCIU7OKFPMWN6PSJCET recorded both original receipts as stale and only epoch 2 produced outputs. WORK and the RESULTS consumer drained. Both standbys reached 0/512EBC0. All three databases matched on histories and decisions, with six outputs across three forks including baseline, one join and completion per fork, and zero pending outbox rows. All four late messages matched again after rejoin.

**Checks and limits.** Both drills exited zero. Host uptimes exceeded 19 days, both nodes reported DiskPressure false and no drill namespaces, PVs, friday containers or guest directories remained. Ruff, Go vet, race tests, offline verifiers, 18 staging unit tests and Chrome-enabled integration including T07–10, late dispatch, T36–38 and Studio passed. The separate T35 load gate was skipped. The supervisor and receipt filesystem survived the controller fault. The worker drill controlled scheduler timing and used pure synthetic tasks on two physical hosts. R03 remains open. Next test loss of the supervisor and its receipt storage, requiring independent evidence before resuming recovery.

## 2026-12-19 • R03 • Supervisor and receipt loss passed on OrbStack, cross-host verification pending

**Reproduction.** Commit 8097151 adds [the supervisor drill](r03-operations.md#supervisor-and-local-receipt-loss-before-sealing), a local topology and negative controls. Run `uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/supervisor.py --local` with the staging and domain images. Omit `--local` for the two-host drill. These changes affect the staging harness only.

**Measured single-host control.** After correcting a readiness selector that included the third broker, two disposable QEMU standbys ran alongside a Kubernetes primary and third broker. js-1 lacked 495,808 WAL bytes. Stopping js-0 left no eligible candidate for a measured 16.844 s. Three isolated publications timed out. The closing PubAck was sequence 5. The controller and then its supervisor died by SIGKILL before sealing. Supervisor death closed the last descriptors of both unlinked files. With the independent ConfigMap withheld, the current database refused UPDATE with 25006 despite quorum and replay. Both API pods returned 503. All ten declined start keys remained absent.

**Recovery.** Immutable witness 819ecfd0-b9ac-4775-a7ad-1914b3f6deaa matched the pinned UID, journal, application streams and WAL evidence. Two reviews agreed on late sequences 2–4 for 86be2b7a4158167cf7cade83 and each stale challenge returned 10109. js-0 replayed through 0/50DEC18 against required 0/50DEBA0 before promotion. Fork LIJTL447TCB3XAFXHGDHNR7YTS completed. Both replicas reached 0/7000060. Four histories matched across three databases. WORK drained and the sealed inventory matched after rejoin. Exit zero, both namespaces removed.

**Checks and limits.** Go vet, race tests, offline verifiers, Ruff, 20 staging tests and Chrome-enabled PostgreSQL and JetStream integration passed. T35 load testing was separate and skipped. The test coordinator survived and the independent store shared the OrbStack host. The release label controls visibility in the drill. It grants no production authority. R03 remains open. Friday was offline. Next run the three-guest version with the witness in friday's own disposable namespace when that host is available.

## Issue 1 · Phase 1A · legacy parity FAIL

See [Gap Analysis and plan](phase1/Gap-Analysis.md). At d06cdbb TestValidate passed and the initial TestDeclaredIncident failed (no pattern). The measured regression now requires this exact omission. Run from root with Python 3.11+ and Go 1.25.3.

```sh
python3 tests/parity.py
python3 tests/parity.py --known
python3 -B -m unittest discover -s tests -p test_parity.py
tests/integration.sh -v -run 'TestRouteParity|TestStagingIdentity'
```

First command exits 1. Remaining commands passed with Docker, local nats-server, isolated PostgreSQL, object fixture and generated identities. The [inventory](phase1/routes.json) pins registration files and fingerprints JSON bodies and responses by status. It compares the 44 method/path/ID triples in both directions with explicit registrations. The 43 mounted routes use the declared success statuses. All POSTs require idempotency keys and use operation-specific OpenAPI request decoding. The Go test exercises mux patterns, rejection bodies, missing keys, an authenticated list and a scoped missing execution. Successful business payloads are not exhaustively verified. Responses are typed Go projections, except raw text downloads. Eleven operations omit default errors despite the common code/message/correlationId rejection envelope.

Execution (7) uses certificate identities on staging versus fixture bearer sessions. Identity routes require OIDC configuration and support scoped bearer or cookie with CSRF on writes. Agent routes additionally require fixture ERP and separate worker tokens. Shipment requires configured verification key, source token, signature and event ID as key. The declaration's bearer default alone does not describe these boundaries. Exclude /auth/login and /auth/callback, Studio shell and static assets, /metrics, /live, /ready and /worker-ready as browser or operational endpoints. InspectRun remains API inventory. POST /v1/namespaces/{namespace}/incidents/{id}/resolve remains absent throughout. Owner must choose formal deprecation or separately authorize a scoped adapter. The purchase action resolves within its own case transaction and cannot substitute.

The source manifest includes all tracked blobs at the reviewed revision. Contracts includes only contracts/ there. Both exclude later commits, untracked files and external distributions. Use --write only after manual review. Original SHA256SUMS untouched. Next W07 offline slice.

### GitHub #1 · Phase 1B · W06/W08/W01/W07 offline evidence

Added `tessora verify SUITE` alongside the unchanged validation path. See [commands, prerequisites, mutation results and limitations](phase1/Verification.md) and [report hashes](phase1/verification.sha256). Contracts and structural schemas passed. Independent trust, replay, edition database, authority and integration remain blocked. Existing integration and reader checks passed. Next decisions cover trust provisioning and the unregistered incident operation. Phase 2 is outside this authorization.

### Phase 2 · W09 foundation · frozen fork shadow

The [Wave B record](phase2/W09.md) maps F01–F12 and K01–K02 to the implemented fork slice. Both frozen traces matched, with one join after process loss, scoped receipt recovery and C420/C421 controls on PostgreSQL. Run tests/shadow.sh with TESSORA_VERIFY_ROOT set to the verified spec. Existing integration, vet, race, Python and reader checks passed. W09 stays open for later Bridge closure. W12 service identity and W11 are next in the plan.

### Phase 2 · owner application boundary clarification

[Audit and recovery instructions](phase2/Applications.md) cover the ERP, procurement, shipment and NewChat moves. Both reducers exclude application packages. Existing server routes and persisted snapshots remain compatible. Shadow and legacy integration passed separately, including T13–T29, T36–T37 and the fixture provider crash. Regenerate no historical sums. W09 closure and Wave C remain outstanding.

## Phase 3 · Wave C execution slice · W12 service identity, W11 and W10

[Reproduction, state commitments, results and open gates](phase3/Execution.md) cover K03–K05 and X01–X04 at the isolated execution boundary. Run `TESSORA_VERIFY_ROOT="$E/spec" tests/shadow.sh` with the extracted v0.6.1 edition. The signed native path, private HTTP and gRPC probes, scheduling and lookup recovery passed. Two scoped attempts renewed independently. One committed output survived consumer death and redelivery. The superseded session's result was retained as stale. A confirmed and an inconclusive lookup each followed exactly one simulated provider write. The Go and legacy integration gates passed. Existing strict parity and five offline verifier gaps remain open. Full deployment isolation, workload sizing, bootstrap and general recovery certification are outstanding. Keep live routing disabled. Next in Wave D are W09 Bridge closure and W04 database integrity.

## Phase 4 · Wave D · W09 Bridge, W04, W12 human authority, W03 and W13

[Reproduction and scope](phase4/Integrity.md) and [observations](phase4/observations.txt) cover BR01–BR06, B01–B05 prerequisites, C398–C409 and C426–C429. Run `TESSORA_VERIFY_ROOT="$E/spec" tests/shadow.sh` and `TESSORA_VERIFY_ROOT="$E/spec" tests/m2.sh`. The six Bridge operations, three frozen histories, active drain, five-file database rollback and installation, 35 negative SQL probes, scoped grants, tick and sibling contention, signed human vote, liability closure and registry visibility passed in isolation. The optional presentation adapter keeps channel-specific fields in examples. Independent review, production bindings, the five blocked offline gates, strict legacy parity and T35 remain open. W05 is next in Wave E.

## Phase 5 · Wave E · W05, W02, W14, W15 and the W01 trial · 20 December 2026

[Reproduction and boundaries](phase5/Authoring.md) and [observations](phase5/observations.txt) cover C394–C397, C410–C413 and C430–C433 on top of 9fb30ff. Set TESSORA_VERIFY_ROOT to the authenticated spec directory and TESSORA_TEST_CHROME to the local Chrome executable, then run `tests/phase5.sh`. The isolated planner recovered a lost funding reply, refused expired admission and limited five concurrent preparations to four. Typed projection survived replay and rejected substituted provenance. The editor preserved canonical bytes across moves. Model recovery reused the same key and blocked a self-grant. The research example recovered one simulated mail acceptance after reply loss. Revocation before approval produced zero sends. Both schedules settled 210 tokens and 285 microUSD with zero holds. Legacy integration and shadow suites passed. Independent review, production bindings, five offline gates, strict resolveIncident parity and T35 remain open. Next is W16 in Wave F.

## Phase 6 · Wave F · W16, W17, W18 and W07 · 20 December 2026

[Operations and reproduction](phase6/Operations.md), [measured windows](phase6/matrix.json), [suite reports](phase6/evidence/) and [observations](phase6/observations.txt) cover C416–C417 and C434–C439 on top of `f55c12e`. The matrix harness is pinned at `17ae204`, scoped decisions at `3035fb4`, restore at `baf163d` and replay at `d263494`. Use the authenticated edition and independent v0.5.5 parent described in the reproduction. Run `tests/phase5.sh`, `tests/restore.sh`, `tests/matrix.sh full` and `tests/verify-edition.sh "$(mktemp -d)/reports"` in the disposable environment.

The isolated explanation route returned a revoked decision with one visible proof. Repeating a denial preserved one audit record. A lost protected reply produced one provider write and one lookup with linked receipts. The clean seed-60 matrix ran 60 windows with 288,000 successes, 14,400 deliberate retries, 72,000 distinct effects, zero failures and zero timeouts. Three fault trials ran separately. No pinned comparison was available. The isolated restore matched both tails and ACK floor 2, refused unresolved sends and prevented stale rollback after a canary write. No cluster changes were made.

**Release blocked.** Contracts, schemas, database, authority and integration passed locally. Signatures lack independent trust. The history verifier exits 1 on the frozen `history-publish-lost` ordering conflict at event 11. Reversing steps 6 and 7 in memory alone reproduced the expected digest. All other histories matched within the documented simulation and service boundaries. Strict legacy parity still lacks `resolveIncident`. T35 ran smoke only. The next unblocked work is independent review of the ordering discrepancy and trust provisioning. Preserve the frozen edition and keep deployment closed.

## Phase 6 release follow-up · Issue 1 · W07, W08 and legacy T35 · 20 December 2026

[Reproduction and rollback](release-gates/Verification.md) and [eight reports](release-gates/evidence/) cover verifier `phase6.3` after [PR 9 review](https://github.com/tessora-dev/tessora/pull/9). [ADR 001](release-gates/ADR-001-confirm-before-claim.md) records the owner decision for the tied inputs at 4,000 ms. The pinned correction references this decision. Both histories commands return FAIL and exit 1 for the frozen event 11 mismatch. With `--schedule-correction confirm-before-claim-v1` the separate observation matches, including two human commands. All 68 histories matched on that corrected basis. The frozen files, public routes and core are unchanged.

**Release blocked.** Five suites passed locally. Signatures exited 2 after 52 controls and 156 mutations. The verifier now counts matching parent documents and lists required key IDs with matching public bindings. Eight documents covered 19 of 23 required IDs. The seven-suite aggregate exits 1 because a mismatch outranks blocked trust. Obtain independently authenticated public fixture keys and their SHA-256, and review the strict mismatch with the specification owner before certification. Strict parity remains 43/44 pending a separate decision on `resolveIncident`. The earlier [full T35](release-gates/t35.log) passed at 74.41 tasks/s with 1.338 s p95 and zero duplicate acceptances, failures or pending work after drain.

## Phase 6 · Independent signing handoff and supported API · Issue 1, W07 and W08

[ADR 002](release-gates/ADR-002-legacy-api.md) records owner-approved deprecation of the never-mounted `resolveIncident` operation. Revision `74efc54` adds a [separate 2.0.0 profile](../profiles/legacy-supported-v2.json). Run `python3 tests/parity.py --profile legacy-supported-v2` for 43/43 registered fixture operations. `tests/integration.sh -v -run '^TestRouteParity$'` probed seven staging, seven minimal and 43 full routes. Four schema-valid authenticated legacy incident commands reached no handler. The unchanged 1.0.0 contract retains the 43/44 failure under `python3 tests/parity.py`. No production route, reader, application or frozen input changed.

Revision `de30605` adds the [issuer request](release-gates/Signing-request.md) and diagnostics for incomplete signing documents. [Checks and reproduction](release-gates/Verification.md) and [fresh reports](release-gates/profile-evidence/) record five local passes, signatures BLOCKED (2) and histories FAIL (1). All 68 corrected histories match. Strict event 11 still differs. The 52 signature controls and 156 mutations passed locally. Independent authority remains unverified for all 23 bindings, including the 19 shared with the parent. The combined command exits 1. Obtain independent issuer records and a separately authenticated digest, then rerun `tests/verify-edition.sh` with the trust inputs. Keep release closed pending that check and a conforming specification revision.

## Phase 6 · Frozen history erratum · Issue 1 · W07, C215 and F12 · 20 December 2026

Revision `2fe18f8` on `codex/phase6-history-erratum` implements [ADR 001](release-gates/ADR-001-confirm-before-claim.md) as a separate [history-v1 profile](../profiles/history-v1/profile.json). In a disposable copy, [the proposed patch](release-gates/history-v1/schedule.patch) changes only the order of the tied lookup reply and claim at 4,000 ms and the corresponding schedule digest. Reversing it restored the original bytes. All 571 frozen files, golden rows, core behavior and application boundaries are unchanged.

After [release setup](release-gates/history-v1/README.md), run `go run ./cmd/tessora check-history-profile --profile profiles/history-v1 --root "$TESSORA_VERIFY_ROOT" --sandbox docker-local --report "$(mktemp -d)/profile.json"`. [The replay](release-gates/history-v1/report.json) matched 68 histories and 936 rows, including 63 simulations and five service observations. Only `history-publish-lost` changed. Confirmation at 11, claim at 12 and resolution at 13 now agree with all 17 expected rows for that case. Race, integration and [evidence checks](release-gates/history-v1/checks.txt) passed.

**Release blocked.** The original seven suites returned five local passes, [histories FAIL at event 11](release-gates/history-v1/strict/histories.json) and [signatures BLOCKED](release-gates/history-v1/strict/signatures.json). The profile cannot certify an edition. Next, review the two-file patch with the issuer and verify a separately published authenticated revision. Keep independent trust blocked pending issuer confirmation.

## Issue 18 · Stabilization cycle 1 · 20 December 2026

[Verification record and reproduction](stabilization/issue-18.md) · [seven suite reports and separate profile](stabilization/evidence/). Local candidate `ca9f6d7` from `93e0517` combined with main `7371217` in a disposable tree. Updated shadow receipt verification and result commitments, M2 liability, voting, effect and accounting boundaries, cleanup and storage durability, registry collision handling, verifier evidence, CI route checks and restore probes. The first combined run caught a new signed result regression. Fixed by scoping synthetic checks to the simulation caller. Final vet, race, 40 Python tests, fork validation, offline verifier, local integration, restore and five edition suites passed. Strict histories still fail at sequence 11. Independent issuer trust remains blocked. History-v1 MATCH and supported API 43/43 remain separate from strict histories and historical 43/44. Next is independent re-review of the local commits. No publication or release approval.

## Issue 18 · PR #19 follow-up · 21 December 2026

Starting at `81c027d`, READY denial now checks for an exact unsent reserve before authorized release (F1). The parity scanner rejects helper aliases (F3). Effect recovery records skipped sends, legacy grace and append-only incident resolution (F4). Expiry records per-activation failures and continues paging (F5). CI lists the skipped suites (F6). No external interface changed.

Reproduce with `python -B -m unittest discover -s tests -p test_parity.py` (alias assertion failed before, six tests passed after), `python tests/parity.py --known` and `python tests/parity.py --profile legacy-supported-v2`. Both modes passed. Strict parity still exits 1 at 43/44. Vet, fork validation, offline verifier and 41 Python tests passed. `go test -race -count=1 -json ./...` recorded 67 passes and 93 skips. Next, independently review #19 and run `tests/m2.sh` with the pinned edition and disposable PostgreSQL. The Docker socket and TESSORA_VERIFY_ROOT were unavailable, leaving M2, shadow, restore and full integration unverified. F7 requires a separately authorized database change. No release claim.

## Issue 18 · PR #19 F5 · 22 December 2026

On `63b9e85`, the poison-row test exposed PostgreSQL 42P08 alongside the injected 23505. Binding the same activation separately for the text target and digest response preserves the receipt key and transaction. No interface or frozen input changed.

With the pinned v0.6.1 `TESSORA_VERIFY_ROOT`, unset `M2_TEST_ADMIN` and `TESSORA_RESEARCH`, run `tests/m2.sh`, then run it with `TESSORA_RESEARCH` set to approved, revoked and recovery in turn. Repeat the unset default twice. PostgreSQL 16.16 passed all six race runs (42 passes, zero skips). Each default retained one diagnostic across two attempts, expired three distinct targets and replayed the F1 orphan release without a second receipt. F4 recovery recorded one write and one lookup.

Vet, fork validation, offline verification, 41 Python tests and both known and legacy-supported-v2 parity checks passed. Full Go race recorded 67 passes and 93 skips, or 204 passes and 81 skips with the spec. Strict parity still lacks resolveIncident. Separate integration and release gates remain unverified. Next step is independent #19 review of the repaired head.

## Local integration of #2–#11 and #19 · Issue #18 follow-up · 2026-12-24

This candidate starts from `1a14993`, the #19 tip `f7962078` plus the Studio documentation delta from main `7371217c`. [The independent review](https://github.com/tessora-dev/tessora/pull/19#issuecomment-8027317426) covers only the earlier #19 tip. Local review tasks and service checks cover the additional changes. No release approval follows from either result.

- [Domain packs](domain-packs.md) select application roles, compiler decisions, assignments, signal correlation, simulated agent inputs and authenticated Studio suggestions. The base app has no default procurement grant or chat adapter. The separately selected NewChat adapter requires its own configuration. The previous shipment CLI example now requires the procurement pack. Inspect the development catalog and legacy storage limitations in the linked guide.
- M2 admission records service and safety denials without payloads. The disposable PostgreSQL run saw two distinct fences, one later submission and one lookup. [F7](../tests/f7/README.md) is an optional local SQL overlay. The PostgreSQL 16.16 test rejected self-approval, contaminated history, missing settlement events and inconsistent evidence, then read three matching committed legs and exercised removal. Identity, operation locking and evidence authentication remain service responsibilities.
- Verification uses directory handles and rechecks report destinations. Keep output directories private and stable. An external rename can still leave a file in the original directory. The history errata distinguish 63 simulations, three observed Bridge histories and two scripted projections. The corrected profile matched 68 trials and 936 rows and remains ineligible for release.
- Reproduction used Go 1.25.3, local dependencies, a read-only v0.6.1 spec, Chrome, JetStream, SeaweedFS and disposable PostgreSQL. Set TESSORA_VERIFY_ROOT and TESSORA_TEST_CHROME first. The offline verifier, Go vet, race tests and 41 Python tests passed. Separate service runs covered browser behavior, T32, T33, route parity, shadow restart, M2 and restore. Skipped load, matrix and external signing checks remain separate. A loaded run failed the three-second closed-period setup and a database driver assertion. Both suites passed on rerun without changing the window.

```sh
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
sh tests/integration.sh -v
TESSORA_TEST_F7=1 sh tests/m2.sh
TESSORA_RESEARCH=recovery sh tests/m2.sh
sh tests/shadow.sh
sh tests/restore.sh
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/parity.py
```

The last command must still report the missing resolveIncident operation at 43/44. The supported profile passed 43/43. Strict event 11 still differed, and independent issuer trust was unavailable. Continue #18 by reconciling the issuer schedule, API edition and independent signing evidence. The full edition wrapper also needs the authenticated parent and independent baseline. Keep release closed.

## Issue #18 and PR #19 · Domain pack and M2 integration · 2026-12-24

The local integration branch builds on 50f353c. The earlier opt-in F7 steps
above describe that revision. For current setup use [the PostgreSQL 16
guide](../tests/f7/README.md) and [pack configuration](domain-packs.md).

- The host selects the verified agent catalog, shipment handler and purchase
  application. Pack callbacks supply map projections and invitation routing.
  T16 rejects an existing handle after removing the binding. Re-enabling
  the correct binding restores access while the original grant remains valid.
  The non-test Go dependency walk found no example import under internal.
  Core workflow tables retain cross-application safety checks. Studio uses
  capabilities from the authenticated server.
- The isolated M2 store requires revision 001 and the 060 base. The disposable
  CLI installed an empty database, withdrew and reapplied while closed, and
  upgraded the historical control. Real commits rejected missing or mismatched
  evidence with 23514. Three valid settlement legs survived readback. The
  audit rehearsal rejected missing events, version gaps, conflicting duties
  and mismatched postings. The operator must still enumerate and audit each
  scope before upgrading. The workflow server does not mount the M2 lab.
- Local Go vet, race, bundle verification and 41 Python tests passed. The
  service run recorded 325 passes and 21 skips including subtests. Coverage
  included Chrome for all three pack configurations, T16, T32, T36, T37 and
  route parity. PostgreSQL 16 TestProfile passed on the default, approved,
  revoked and recovery schedules in separate clusters. The default rerun
  includes the additional preflight probes. Shadow and restore passed in
  separate harnesses. Counts overlap. Each skipped check remains unverified
  unless a separate run exercised it.
- Claude reviewed source only. The final response prompted additional tests
  for preflight and a binding recheck on handle redemption. Those changes
  received local execution coverage. No post-commit Claude verdict or hosted
  CI result is claimed.

Reproduce with local cached dependencies, authenticated TESSORA_VERIFY_ROOT
and TESSORA_TEST_CHROME, from this checkout on the disposable Docker host.

```sh
export GOPROXY=off GOTOOLCHAIN=local
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
for suite in tests tests/matrix tests/staging sdk/python; do
  uv run --offline --no-project --with-requirements tests/requirements.txt python -B -m unittest discover -s "$suite"
done
sh tests/integration.sh -v
sh tests/m2.sh
for schedule in approved revoked recovery; do
  TESSORA_RESEARCH="$schedule" sh tests/m2.sh
done
sh tests/shadow.sh
sh tests/restore.sh
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/parity.py
```

Strict parity still exits 1 at 43/44. The supported profile passes 43/43.
Strict replay still diverges at event 11. The separate history-v1 comparison
matches with releaseEligible false. Signatures remain blocked by missing
independent trust. Follow [the release gate procedure](release-gates/Verification.md).
Next for #18, reconcile event order and the missing resolveIncident contract
with the specification owner. Obtain independent issuer evidence and parent
and baseline inputs before full edition acceptance. No new load, matrix,
production migration or launch approval is implied.

### 2026-12-24 · #18 / #19 · Release verification I34–I40

Local decision **NO-GO**. Codex implemented I34–I36 in the Orca integration
workspace. Claude Code reviewed the changes statically in I37–I40. The
coordinator collected the text reviews and ran the checks below. No hosted
CI, native Windows test, external attestation or production change is implied.

* **I34 / ADR 002.** The [v2 client](release-gates/api-client.md) now ships
  with a byte comparison on every profile check. The export matched 43/43.
  TestRouteParity passed on disposable services. The historical contract
  still fails at 43/44, including with the zero-exit known exception.
  No handler was added for resolveIncident.
* **I35 / ADR 001.** The [comparison](release-gates/history-transition.md)
  records both schedules and both differing events. The authenticated input
  produced IncidentClaimed at sequence 11 and EffectObserved at 12. Reversing
  the two tied schedule steps reproduced the 17 expected rows in both
  correction paths. Each recorded one write, commit, lookup and exit, two
  human commands and no automatic resolutions or adoptions. The profile returned
  MATCH with releaseEligible false. The corrected diagnostic retained exit 1.
  The 936 rows span 63 simulations, three Bridge observations and two
  scripted projections. Measured counters are recorded separately.
* **I36 / I37–I40.** [Trust intake](release-gates/issuer-handoff.md) checks
  external path, regular file identity, link count, size, digest and binding
  membership. Windows snapshots file identity before reopening. The focused
  replacement test passed on macOS. Linux and Windows amd64 CLI builds,
  Windows verifier test compilation and Windows vet for the verifier and CLI
  passed. Git filtering with core.autocrlf=true preserved all 35 pinned files
  on macOS. Native Windows file identity and symlink permissions remain
  unverified. The signing request matched the 23 edition bindings. The
  parent-dependent TestSigningRequest skipped.
* **Local checks.** Go vet and race passed (270 pass, 87 skip, 0 fail,
  counting named tests and subtests). These are default run counts, separate
  from the live suites. The kit verifier and 48 Python tests passed, including
  five wrapper tests with synthetic exit codes. Trust flags reach only the
  signatures suite. An unexpected corrected history success returns 3.
* **Seven-suite diagnostics.** An earlier run ended with shell exit 127
  after a concurrent script edit and is excluded. A byte-checked script copy ran all
  seven suites and returned 1. Schemas, database, authority and integration
  passed. Histories failed at event 11. Contracts returned baseline_required
  and signatures returned independent_trust_required. All seven summary
  references matched their evidence digests.

Reproduce in the reviewed checkout using the local dependencies, authenticated
TESSORA_VERIFY_ROOT and TESSORA_ARCHIVE from the
[verification guide](release-gates/Verification.md). Use disposable services,
an empty output directory outside the inputs and no ambient credentials.

```sh
unset TESSORA_PARENT TESSORA_BASELINE TESSORA_TRUST TESSORA_TRUST_SHA256 TESSORA_SCHEDULE_CORRECTION
out=$(mktemp -d) || exit 3
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
for suite in tests tests/matrix tests/staging sdk/python; do
  uv run --offline --no-project --with-requirements tests/requirements.txt python -B -m unittest discover -s "$suite"
done
python3 -B tests/parity.py --profile legacy-supported-v2 --export-openapi "$out/client.json"
cmp "$out/client.json" profiles/legacy-supported-v2.openapi.json
sh tests/integration.sh -v -run '^TestRouteParity$'
go build -o "$out/tessora" ./cmd/tessora
"$out/tessora" check-history-profile --profile profiles/history-v1 --root "$TESSORA_VERIFY_ROOT" --sandbox docker-local --report "$out/profile.json"
"$out/tessora" verify histories --root "$TESSORA_VERIFY_ROOT" --sandbox docker-local --schedule-correction confirm-before-claim-v1 --report "$out/corrected.json"
python3 -B tests/parity.py
sh tests/verify-edition.sh --diagnose "$out/reports"
```

Run the last three commands individually and expect exit 1 for each. Next for #18,
obtain an independently sourced 571-file baseline, the authenticated v0.5.5
parent ZIP, all 23 independent public bindings and a separately delivered pin.
Request a new authenticated edition for the schedule change. Replay without
correction and review the legacy API gate separately before any release decision.

### 2026-12-24 · #18 / #19 · Tessora 0.6.2 candidate I41–I49

**NO-GO for publication.** The team owns the specification. [ADR 003](release-gates/ADR-003-candidate-edition.md)
records a new versioned input set and the transition from ADR 001 and 002.
I41 builds the unsigned four-file delta, I42 checks the direct parent,
I43 preflights the public registry and I46 verifies the issuer attestation.
Claude Code reviewed the specification, trust and integration boundaries
in the visible Orca workspace (I44, I45, I47 and I49). I49 replaced
I48 after an out-of-workspace read prompt. The coordinator ran the checks separately.

* TestCandidateParentEdition compared 1,297 files including all 571 frozen
  members with the pinned 0.6.1 ZIP. The old 0.5.5 parent and independent
  pre-0.6.1 baseline were not reverified. TestSigningRequest skipped for the
  missing older parent. TestSigningRequestEdition checked the public table.
* TestCandidateEdition retained the original sequence 11 failure. The
  candidate ran without any correction flag, with 19 matching interventions.
  Its strict seven-suite history check matched 68 histories and 936 rows
  (63 simulations, three Bridge observations, two scripted projections).
  TestCandidateClientSemantics checked the exact v2 contract transformation.
  Client parity matched 43/43 and historical parity exited 1 at 43/44.
* TestCandidateIssuerBoundary, TestCandidateSignature and the wrapper tests
  reject missing or mixed inputs and fixture issuers. Synthetic signatures
  test the protocol only. No issuer credential was generated or imported.
  The candidate report explicitly denies release eligibility.
* Go module verification and vet passed. Race results including subtests
  were 298 pass, 88 skip and zero failures. The verifier with the direct
  archive recorded 188 pass and one skip. These sets overlap. The kit
  verifier, 65 Python tests, Linux and Windows amd64 CLI cross-builds
  passed. Native Windows execution remains unverified. Two unsigned ZIP
  builds matched SHA-256
  `522de5cdcc4261e8403a2a827a46cb8d4546cbd5048906b36b164eaf19f6967d`.
* The pinned wrapper exited 2. Contracts, schemas, histories, database,
  authority and integration passed. The service report required a real
  TestRouteParity pass. Signatures blocked on independent_trust_required
  after the 52 fixture signatures and 156 mutation controls. All seven
  evidence references matched. After tightening issuer key validation
  we repeated offline checks, including byte-identical contracts, schemas
  and signature summaries. The service runs predate that last key check.

Reproduce from the root using the [candidate setup](release-gates/Verification.md#062-candidate),
an authenticated TESSORA_VERIFY_ROOT and its 0.6.1 ZIP in TESSORA_ARCHIVE,
Python 3.11+, local services and new output paths.

```sh
unset TESSORA_PARENT TESSORA_BASELINE TESSORA_SCHEDULE_CORRECTION
unset TESSORA_TRUST TESSORA_TRUST_SHA256 TESSORA_ISSUER_KEY TESSORA_ATTESTATION
out=$(mktemp -d) || exit 3
go mod verify
go vet ./...
go test -race -count=1 ./...
go test -race -count=1 -v ./internal/verify -run '^TestCandidate'
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
for suite in tests tests/matrix tests/staging sdk/python; do
  uv run --offline --no-project --with-requirements tests/requirements.txt python -B -m unittest discover -s "$suite"
done
python3 -B tests/build_candidate.py "$out/delta.zip"
python3 -B tests/check_issuer.py
sh tests/verify-edition.sh --candidate "$out/reports"
```

Run the final two commands individually. Expect exit 2 without the registry
and authenticated signing inputs. Next for #18, the internal issuer supplies
the four public inputs per [candidate signing](release-gates/candidate-signing.md).
Verify those deliveries independently and run the candidate again in a fresh
directory. Preserve old reports. No hosted CI or deployment occurred.

### 2026-12-24 · #18 / #19 · Internal candidate issuer I50–I57

**Local implementation complete. Issuance and publication remain blocked.**
Based on 3947865, I50–52 introduced a pinned public policy, an explicit
Unix signing adapter and offline preparation of the existing five-line
0.6.2 message. The [operator guide](release-gates/internal-issuer.md)
covers the four `cmd/tessora-issuer` commands, custody, authorization,
observability, rotation and the policy-aware `tests/verify-internal.sh`.
The policy and key require separate authentication. Neither a proposal
nor a signature authorizes deployment.

Claude reviewed the visible Orca work in I53, I54, I56 and I57. The
coordinator recorded the static findings separately from executed tests.
I55 restricted socket ownership, permissions, symlinks and replacement.
Follow-ups added independent public bindings on all three checks, a local
checkout restriction, policy rechecks, audit for failures including a
closed stdout pipe and an offline Go build in the internal wrapper. After I57 the wrapper also clears inherited GOPRIVATE and GONOPROXY settings.
The approval channel must retire old pins. Local verification cannot
detect replay of a matching still-valid document and stale pin.

Measured on macOS arm64 with Go 1.25.3, modules, formatting, vet and the
offline verifier passed. The clean-environment Go race run recorded
212 passed, 107 skipped and zero failed test events, including subtests.
Python discovery passed 67 tests. With the consolidated parent and its
spec, 20 focused tests and 22 overlapping verifier tests passed without
skips. The supported API profile matched 43/43. Linux and Windows amd64
CLI cross-builds passed. Neither platform was run. Signing requires Unix.

The round trip used a disposable in-memory Ed25519 key and synthetic trust
derived from public fixtures. It covered CLI issuance, independent verifier
compatibility, denied key and digest mismatches, revoked policy during
signing, broken delivery and no ambient agent access. Wrapper probes used
test doubles. Without credentials the internal gate, registry precheck and
real candidate signature suite exited 2. The signature report retained
`independent_trust_required` and `releaseEligible=false`.

Reproduce after provisioning only the 0.6.1 spec and ZIP as above.

```sh
unset SSH_AUTH_SOCK SSH_AGENT_PID TESSORA_TRUST TESSORA_TRUST_SHA256
unset TESSORA_ISSUER_POLICY TESSORA_ISSUER_POLICY_SHA256 TESSORA_ISSUER_KEY TESSORA_ATTESTATION
unset TESSORA_PARENT TESSORA_BASELINE TESSORA_SCHEDULE_CORRECTION
unset GOPRIVATE GONOPROXY
export GOPROXY=off GOTOOLCHAIN=local GOWORK=off GOENV=off
out=$(mktemp -d) || exit 3
go mod verify
go vet ./...
(env -u TESSORA_VERIFY_ROOT -u TESSORA_ARCHIVE go test -race -count=1 ./...)
go test -race -count=1 -v ./internal/issuer ./cmd/tessora-issuer ./internal/verify -run 'Issuer|Issuance|Enroll|Agent|Policy|CandidateSignature'
go test -race -count=1 -v ./internal/verify -run 'TestCandidate|TestTrustInput|TestReadIssuer|TestIssu|TestPrepareIssuance'
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
for suite in tests tests/matrix tests/staging sdk/python; do
  uv run --offline --no-project --with-requirements tests/requirements.txt python -B -m unittest discover -s "$suite"
done
python3 -B tests/parity.py --profile legacy-supported-v2
go build -o "$out/tessora" ./cmd/tessora
"$out/tessora" verify signatures --root "$TESSORA_VERIFY_ROOT" --candidate profiles/edition-0.6.2 --report "$out/signatures.json"
sh tests/verify-internal.sh "$out/new-reports"
```

Run the last two commands separately and expect exit 2. Next for #18,
the custodian and independent approver must establish the current registry,
key and policy before an authorized signing ceremony. Then repeat the
internal seven-suite gate on a provisioned host. No real agent, production
key, service rerun, hosted CI, deployment or release was used for this slice.

### 2026-12-24 · #18 / #19 · Internal issuer provisioning I58–I64

**Issuer 01 provisioned on this Mac. Independent approval and candidate
signing remain blocked.** See the [public enrollment index](release-gates/issuer-enrollment-0.6.2.md)
and [custody instructions](release-gates/internal-issuer.md). The owner
selected local macOS Keychain isolation and retained independent approval.
I58 and I59 covered public enrollment and legacy trust. I60 and I61 evaluated
a separate SSH account prototype, superseded before adoption. I62–I64
covered Keychain custody, documentation and Claude's static cross-review.
The coordinator recorded those reviews separately from executed checks.

On macOS arm64 a cgo build added one dedicated item to the user's default
Keychain through an add-only operation with an empty trusted-app list.
The generated public metadata matched both readbacks. The enrollment
index records the provisioning executable and public fingerprints.
A separate `keychain-check` compares the expected key to the local
metadata and then the derived public key. No secret file was exported.
This is software custody. Restrict all access prompts to the reviewed
binary and to one request at a time.

Orca's separate candidate run on 8301c71 returned 2. Contracts, schemas,
histories, database, authority and integration passed. Signatures returned
`independent_trust_required`. All seven report references matched the raw
evidence hashes. This was the unsigned diagnostic run. The policy-aware
wrapper stopped before suite execution. The missing 23-binding registry,
its separately authenticated SHA-256 and independent approval for the
issuer key and current policy remain prerequisites. Retain that run
separately from any later signed run.

The final Keychain slice passed the module check, vet, formatting, offline
bundle, 67 Python tests and Go race checks (215 passed and 107 skipped test
events). The targeted issuer and verifier runs passed 20 and 22 overlapping
tests with the parent ZIP and spec. Three Keychain tests exercised the CLI
boundary and an in-memory store, including collisions, refused reads, a
different valid public key with zero secret reads, seed mismatch and a
synthetic signature. Linux and Windows CLI cross-builds passed with native
Keychain access unavailable. No production signature was requested.

Reproduce from the same checkout, with the parent inputs set as in I50–I57.
Never invoke the create command for an existing issuer.

```sh
unset SSH_AUTH_SOCK SSH_AGENT_PID GOPRIVATE GONOPROXY
export GOPROXY=off GOWORK=off GOTOOLCHAIN=local GOENV=off
go test -race -count=1 -run Keychain -v ./internal/issuer ./cmd/tessora-issuer
go test -race -count=1 -run 'Issuer|Issuance|Enroll|Agent|Policy|CandidateSignature' ./internal/issuer ./cmd/tessora-issuer ./internal/verify
go vet ./...
env -u TESSORA_VERIFY_ROOT -u TESSORA_ARCHIVE go test -race -count=1 ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
```

For #18, obtain fresh authenticated deliveries, complete the witnessed
local control check, obtain independent enrollment approval and then
perform the approved signing and verification procedure. No merge,
publication or deployment occurred.

### 2026-12-24 · #18 / #19 · Issuer 01 local control follow-up

The [issuer index](release-gates/issuer-enrollment-0.6.2.md) records the
completion of the original Keychain request. Its two public audit events
show the transition from pending to `local_key_match_only` (exit 0).
The raw public key, OpenSSH fingerprint, provisioning binary and all seven
original report references matched the existing records. No new key,
signature or service run was produced. No interface changed.

From the completed evidence directory run `shasum -a 256 -c SHA256SUMS`
and `python3 -B check_reports.py`. Expect the latter to return 2 with
six passing suites and signatures blocked. The registry preflight still
returned 2. Next obtain the original independently maintained 23 public
bindings and authenticated digest, then finish independent witnessing
and policy approval before signing. Keep publication closed.

### 2026-12-24 · #18 / #19 · 0.6.3 fixture reissue I66–I71

[ADR 004](release-gates/ADR-004-fixture-reissue.md) records the new
candidate inputs, signing scope, replay controls, reproduction and rollback.
The new directory, CLI selection and wrapper flag --edition-063 keep the
0.6.2 path intact. Two local builds produced identical ZIP bytes. The
registry originated in the same generation run as the detached fixtures.
Its independent authorization remains pending.

Local verification on the integration checkout based on dfd587bc:

- go vet ./... and go test -race -count=1 -json ./... exited 0. The latter
  emitted 221 passing and 109 skipped test events including subtests.
  With the expanded specification and ZIP supplied, go test -race -count=1
  -v ./internal/verify -run 'TestReissue|Test.*063|TestCandidate|TestIssuer|TestPrepareIssuance|TestReadIssuer'
  passed 19 top-level tests without skips before the final offline pin test.
  Do not add overlapping counts. The offline verifier and 40 Python tests
  passed. Reproduce with python -B tests/verify.py and python -B -m
  unittest discover -s tests using tests/requirements.txt.
- Local seven-suite run with the proposed registry and public key, no
  attestation, exited 2. Contracts, schemas, histories, database, authority
  and integration passed, including runtime route parity. Signatures
  blocked at candidate_signature_required after 52 fixture checks, 23
  bindings and 156 mutation checks. Legacy identity remains unverified.
  All seven reports passed schema and evidence digest validation.
  The internal wrapper stopped before suites with exit 2 as required.
- The visible Claude session reviewed code and documentation twice.
  Read-only feedback led to explicit registry provenance, usage text and
  an always-on signing input digest check on both sides. Agy reviewed the
  progress brief and OpenCode checked the summary counts. No reviewer
  granted issuer authority.

Next obtain independent approval for this exact issuer, registry, policy
and validity interval. Sign through Keychain only after confirmation and
run verify-internal.sh --edition-063 against a new evidence directory.
A signer's approval and a release decision remain separate. No publication.

### 2026-12-25 · #18 / #19 · 0.6.3 internal attestation

Tested local commit `f53d038f2da4bf30a4fdb14eda5e4d06e8389a30` on macOS arm64.
The owner approved the internal candidate and responded affirmatively
to the independent checks question in Orca. This is an owner record,
not separate third-party certification. Approval details and custody
records stay outside the checkout. No public release was authorized.

One Keychain signing request returned a verified detached signature.
The signed message digest is
`29f18004e0808d2b9a2b7e5f9d6b9fcf6f3baa061d10f22ca63cca54c92bcc95`.
OpenSSL independently verified the five-line message. The reviewed
0.6.3 delta ZIP was rebuilt byte for byte. The signature binds the
descriptor, direct parent and registry under ADR 004, not the executable
or subsequent evidence.

The [policy-aware run](release-gates/Verification.md#063-internal-candidate)
started at 2026-12-24T17:02:22Z and ended at 2026-12-24T17:10:38Z.
Both policy checks passed and the wrapper exited 0. All seven report
schemas and evidence hashes matched. The previous unsigned diagnostic
is preserved. No runtime or interface changed in this documentation update.

| Suite | Result | Evidence SHA-256 |
|---|---|---|
| contracts | PASS | `dc30e13964cb88e8d2517b7b55e59f26697944a65f1609399e0a730f5ac845fe` |
| schemas | PASS | `6f5f8fd76f4b321f28aec7338fae58036701d882b0fa1486f9b9bf0b98e4b0a8` |
| signatures | PASS | `d19da689fc213bd81eb17b6bdce94dc06046808ae3f55c1ce4ad2dc975270800` |
| histories | PASS | `b3e13c4d21ab7d7d16ff0857f58cfca4755e3d4cd3d1334899dccbc0c8d3c179` |
| database | PASS | `e194058e5345737b08373136f8a0b9e9bf0248318905a1a9f09e8cae5908caff` |
| authority | PASS | `091921fa6ae0d8d7ee532725c9f9e33d61e084915fca2acbda912a59801e3009` |
| integration | PASS | `53d629560648787d47102af9f08629179cb7d0b76e5af344f845e36c58ae8059` |

The fixture suite verified 52 reissued samples against 23 public
bindings and rejected 156 mutations. Legacy issuer identity remains
unverified. The candidate replay matched 19 simulations while preserving
the parent failure at event 11. Three Bridge observations and two scripted
projections are separate. The supported API profile matched 43/43.
The original contract still records 43/44. The integration run included
TestRouteParity. No hosted CI, production rollout or legacy trust upgrade
is implied. Next review the delivery separately before any publication
decision. New policy checks after expiry require renewed authorization.

## #18 / #19 · 0.6.4 local integration, 2026-12-25

Tested `59fd35e0d826670c1e2ea6a9ce41a0182919f2f6` after the local
main / PR-stack merge 7cc6702. [Review, migration and full reproduction](stabilization/integration-0.6.4.md)
cover all 18 first-side commits and the follow-up fixes. No wire route
changed. Apply migration 012 before the new scheduler. Broken pins
retire waits atomically. A missing reader leaves an intact wait resumable.
The simulated ERP rejects mismatched receipt kinds and malformed tokens.
Studio discards out-of-order inspection results across execution, draft
and access changes.

Run `sh tests/integration.sh -v` with local Chrome and cached test
services. The service harness passed 203 top-level tests with 41 skipped
and no failures. Separate restore, migration, T35 smoke, race, vet,
Python and offline checks passed within their stated scopes. The archive
supplement passed 56 and skipped the old signing request without v0.5.5.
The existing signed 0.6.3 profile passed seven suites and both policy
checks on this source. No new signature or release. Legacy API 43/44
and historical event 11 remain strict failures. Hosted CI, sustained
load and cross-host R03 remain open. Next scope the maintenance version
pilot separately from publication.

## #13 / #16 · Workflow versions 0.7.0 · 2026-12-25

Local pilot on 715c7bd. The tested source is
`800a70c37812fd600208d64cd5fb5004dd5e1661`. See the
[decision, commands, upgrade and rollback](stabilization/workflow-0.7.0.md).
Migration 013 adds append-only scoped snapshots. The optional
`workflowVersions` operation serves list, read, save, restore and copy.
The existing publisher still resolves locks. No run is repointed.

Before implementation, TestVersionWire rejected the save command.
TestUpgrade reproduced SQLSTATE 42501 on 012 with the original rehearsal
role. The staging fixture now supplies timer ownership and scoped draft
references. The non-superuser job passed twice on the same database,
preserving the preexisting draft and outbox record without inventing history.
This does not establish privileges on a managed deployment.

Claude reviewed 47b184f, 9310b62 and 800a70c in the same Orca session.
The reviews were static. The follow-ups retain authorized edits on a
registry refusal, recheck restore receipts, and let a compatible pack
copy newer applied edits or restore a selected snapshot. Cross-pack
history stays hidden. The maintenance test kept an earlier run active
while publishing another definition, checked both release IDs, and
observed the added step only in the new run. Chrome exercised comparison,
reversed responses, cancel, double submit, upgrade copy and loss of access.

| Check on 800a70c | Observed result |
|---|---|
| Compose config, build, vet, offline verifier | Passed |
| Go race without service inputs | 133 passed, 116 skipped |
| Python discovery across four directories | 75 passed |
| Service harness with race, PostgreSQL 16, JetStream, SeaweedFS and Chrome | 208 passed, 41 skipped, 0 failed |
| Separate isolated restore | 3 passed |
| Supported API / original strict API | 43/43 passed / 43/44 failed as before, resolveIncident absent |

Counts are top-level tests per run and overlap. The final service command
included `-timeout 3m`. On intermediate 9310b62, 30 tests returned 503
during fixture uploads. All 30 passed on 800a70c in a new environment.
The cause of the earlier failures remains unconfirmed. The archive,
signing, M2, load and helper skips provide no new release evidence.
The pack-upgrade fixture uses the same compiler under another version.
No live identity provider, real pack downgrade, production deploy,
hosted CI, Figma comparison, signing or public release was performed.

Next under #17 and #14, validate a real pack upgrade and rollback, review
keyboard and screen-reader behavior, and rehearse handling a permanently
incompatible reader. Keep cross-host recovery under #15 separate.

## 0.8.0 · #14 and #17 · Managed domain pack editions

Local integration from 7cf9a75 through b71c149. See the
[operating decision, rollback procedure and reproduction](stabilization/packs-0.8.0.md).
Migration 014 is required for all updated readers. Management starts disabled.
The optional managePacks endpoint and Studio panel let a scoped admin inspect,
schedule and cancel a change. Host startup revalidates the exact edition before
activation. Workflow releases and native service records use their own digest
rules. Copy retries recheck the current source and authorization.

Agy proposed acceptance cases in W15. Claude's static review W16 found
invalid Compose syntax and rejection of legitimate native service records on
78ea4a3. W17 confirmed both fixes on b71c149 without running the tests.
The integration checks below were run separately by Commander.

| Local check on b71c149 | Result |
|---|---|
| Compose config, build, vet, offline verifier, 1.1 inspection CLI | Passed |
| Go race without service inputs | 134 passed, 119 skipped, 0 failed |
| Python discovery in four directories | 40 + 13 + 20 + 2 passed |
| Service harness with race, PostgreSQL 16, JetStream, SeaweedFS and Chrome | 212 passed, 41 skipped, 0 failed |
| Isolated restore | 3 passed |
| Default M1 deployment | Initial run and two restarts preserved one completion and a single expired attempt |
| Legacy supported / strict API | 43/43 passed / 43/44 failed, resolveIncident absent |

Counts overlap. Skips include M2, signing, archives, load and subprocess
helpers. No signing or release claim follows from these checks.
TestUpgrade checked the scoped migration role twice. TestPackLifecycle
exercised two real compiler editions via the startup function in one test
process, an intervening publish, a retired release with a simulated incident,
downgrade, and denial of a copy receipt after revocation. TestPackNativeEffect
checked the fixture order before any provider submission. TestPinnedReaderHandoff
kept the wait across five extra retry periods, with one event and one alert.
The M1 restart drill used the default unmanaged configuration.

TestPackBrowser used an exact 320 CSS pixel test frame because headless Chrome
clamped its outer window to 500. A separate temporary Go test overlay exercised
the unmodified Studio page at 320 CSS pixels with Chrome keyboard input, a
synthetic admin session and PostgreSQL. Tab, Enter, schedule, cancellation,
Escape, focus return, dialog name and status role passed. The supplementary
harness is in the local evidence bundle. No screen-reader speech, visual
Figma comparison, live OIDC, mixed-host deployment or historical customer
database was checked.

Next under #14 and #17, rehearse the managed switch on separate hosts
with the actual identity provider and verify VoiceOver announcements.
Keep cross-host disaster recovery under #15 and release authorization separate.

### #14 / #17 · Managed switch, OIDC and assistive technology · 2026-12-26

**Partial acceptance** on local b7cb32494af853e577ae8d0e71ea2b2a0e2c54e9.
[Reproduction and boundaries](stabilization/managed-rollout.md).
Studio now exposes a skip link, clears CSRF on sign-out and moves focus to
a visible control after denial. There is no new production API or migration.

With the Chrome executable configured, python3 -Bu tests/managed/run.py
passed with Dex over HTTPS, PostgreSQL 16 and a native Mac plus one Linux
VM on the same computer. The first login trial stalled at Dex. The test
now sets bcrypt cost 11 explicitly. Designer 403, role-change 401, fresh
admin session, callback replay 401, bad CSRF 403, wrong namespace path 404
and revocation 401 were exercised. The wrong path checks routing only.
The maintenance 1.0.0 to 1.1.0 to 1.0.0 cycle recorded five events and
four completed runs against one release. Each stale instance failed
readiness (503) and management status and staging (409). Separate processes
using the stale builds and configuration returned conflicts for Start and
Tick. No in-flight timer, worker fleet or full cmd/server deployment was
exercised across the switch.

go vet ./..., tests/verify.py and legacy-supported-v2 43/43 passed.
The historical strict check remains 43/44, exit 1 on resolveIncident.
sh tests/integration.sh -timeout 4m -v ran with race detection, PostgreSQL,
JetStream, SeaweedFS and Chrome. Top-level tests counted 212 passes,
41 skips and zero failures. TestUpgrade, TestOIDC, TestPackBrowser,
TestStudioBrowser, TestPackLifecycle, TestPackNativeEffect, TestRouteParity
and TestPinnedReaderHandoff passed. Dedicated suites and missing archive
inputs remain separate. Local logs (SHA-256) follow.

- Managed switch: 97f178598dae5db3c6e0cf9d4246c5d3c38e7ab044ef5c9b76f95405d42681db
- Service run: 42bb63e2b86b6472e7b8a2953539d2bb573d58dddeab2a98894d600c9c17d199

Agy identified acceptance risks. Claude reviewed 4c819ea, d9b377f and
b7cb324 statically. W19 led to real release executions, a designer check
and current-revision fence probes. W20 led to stale Start and Tick probes.
W21 found no blocking issue in those changes. No reviewer ran the tests.

Next for #14 and #17, complete Safari VoiceOver speech checks with the
isolated fixture and repeat on independent physical hosts once SSH access
is available. Seven fixture HTTP checks passed. No speech was captured.
Keep #15 fault isolation, external identity deployment and release approval
separate.

### #14 / #17 · W23 · In-flight workflow handoff · 2026-12-26

Backend workflow continuity takes priority. The earlier browser and speech
follow-ups are deferred. The SSH login issue above was resolved and retested.
This is a test-only addition with no new platform API or migration.

Tested local commit 0248e00772ad999c3a5e3241d6621c44427cc03f. Follow the
[reproduction instructions](../tests/handoff/README.md) and run
`python3 -Bu tests/handoff/run.py --host "$TEST_SSH_TARGET" --identity "$TEST_IDENTITY_FILE" --hosts "$TEST_KNOWN_HOSTS"`.
The two physical Macs identified themselves separately as Mac16,8
(macOS 27.2.1) and Mac14,3 (macOS 15.6.1). SSH authenticated by public key
with a pinned host key. A and B ran matching native test executables
against one temporary PostgreSQL 16.16 on B over verified TLS. The runtime
role had neither superuser privileges nor RLS bypass. Fixture administration
used a separate local database administrator.

Observed 03:52:34–03:52:52 UTC, exit 0. A started a parent on maintenance
1.0.0 and claimed the child task. B activated 1.1.0 before result delivery.
Start, Apply, Tick, Expire and CheckPack on A returned conflicts both before
and after the child completed. The latter probe had a ready child barrier.
B accepted the result, replayed the receipt, quarantined one changed payload
under the same key and rejected a fresh key after completion. Two Tick calls
on B produced one parent timer event. Replaying in a new process and
returning to 1.0.0 on A left 12 history rows, two completed runs, one
successful attempt and zero incidents. B then failed the same five probes.
The parent, release and digest remained stable across all nine observations.
A separate SSH check at 03:54:53 UTC counted zero matching containers and
zero owned tessora-* temporary directories on B.

- Driver SHA-256 `a42f5537e58217c9e827d45b945019892e0db39055956c20befb8e4fc1437eb1`
- Nine-phase log SHA-256 `1930920d42f6e5556e5245533d68902361262f15bff691df19390539f3daeabe`
- Service log SHA-256 `1e15403049dfe1b4865dfa292aff08f075538505525e95dcbece8f26ae1363f4`

`go vet ./...`, `go test -race -count=1 ./...`, `uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py`
and Ruff on tests/handoff passed. Separately, `sh tests/integration.sh -timeout 4m -v`
with TESSORA_TEST_CHROME unset ran locally with PostgreSQL, JetStream and
SeaweedFS under race detection. Top-level counts were 209 passed, 44 skipped
and zero failed. TestPackLifecycle, TestPinnedReaderHandoff, TestProviderCommitCrash,
TestLateDispatchAfterRecoveryFence, TestOIDC and TestRouteParity passed.
Skips include child-only entries, browser checks, separate service suites and
missing edition inputs. They do not count as passes.

Claude independently reviewed the diff and Store call paths in the existing
Orca tab and found no blocking issue. This was a static review. As noted by
the reviewer, STALE_LEASE here follows a terminal child, so it does not test
the stale attempt check on a running child. The phases are serialized across
hosts. Overlap of the two local Tick calls is not established. A forced
termination may require manual cleanup. Sessions and worker results were
synthetic. The two-host run did not exercise live workers, JetStream, external
effects, OIDC, cmd/server or database failover. No release approval.

Next under #14 and #17, expire a live lease during cutover and reject a
late result while the replacement attempt is running. Exercise real worker
and broker redelivery across hosts. Keep database failover under #15.

### #14 / #17 · K04 / K05 · W24–W27 · Workflow recovery · 2026-12-26

Tested local commit f047cf8ddf8c0cf5d87cf4d09fcf6c0b5afa72c5. The initial
managed startup test reproduced REVISION_CONFLICT during broker setup
and a 409 on a fenced claim. In `aa47419`, Broker.SetupHost now adopts
before rebuilding. NextResult checks the local reader before fetching
one result. RunResults retries after a failure and Receive preserves
the application error on NAK. A fenced worker claim or renewal gets a
retryable 503. The SDK treats only STALE_LEASE and KEY_REUSED as final
409 dispositions. In `9c32f07` both worker entry points use RunWhenReady
before pulls and the lab server checks the RESULTS durable on readiness.
Worker.Run retains its original API. No new migration or payload shape.
See the [operating notes](stabilization/packs-0.8.0.md#in-flight-pure-tasks-during-a-switch).

Follow the [two-Mac setup](../tests/handoff/README.md#real-jetstream-and-lease-expiry).
Run the following once with --broker and separately without it.

```sh
GOWORK=off GOPROXY=off GOTOOLCHAIN=local python3 -Bu tests/handoff/run.py \
  --broker --host "$TEST_SSH_TARGET" --identity "$TEST_IDENTITY_FILE" --hosts "$TEST_KNOWN_HOSTS"
```

04:44:40–04:46:15 UTC, exit 0. Both Macs ran the same test driver.
The broker drill used real JetStream and PostgreSQL 16.16 on B, the
worker SDK in separate processes and production HTTP claim handlers.
The two workers used separate sessions for one logical echo principal.
No worker was given database credentials.

1. A exited with 73 after PubAck. Before republishing, its replacement
   found WORK sequence 1 and matched the ID, subject and envelope against
   the owned, unmarked outbox row. The first worker claimed epoch 1.
   Exit 74 left its result unconsumed.
2. After B activated maintenance 1.1.0, a 61-second wait let the real
   lease expire. The task stayed queued across two refused readiness
   probes on A. Routing a successful readiness probe and the next claim
   to different readers in one HTTP harness produced 503 with Retry-After.
   History stayed at eight rows. B received WORK sequence 2 on consumer
   delivery 3 within the 25-second process deadline. Redelivery before
   the 90-second ACK deadline supports the retry inference. We did not capture the NAK on the wire.
3. With epoch 2 running, epoch 1 could neither renew nor write an output.
   Its late result left one stale inbox record and history stayed at nine.
   B exited with 75 after committing epoch 2, before DoubleAck. A restarted
   with the compatible reader and acknowledged the second delivery of
   RESULTS sequence 2. ACK floor 2, zero pending, one winning output,
   11 history rows before and after redelivery. Only the test result
   consumer used a shortened ACK deadline for this fault.
4. One timer fired. Both runs completed with 15 history rows, zero
   incidents and no additional transition on rollback to 1.0.0.

04:46:15–04:46:28 UTC, exit 0. The separate Store drill with synthetic
worker results again finished with 12 history rows. At 04:46:40 UTC a
separate SSH check counted zero matching PG and NATS containers and
zero owned tessora-* temporary directories on B.

- Driver SHA-256 `4701996a0b1fcec40f2eac365b5a5b957b7e15a801341ba6b9925e5fa0cbced5`
- Broker log SHA-256 `cb08d74c082fc42e6478110ec73f634bdd3a5d9d98a9028185e0af091c6f5648`
- Store log SHA-256 `0a4e47f68f15185acc417efcf273450d418984adb5b2dd62ec672b88c7a49066`

`go vet ./...`, `go test -race -count=1 ./...`, `uvx --offline ruff check --no-cache tests/handoff`
and `uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py`
passed. `python3 -B tests/parity.py --profile legacy-supported-v2` passed
43/43. Historical 1.0.0 still fails 43/44 on resolveIncident, exit 1
or exit 0 with --known per ADR 002.

A first service run on `9c32f07` failed with upload 503s and a stopped
local Docker engine. After restarting OrbStack, a temporary variant
using tmpfs for both PG and SeaweedFS passed. The unmodified command
`GOFLAGS=-p=2 sh tests/integration.sh -timeout 4m -v` with TESSORA_TEST_CHROME
unset then passed on `f047cf8` at 04:47:05–04:48:05 UTC. Both runs used
PostgreSQL, JetStream and SeaweedFS with race detection. Each had 211
top-level passes, 44 skips and no failures. TestManagedBrokerStartup,
TestLateDispatchAfterRecoveryFence, TestRouteParity and T36–38 passed.
Child entry points, browser tests, separate service profiles and edition
inputs account for skips. Standard service log SHA-256
`2ab755bd510d53a696c0ece348da3baa34a758fd6a1135ebcac8ee4151aa018d`.

Agy identified the three fault scenarios. Claude statically reviewed
`aa47419`, `9c32f07` and `f047cf8` in the existing Orca tab with no
blocking findings. The last diff adds the post-PubAck row check and
readiness/claim routing change. The two-host phases are serialized.
This exercises test processes with controlled exits and a pure task.
Neither cmd/server nor cmd/worker ran as a deployed service. No real
load balancer, power loss, external write, database or broker failover
was exercised. A prolonged outage may exhaust the delivery budget.
No release approval.

Next under #14 / #17, race two schedulers for RESULTS during a cutover
and accept an unexpired lease through the new host with real workers.
Keep database failover under #15.

### #14 / #17 / #15 · K04, K05 and R03 · W28–W31 · 2026-12-26

Tested local 9a5c8bd96f20559e3b19c3e7ed1691c115e92b86. Server and
control now require a writable PostgreSQL connection. Store.CheckPack
rechecks server recovery and session read-only state inside its scoped
transaction, which gates readiness and NextResult. Broker.StreamReplicas
and the lab TESSORA_JETSTREAM_REPLICAS option allow R1 or R3. Provisioning
refuses incompatible streams. Review the [existing WORK volume instructions](stabilization/packs-0.8.0.md#scheduler-and-storage-cutover)
before upgrading. No wire, database schema or external effect changes.

During development the default base backup checkpoint missed the fixture
deadline. The physical backup now requests a fast checkpoint. A single
status request could consume the full election window. Quorum probes now
have individual timeouts. On c46122e, a cold three-node startup returned
JetStream placement error 10005. The final broker retries only R3 stream
creation on this code for at most eight seconds per stream. TestPlacementRetry
injects the API error and checks cancellation, single-replica refusal and
stopping on an incompatible stream. No application operation is retried
by this change. Other cluster errors can still stop startup.

Follow the [HA reproduction](../tests/handoff/README.md#concurrent-schedulers-with-database-and-broker-failover)
on two dedicated Macs. Run the following three times, once with --ha,
once replacing it with --broker and once omitting the mode flag.

```sh
GOWORK=off GOPROXY=off GOTOOLCHAIN=local python3 -Bu tests/handoff/run.py \
  --ha --host "$TEST_SSH_TARGET" --identity "$TEST_IDENTITY_FILE" --hosts "$TEST_KNOWN_HOSTS"
```

The HA run used a native SDK echo worker on A and two scheduler drivers
on A and B. B hosted PostgreSQL 16.16 physical streaming replication and
three JetStream nodes on an isolated Docker network. All worker sessions
were ephemeral. The fixture administrator held the test row lock and
observed SQL. Application operations used a non-superuser without RLS bypass.

- Existing R3 streams rejected setup with one replica. Both the physical
  standby and a read-only primary session rejected readiness and result
  consumption. The pending result survived a reader switch from maintenance
  1.0.0 to 1.1.0 without changing the run, release, digest or attempt.
- After remote_apply synchronization, the controller verified replay
  through 0/3013E98, killed the old primary, confirmed it stopped, checked
  replay again and promoted the standby. It killed RESULTS leader js2
  and observed js1 with a current stream and durable consumer quorum.
  The measured combined interval was 5.455 s through renewal and state
  checks. This timing applies only to this drill.
- Under the new reader, Store.Renew extended epoch 1. A same-key retry
  returned the same expiry. Both renewal and application finished within
  the original 60 seconds. The renewal was a Store call. It did not
  exercise the SDK renewal loop or require the extension to finish.
- A fixture row lock held B after it reserved the inbox. On the shared
  durable, A received the same sequence 1 on delivery 2 after the four-second
  test ACK deadline. PostgreSQL pg_blocking_pids confirmed A waited on B's
  inbox insert while B waited on the gate. Both handlers acknowledged the
  result. ACK floor 1, no pending delivery, one attempt, one successful
  receipt, one epoch-1 output, one timer and zero incidents. History went
  from 6 to 8 to 12 rows. Both runs completed.

Measured 08:28:19–08:30:28 UTC on 2026-12-26, all three commands
exited 0. The separate expired lease drill again finished with 15 history
rows, one late receipt and one winning epoch-2 output. The synthetic
Store handoff ended with 12 history rows. An independent SSH check on B
at 08:30:39 UTC found zero matching containers, drill networks or owned
temporary directories.

`go vet ./...`, `go test -race -count=1 ./...`, `uvx --offline ruff check --no-cache tests/handoff`
and `uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py`
passed. `python3 -B tests/parity.py --profile legacy-supported-v2` passed
43/43. Historical 1.0.0 remains 43/44 with resolveIncident absent, exit 1
or exit 0 with --known per ADR 002. With TESSORA_TEST_CHROME unset,
`GOFLAGS=-p=5 sh tests/integration.sh -timeout 4m -v` ran PostgreSQL,
JetStream and SeaweedFS locally under race detection. 213 top-level tests
passed, 44 skipped and none failed. Skips include child entry points,
browsers, other service profiles and missing edition inputs.

- Driver SHA-256 `217a98634c995005d838165d781338baa808398e61791c6d06411493f3e180a2`
- HA SHA-256 `4b60d98986ef06ebc762850aef8a8b8a76c3e444b76e4fad7dbcaaf086d7db6e`
- Broker SHA-256 `befbc79d501998db21963955a94bdde7a4bb562a9e0b0ff52ea9a37637f60fd8`
- Store SHA-256 `8791fb0c9df3707c5c94662bd4843a1454de4c6ff01f8f0de675482672b6abbe`
- Service SHA-256 `7e8a0f59c88244242301b98d4f6c85873234d3dc765a343f9f78e94a8ac11f06`

Orca W28 lost its worker process association. Commander completed the
scenario design and implementation. Claude completed three static reviews
on the original tab at 8d9f108, c46122e and 9a5c8bd with no blocking
findings. The tests used new driver processes across phases and a
controller-directed endpoint change. These are real database and broker
process failures on one data host. Independent data-host loss, network
partition fencing, long-lived service reconnection and production
orchestration remain unverified. No release approval.

Next under #15 / R03, exercise separate data failure domains, sustained
clients during promotion, and the no-eligible-primary case. Keep ambiguous
external writes fenced throughout.

### #15 / R03 · K04, K05 · W32–W34 · 2026-12-26

Controlled loss of the minority data host passed twice at
`f6be8d16c2c061c328f47f2abd82ddbc4f599805` on the local integration
branch. The first change was 3ffa2a1. The follow-up fixes the NATS
reconnect buffer and requires an explicit pgx read-only refusal. The
driver SHA-256 was `0873772ab27f60105898a982446195bb598306cee593964c2744150142e962b2`.

- cmd/control and staging workers support separate broker seeds. Control
  roles also accept two PostgreSQL candidates with the original mTLS
  service identity. See [operations](r03-operations.md#staging-cell-endpoint-failover).
  Broker.Ready checks the WORK, RESULTS and result durable majority in R3.
  The lab service and worker share the reconnect policy. No schema change.
- In a disconnected dialer test, nats.go v1.47.0 accepted a publish
  with ReconnectBufSize(0), which selects its 8 MiB default. At -1 the
  same counterexample returns ErrReconnectBufExceeded. This is an offline
  negative test. The real minority test also requires a positive canary
  ACK before the final voter is stopped.
- The split exercise uses a single scheduler process and a distinct echo
  SDK worker on A. PostgreSQL 16 physical streaming and JetStream
  replication cross the two Macs. B hosts the original writer and js3.
  A hosts the standby, js1 and js2. No new credentials reach the worker
  during recovery. The two runs started at 10:03:21 and 10:05:08 UTC.
  On both, B confirmed both test containers stopped and ports closed.
  A refused a read-write connection until promotion and matched the
  original 20-field snapshot at WAL lower bounds 0/3013508 and 0/308B490.
  RESULTS leadership moved from js3 to js1. Each process reconnected once.
  Both the pending and the new workflow completed with two epoch-1 outputs,
  two timers, 24 history records, zero incidents and ACK floor 2. From the
  stop request through both completions and a confirmed canary publish,
  elapsed times were 6.763 s and 9.015 s. With js2 also down, js1 alone
  failed readiness and did not acknowledge the bounded probe.
- During development a pre-adoption probe, initial R3 timeout and a
  pre-cutover worker wait failed. The wait left a worker which was stopped.
  The runner now verifies placement on an isolated stream and cleans up
  the driver's process group on failure. Only the final runs count.
- The separate --ha regression passed with a live renewal, RESULTS js2
  to js3 and 5.568 s through renewal. Two competing schedulers produced
  one output and one timer for two deliveries. Its data processes all ran
  on B. This timing is for a different interval.

Reproduce with [the two-host prerequisites](../tests/handoff/README.md#split-data-hosts-and-persistent-clients)
and these commands. Keep the credential paths and test channels private.

```sh
export GOWORK=off GOPROXY=off GOTOOLCHAIN=local GOENV=off
unset GONOPROXY GOPRIVATE TESSORA_TEST_CHROME
set -- --host "$TEST_SSH_TARGET" --identity "$TEST_IDENTITY_FILE" --hosts "$TEST_KNOWN_HOSTS"
python3 -B tests/handoff/test_hosts.py
python3 -Bu tests/handoff/hosts.py "$@"
python3 -Bu tests/handoff/run.py --ha "$@"
python3 -Bu tests/handoff/run.py --broker "$@"
uvx --offline ruff check --no-cache tests/handoff
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
go vet ./...
go test -race -count=1 ./...
GOFLAGS=-p=5 sh tests/integration.sh -timeout 4m -v
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/parity.py --known
python3 -B tests/parity.py
```

Ruff, offline verification, vet, race and supported parity (43/43)
passed. Historical strict parity still exits 1 at 43/44 for the absent
resolveIncident. --known reports the same gap and exits 0 under ADR 002.
The PostgreSQL, JetStream and SeaweedFS run passed 216 top-level tests
with 44 skipped and zero failures. Skips include browser, other service
profiles, child entry points and external edition inputs.

The --broker regression recovered an expired epoch, rejected its late
result and acknowledged the redelivered commit with a single output.
At 10:06:52 UTC independent checks on both Macs found no labelled
containers, HA networks or owned split/code/HA directories. No driver
or local nats-server remained on A.

Local evidence SHA-256 values

    ac202c8bd8d19d0a5581855ad2127020a724130109518371bbc4a9829d868030  w34-hosts.log
    230bfbd9f618f9b14b34ec08f7fc6d94fffdd68648ecfd63cf133969394147ee  w34-repeat.log
    e9f4ff7e955edd0b2275366efc7c9fef61f52794f7b29907ea8f3e350170acc0  w34-broker.log
    5eb38071bc945ada04d2e91e10f426d907f4b79ab7de4392b0ab2ae212784b01  w34-ha.log
    85a4a332d883896ce7337f44be6c70b944cafcd342ea34b886e039cc5b1a6f1c  w34-service.log
    3fd81c5531d1cc9a716db5c34048cd52de23a6e6f72b0675edcccfc41944ad62  w34-checks.log
    a8a6459cac9eacb3da59e77623d5e67308e82febef3ed4fc6f9fda00d90487ab  w34-race.log
    fc879414c9d991808d6a0a1153e1b8f3a975068982be47987205fa68983c0c51  w34-clean.log

Claude performed the pre-review and both diff reviews on the same Orca
tab with no blocking finding on the final diff. The review was static.
No deployed staging DNS/mTLS switch was run. The two-host exercise
uses a Go test driver with real Store, JetStream and SDK connections.
It only forces RESULTS leadership to move. A retains two voters while B
cooperates in fencing its own workload. Neither host was powered off.
The promoted database has no standby. Losing A loses the majority.
A failed worker publish can wait for redelivery and a new epoch.
These measurements confer no production readiness or release approval.

Next under #15 / R03, add a third independent voter, independent writer
fencing and standby rebuild, then rehearse either host loss and partition
recovery with the deployed control roles. Do not promote on reachability
alone or replay unknown external effects.

### #15 / R03 · K04, K05 · W35–W38 · 2026-12-26

Component drill passed on two Macs at 5a4877dcbc7f224d5077b3deb7884dec370931da.
The third voting process and its separate Linux SSH placement option are
implemented. Only the collocated placement ran. No installed service,
database schema, production policy or external effect changed.

Reproduce from that commit using the [handoff prerequisites](../tests/handoff/README.md#fenced-partition-and-automatic-standby-rebuild).
Keep the trusted test identity and host pins outside the checkout.

```sh
export GOPROXY=off GOWORK=off GOTOOLCHAIN=local GOENV=off
unset GOPRIVATE GONOPROXY
git diff 45fd789 --check
uvx --offline ruff check --no-cache tests/handoff
python3 -B tests/handoff/test_hosts.py
python3 -B tests/handoff/test_partition.py
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/parity.py --known
python3 -B tests/parity.py || test "$?" = 1
go vet ./...
go test -race -count=1 ./...
sh tests/integration.sh -timeout 5m -v
set -- --host "$TEST_SSH_TARGET" --identity "$TEST_IDENTITY_FILE" --hosts "$TEST_KNOWN_HOSTS"
python3 -Bu tests/handoff/hosts.py --partition "$@"
python3 -Bu tests/handoff/hosts.py --partition "$@"
python3 -Bu tests/handoff/hosts.py "$@"
python3 -Bu tests/handoff/run.py --ha "$@"
```

Both partition runs used driver SHA-256
8d318c63e4648814bd178802dffcf7cdf250e03ef4527bb6a042e454db3e6b4a.
Each dropped 804 bytes on the replication relay while replies advanced
on the same WAL sender. Three local probes under SET ROLE runner waited
in SyncRep. The isolated broker still responded but gave no publish ACK.
The majority acknowledged a write. A separate SSH session verified the
exact old writer stopped and removed before promotion. On both runs
baseline, replay and timeline 1 to 2 fork were 0/3013810, below the
unacknowledged branch flush at 0/3013A98. The controller rebuilt B,
verified read-only rejection on B alone, and confirmed a paused replay
blocked a commit until resumed. Workflow history and output digests
matched. Both original clients reconnected. Each run finished two
workflows with two outputs, 24 history rows, zero incidents, ACK floor
2 and all voters current. The cut request through rejoin and checks
took 18.725 and 27.824 seconds. These are observations, not an SLA.

Earlier attempts exposed broker placement and acknowledgement stalls,
an invalid MVCC visibility assumption and intermittent base backup TLS
and authentication failures. They did not count as passes. The final
fixture pins broker images, uses separate upstream credentials and CA
files, checks WAL rather than immediate row visibility and compares
receiver heartbeats without comparing host clocks. Historical strict
parity still exits 1 on resolveIncident (43/44). Known mode reports that
failure with exit 0. Supported parity passed 43/43. Vet, race, offline
verification, Ruff, four Python tests, default split-host failover and
the two-scheduler HA replay passed. Service tests had 216 top-level
passes, 44 skips, no failures. Skips included child-only cases,
TESSORA_VERIFY_ROOT, TESSORA_ARCHIVE, TESSORA_PARENT, TESSORA_TEST_CHROME
and separate restore, matrix, shadow, M2 and load runners. Independent
cleanup checks on A and B found zero drill containers, HA networks,
temporary directories or drivers at 14:44:47–48 UTC.

Local evidence SHA-256 values

    f22b60ff18a31a4fccb553b10412bc160c29885bac689c7f558fae67215dc38c  w38-checks.log
    f16ba6563d37e26daf941687c6f98c51dba5b8251f0b3cecb12d3ed6ab6321d2  w38-clean.log
    46fd6e99bc7504d75974437d5b9748bc40c2ae914d5df274cc71a327aa871ebc  w38-default.log
    28b66d3917d78740aa3304056fb4aade1bdf095c9a024cd301140c99a42a7e54  w38-ha.log
    d2d075c608de741b73c719135cbc0c3865a673a9a38e4f88a13520b5e622f0b6  w38-partition.log
    3e17313e0233e850eb9b1a116fbd3c140475d6d6c96e3e2dc10cb585901a4cf5  w38-race.log
    b1d69cce61497794b989790830f53cf241b6a584a5055c6d59bdefa7b50400cc  w38-repeat.log
    ba3e3cef51505af33c74df8e9d4ebb3fc20e9a2fae1dda1614f6043ea604e42e  w38-service.log

The original Claude tab reviewed the baseline and all three diffs,
including the final heartbeat change. No static blocker remained. The
Commander ran the tests. Standby rebuild is automatic within this
controller only. This exercised relay faults with SSH available and
fresh storage. No packet-filter change, whole-host loss, power fencing,
cancelled synchronous waits or old-volume recovery was tested.
Next under #15 / R03, run --voter-host on independent Linux hardware,
qualify loss of either side with a separately managed writer fence and
rehearse the deployed control roles. Losing A still loses quorum in the
measured placement. No production or release approval is implied.

### #15 / R03 · W39–W41 · Linux guest recovery matrix · 2026-12-27 Taipei

Measured commit bd126a65a8d4a5e18372ecbadc9226cf4bdd4184 on
codex/managed-rollout. Partial R03 acceptance. The former third Linux
host is retired. Used three separately booted QEMU ARM64 kernels on two
Macs. The first ran A and the controller with the scheduler and Go SDK
worker. The second ran B and C. See tests/handoff/README.md, Three
Linux guests, for image build, transfer, five-case reproduction and
scope. Added the matrix.py and machine.py test controllers and the
guests image. Only tests/handoff changed before the evidence entry.
No production interface changed.

The preliminary standby exercise exposed a role index error and a
placement timeout. A second trial showed that WORK and RESULTS readiness
does not establish HOSTCHECK leadership. The first full attempt timed
out awaiting majority ACK evidence. These attempts did not pass.
Read back stream state after creation and gave election probes separate
one-second deadlines. The harness did not resubmit workflow results or canary writes.
Bound each supervisor to the same locally resolved image ID and checked
the actual guest and role pairs. Claude in the existing Orca tab
reviewed a76afa1, df54819 and bd126a6 statically with no remaining
blocker for this scope. The Commander ran the services and drills.

One complete five-case run, with fresh infrastructure for each row.
Seconds from the stop request to synchronous peer validation and then
to the two completed workflows plus replica comparison, respectively.

| Guest lost | Writer / sync peer | Sync check | Workflow check |
|---|---|---:|---:|
| A primary | B / C | 15.189 | 23.261 |
| B primary | C / A | 13.984 | 22.814 |
| C primary | A / B | 14.528 | 19.490 |
| B standby | A / C | 15.861 | 22.379 |
| C reserve | A / B | 10.652 | 16.337 |

Each victim led RESULTS. WORK and durable placements were observed.
Metadata log observations are incomplete and do not gate success.
Confirmed a matching external guest exit, reconnects in the original
processes, one first-delivery result per workflow, 24 history rows,
two outputs and zero incidents per case while the victim was absent.
Verified SyncRep blocking and resume, broker-only reboot with a new
boot ID, current replicas and both durable ACK floors. A separate
hosts.py --partition regression passed with a live minority, 804 bytes
discarded in the replication relay and three blocked commits. Cut to
rejoin and validation took 24.78 seconds.

Reproduced from repository root with the offline Go settings in the
handoff guide, GOFLAGS=-p=3 and preloaded test dependencies.

    uvx --offline ruff check --no-cache tests/handoff
    python3 -B tests/handoff/test_hosts.py
    python3 -B tests/handoff/test_partition.py
    python3 -B tests/handoff/test_matrix.py
    uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
    python3 -B tests/parity.py --profile legacy-supported-v2
    python3 -B tests/parity.py --known
    python3 -B tests/parity.py
    go vet ./...
    go test -race -count=1 ./...
    sh tests/integration.sh -timeout 5m -v

Ruff, eight offline tests, verifier, vet, race and integration passed.
Supported client 43/43. Historical strict still exits 1 for the unmounted
resolveIncident (43/44, ADR-002). Known-difference mode exits 0.
Integration had 216 top-level passes, 44 skips including child-only
paths, TESSORA_VERIFY_ROOT, TESSORA_ARCHIVE, TESSORA_PARENT,
TESSORA_TEST_CHROME and separate M2, load, restore, matrix and shadow
runners. Independent checks on both Macs found no remaining drill
containers, temporary networks, test directories or driver processes.

Local SHA-256 evidence

    3c4874702c73de766cd3d3cc12233fe45cbdfbd881d74831eb97f3fab8ce2f4d  w41-matrix.log
    eaa89691f5b1aa73b44f8f04e0d450c12ff7f2ecb9238426ce7ef27ad7c5be8d  w41-partition.log
    6e65e1cc619ce3356822f1a8578cb7c2e45fcd96ba9c5b41414d560740d5b5bd  w41-clean.log
    e2f41b9924b86e41540f6caaf0d41654f74a8555d9454371c7846849eea7f5c6  w41-checks.log
    64604b4d17ba005ae3849c0ea237caf106f6754e1f842ad484267e72c3329fc6  w41-race.log
    fcf589fd593ee386a791c7789508cde2c29eefc347a5f5cc1925bb255ca181a7  w41-service.log

The surviving controller used an external QEMU exit observation from
the same physical host. Automatic recovery was scripted. No power
isolation, arbitrary Mac failure, old-volume recovery or deployed
control service was tested. Loss of the second Mac still loses two
votes. Next under #15 / R03, obtain an independent third physical
failure domain, qualify out-of-band fencing and run the production
control roles across three domains. No release decision.

## 2026-12-27 · B03 extension · 0.9.0 workflow orchestration (W42–W46)

Owner scope is the backend. Physical-host qualification for R03 remains
deferred. Integration baseline b4ad286, tested tree be00b59 on
`codex/managed-rollout`. Use the complete tree at that commit.
The [operator guide](stabilization/orchestration-0.9.0.md) covers the
wf/v1 wire shapes, per-visit waits, bounded return rules and rollout.

The compiler checks nested branch ownership and guaranteed bindings.
Join `uses` accepts all, any or quorum:N. The reducer tracks arrivals by
fork visit. The store registers independent waits, persists cancellation
across descendants and checks ancestor execution windows. Call and map
accept published release digests and recheck scope, retirement, bounded
fan-out and text entitlement. The pack catalog adds maintenance@1.2.0
with a pinned pure local triage agent. No new HTTP routes or tables.

Agy provided counterexamples. Claude reviewed the base and changes through
e4a43a3, 5c2e429 and be00b59 in the existing Orca tab. Static review exposed
a pause/receipt race and cancellable approval hooks. Resume now considers
still-valid signals received before deadline before rotating dispatches.
Admission rejects hooks that start work under a partial join or inside
a child release. The final static review reported no remaining blocker.

Reproduce from the root with cached Go modules, Docker images, nats-server,
openssl and the Python verifier dependencies available locally.

```sh
unset GOPRIVATE GONOPROXY TESSORA_LOAD TESSORA_TEST_DATABASE TESSORA_TEST_ADMIN TESSORA_TEST_CHROME
export GOPROXY=off GOTOOLCHAIN=local GOWORK=off GOENV=off GOFLAGS=-p=3
go run ./cmd/tessora validate examples/fork.yaml
TESSORA_DOMAIN_PACK=maintenance@1.2.0 go run ./cmd/tessora validate examples/maintenance/pack/triage.yaml
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
python3 -B tests/parity.py --profile legacy-supported-v2
go vet ./...
go test -race -count=1 ./...
go test -race -count=5 -run 'TestParallelContracts|TestNestedGenerations|TestTriage' ./internal/compiler ./internal/kernel ./examples/maintenance/pack
sh tests/integration.sh -timeout 5m -v
```

Measured locally on be00b59. Both CLI examples, the guide's six-node quorum
example, the offline verifier, vet, Go race suite and repeated focused
checks passed. Supported API parity passed 43/43. Independently,
`python3 -B tests/parity.py` still exits 1 for the unmounted legacy
resolveIncident route, 43/44. The known-exception command returns 0.

The PostgreSQL 16, JetStream and SeaweedFS race run exited 0 with
226 top-level passes and 44 skips. All seven TestOrchestration tests
ran, including the SDK worker over HTTP racing a signal under any and
quorum:2. The test held the run until PostgreSQL reported both waiters.
Nested cancellation, late approval, replay after pause, output order and
invalid child identity passed. The service log identifies every skip,
including edition fixtures, dedicated subprocess entry points, browser
suites and T35 load. Those skips are excluded from the pass count.

Evidence in the local Commander bundle, SHA-256

```text
3668fafe87322463a83f8e71402d5ef278aa4c71cf390f49d26f66a5fdcec32a  w46-checks.log
a3d4e6725ab8c05eb963d2994a7e166e73bfa9c82f036d4a13f188b03a1a7c11  w46-quorum.log
84e4791cdd5208c368fb6d220e418a10ae322b8b5ec662f519ae1ede4c23a57e  w46-quorum.yaml
9e3e24da8d2e77eb0313aa2ef985a11adf6a5d6e85154c6086a20a33270dc7a0  w46-race.log
58823f09f450eb914082beeeac28d008e6753a49ac64a199cd33a53d4395e3ce  w46-service.log
c9f4dd7ec321dcb9ddd174195c2cfb60b53145a4d665f9de3c6b1b3aa496c4fd  w46-slice.log
```

Limits. The broker tests prove two blocked database transactions and one
release per run. The winner depends on database ordering. Both outcomes
are checked conditionally. They do not establish every possible interleaving.
No live model, payment, production load or physical host failure test.
No release decision. Next backend work is to qualify larger nested trees
under sustained load, including replay during concurrent human decisions
and scheduler restarts.

## 2026-12-27 · B03 / B04 and T35 · 0.10.0 reliability (W47–W50)

Integration branch `codex/managed-rollout`, baseline 8cc3554, tested
commit `389e497cf2d5bb6d2cae7a73078bea309c75a786`. See the
[operator guide](stabilization/reliability-0.10.0.md) for contract
examples and reader rollout. Physical R03 acceptance remains deferred.

The wf/v1 reader supports pinned map limits and windows, and a separately
pinned compensating workflow on a sequential root call. SQL persists the
window offset, original deadline and reverse cleanup stack. Server and
control use Store.Drain to bound each sweep. No public endpoint, new
migration or change to the external effect ledger. Agy supplied load and
replay counterexamples in the existing tab. Claude reviewed 8cc3554,
3e5b3d5 and 389e497 statically. The last revision limits intermediate
batch locks, counts cleanup visits, delays terminal completion and skips
failed timer claims within a sweep. No outstanding blocking review finding.

Reproduce in a clean checkout with the local toolchain, cached dependencies,
Docker images, nats-server and Python dependencies available.

```sh
export GOPROXY=off GOTOOLCHAIN=local GOWORK=off GOENV=off GOFLAGS=-p=6
unset GOPRIVATE GONOPROXY TESSORA_LOAD TESSORA_TEST_DATABASE TESSORA_TEST_ADMIN TESSORA_TEST_S3 TESSORA_TEST_CHROME
go run ./cmd/tessora validate examples/fork.yaml
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/parity.py --known
python3 -B tests/parity.py || test "$?" = 1
go vet ./...
go test -race -count=1 ./...
sh tests/integration.sh -timeout 5m -v
sh tests/load.sh smoke
sh tests/integration.sh -timeout 5m -v -count=3 -run '^TestReliability(Scale|CancelCrash|Replay|NestedDrain|WindowLocks|PoisonTimer)$'
```

CLI validation, offline verification, vet, race, formatting, all 34 reviewed
hashes and supported API parity 43/43 passed. Historical strict API parity
still exited 1 for the unmounted resolveIncident (43/44). The local service
race run counted 236 top-level passes and 46 skips. The skip list includes
external editions, separately invoked child programs, browser suites and
T35. All nine new reliability integration cases and TestRecoveryBudget ran.

- PostgreSQL 16, JetStream and SeaweedFS. Four scheduler goroutines drained
  eight roots with 128 immediate children each in windows of eight. All
  1,024 children completed in order of output, 20.563 s including restart.
  A separate nested run completed 33 calls and their 33 children. An aged
  unmatched fact was reported once despite the active barriers.
- A 365-day injected clock wait survived two fresh scheduler processes and
  closed once at its deadline. An interrupted cancellation was rolled back,
  then retried with the same key. The replay test exited 76 before ACK
  after committing output. Stream sequence 1 was delivered twice. Two
  writers were blocked, one output and one join persisted, ACK floor 1.
- Cleanup tests checked two steps in reverse, replay, cancellation, explicit
  rejection, expiry, unknown outcome and handler ambiguity. No external
  receipt was generated. A damaged timer did not block a healthy peer.
- T35 smoke separately ran for 20 s with 100 outstanding slots and two
  dispatchers, without race instrumentation. It completed 1,577 tasks in
  the window (78.85/s), accepted 1,677 including drain and measured
  1,330.89 ms p95 ready-to-dispatch. Failed, duplicate accepted and pending
  after drain were all zero.
- Three repeat rounds passed all six selected checks (18/18). The
  1,024-child elapsed times were 17.896, 16.923, 13.322 s, including restart.

Evidence in the local Commander bundle, SHA-256

```text
cd7ee04870de203507b3fb3b006450d6e24b250be08f1b218ccee8cfb627ee7c  w50-checks.log
722127272be0a7702b7cbd78dc1e7e5160306594b1bee6d88efb5e792a28dbd1  w50-race.log
a81a7de80be06eacafadf0a95c42e3733a6f86286b9106e1aec73622b26b22a3  w50-service.log
b49ad73d71dda52f7af56e5ca8a33308b1abb819f46aa0698b4fd3ef4177d863  w50-load.log
8d599ad78d8fc6029c1276004229e5b4c8a8fc31ed4509d3cd800496d8297918  w50-repeat.log
```

Limits. A sweep full of failing timers can still starve later work. The
scheduler does not retry arbitrary failed children or resolve a retained
compensation stack after an ambiguous incident. No 30-minute sustained
qualification, production load, real financial writes, physical failover
or release approval. Next backend work is a durable retry delay for
persistent scheduler faults and an audited operator recovery path for
ambiguous compensation.

## 2026-12-27 · B03 / B04, T35 and T38 · 0.11.0 workflow recovery (W51–W56)

Local integration branch `codex/managed-rollout` from `1e7f621`.
See the [operator and migration guide](stabilization/recovery-0.11.0.md).
Code and service regression revision `7d28868c41daedad30363dc1166b5a07231eca32`.
The separate 30-minute mixed run used `5771cb50aec1ce80b32d02653d37e59525b0e2cb`.
The later commits wired the scheduler host, gated restart admission, checked
additional scopes, and added upgrade and integration coverage.

- Agy supplied starvation and load counterexamples. Claude reviewed the
  baseline and four implementation deltas in the existing Orca tab. The
  first review of d8c83f8 blocked acceptance on missing tests. The tests
  in 5771cb5 cleared that finding. Subsequent reviews of eec7014 and
  7d28868 reported no blocker. All reviews were static.
- Migration 015 preserves earlier child rows and the timer deadline. A
  disposable PostgreSQL 16 upgrade exercised a migration role, an existing
  child and timer, generation one insertion, runtime grants and denial of
  foreign tenant reads and writes.
- The new opt-in recovery endpoint requires current directory membership,
  a different actor from the initiator and a scoped root. Tests covered
  concurrent receipt replay, evidence mismatch, cancellation, late results,
  expiration, two successive call replacements, selective map restart and
  exhaustion. A failed or unknown cleanup outcome can be waived one entry
  at a time with a ticket reference. The incident and the original attempt
  survive. No inferred success or new provider command.
- After 32 damaged timer claims, a fresh process completed the next healthy
  run. A failed lease claim allowed a healthy lease to expire. A fenced
  tenant left its peer's dispatch intact. The server startup test used a
  temporary secondary database login and a restricted NATS account.
- CLI validation, offline bundle verification, vet, all-package race,
  Compose parsing, eight Python parity tests, runtime route parity and 37
  reviewed file hashes passed. Supported API 43/43. The historical strict
  check retained its expected exit 1 for resolveIncident (43/44).
- Service regression against PostgreSQL 16, JetStream and SeaweedFS counted
  245 top-level passes, 47 skips and no failures. Skips include subprocess
  entry points, opt-in loads, browser tests and separately supplied editions.
  The service log SHA-256 is
  `83f257cd0adda8cd3d1f428aed646ad8c9af70dfe3e12ff63eaa6c83d645a64d`.
- The initial mixed run stopped on a context deadline after 59 seconds.
  Separate sweep and dispatch contexts were introduced and the sustained
  run was repeated serially. With race instrumentation, 600 paced batches
  took 1,800.072 seconds. The two tenants completed 4,800 root executions
  over 3,000 scheduler rounds. All 3,600 result messages were each delivered
  twice, with 3,600 task outputs and 1,200 compensation completions.
  The slowest batch took 3.458 seconds. Mixed log SHA-256
  `fbca013f9eefc7823ee9bd9f5c92c34bb85640f50bcc0c7ef4c12109c5ee735c`.
- At 7d28868 the same mixed test ran for 30.028 seconds with 10 batches,
  80 roots, 60 results and 60 redeliveries. Separately the T35 smoke
  measured 1,577 completions in 20.010 seconds at concurrency 100,
  78.81 tasks/s, p95 dispatch latency 1.329 seconds, zero failures,
  zero duplicate deliveries and no remaining work after drain.

Reproduce from the integration root using the cached dependencies and
disposable service prerequisites in the guide.

```sh
export GOPROXY=off GOTOOLCHAIN=local GOWORK=off GOENV=off GOFLAGS=-p=2
unset GOPRIVATE GONOPROXY TESSORA_LOAD TESSORA_TEST_DATABASE TESSORA_TEST_ADMIN TESSORA_TEST_PG_CONTAINER TESSORA_TEST_S3 TESSORA_TEST_CHROME
go run ./cmd/tessora validate examples/fork.yaml
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/parity.py --known
python3 -B tests/parity.py || test "$?" = 1
python3 -B -m unittest discover -s tests -p test_parity.py
docker compose config --quiet
go vet ./...
go test -race -count=1 ./...
sh tests/upgrade_015.sh
GOFLAGS=-p=4 sh tests/integration.sh -timeout 6m -v
TESSORA_LOAD=mixed TESSORA_MIXED_DURATION=30s sh tests/integration.sh -race -timeout 3m -v -run '^TestMixedSoak$'
sh tests/load.sh smoke
# For the measured sustained run use 5771cb5 and the following command.
TESSORA_LOAD=mixed TESSORA_MIXED_DURATION=30m sh tests/integration.sh -race -timeout 36m -v -run '^TestMixedSoak$'
```

Next backend work is per-tenant failure monitoring, bounded cleanup of
obsolete retry records and deployment-specific database principal isolation.
The paced mixed test does not certify T35 sustained throughput. No rolling
mixed-reader upgrade, physical R03 acceptance, provider reconciliation,
production installation or public release was performed.

## 2026-12-27 · B03 / B04, T35 and T38 · 0.12.0 tenant scheduling (W57–W61)

Local integration on `codex/managed-rollout` from `6001aff`. The final
service and migration checks ran on `765c6d6211efccd6ccdd479607d3223c00a68773`.
The [deployment guide](stabilization/isolation-0.12.0.md) covers new and
existing databases. The workflow and worker wire contracts are unchanged.

- Server and control now require an authenticated login bound to one tenant
  and namespace. The startup and primary readiness checks compare all
  workflow tables against an owner-maintained login policy reference.
  The lab host supervises up to 63 extra scheduling and publishing loops.
  In multi-tenant mode `/metrics` exposes health, failures, queue depth,
  oldest age, sample time and maintenance counts per configured slot.
  `/ready` covers the primary. Its database and broker must be available
  at startup. The secondary broker accounts require separate provisioning.
- Bounded cleanup scans up to 64 retry records per pass, protects active
  generations and retains recent or locked records. The service test
  removed 80 obsolete rows in pages of 62 and 18. It retained live timer
  and lease rows, a recent row, a foreign row and a concurrently renewed
  backoff as applicable. The cleanup never reissues an external effect.
- Agy reviewed the failure and measurement cases. Claude reviewed
  `6001aff`, `43baa73`, `a78e5d7` and `765c6d6` in the existing Orca tab.
  The reviews prompted mandatory single-scope checks, policy comparisons,
  repeatable installation and explicit handling of unhealthy samples.
  Migration 016 retains its original index and grant. The separate 017
  adds the restrictive deletion policy. Claude found the upgrade risk
  resolved on static re-review. Test evidence below was gathered separately.

### Measured results

PostgreSQL 16, NATS JetStream and SeaweedFS service regression under Go
race detection recorded 248 top-level passes, 47 skips and zero failures.
The service regression used temporary database and object storage. Skips
include subprocess entry points, browser, optional edition, restore, M2
and separate load modes. Real login and broker checks included a stalled
primary with continued secondary dispatch, invalid secondary credentials,
revocation and restoration, foreign reads and writes, SET ROLE, cross-tenant
publish denial and changed policy detection. T38 shares were 80/40/20
over 140 turns with maximum gaps of 4/6/7. The upgrade checked existing
children and deadlines, a non-superuser migration role and reapplication
of 017. A separate non-superuser installation refreshed policies on an
added table without losing bindings.

The 60-second mixed race test used the embedded scheduler across two
tenants. It completed 20 cycles and 160 root workflows, including 120
results each delivered twice and 40 completed compensations. The final
20-second T35 smoke run completed 1,600 workflows at 79.99/s with a
1.246 s p95 dispatch delay. It recorded no failed run, duplicate
acceptance or pending publication after drain.

Full T35 used the earlier `25671071bebf6bbb70a08af4394249e7f5a00f63`
transport test build on the Mac mini with disk-backed PostgreSQL 16.16,
fsync and synchronous commit enabled, NATS 2.14.1 and a login-bound
echo tenant. With 100 outstanding workflows, two dispatchers and two
workers it completed 143,310 in 1,800.008 s (79.62/s). The 30 minute
samples ranged from 4,718 to 4,800 completions. Outbox due-to-publish
p50/p95/p99 were 1.239/1.247/1.450 s. Including drain, 143,410
task successes were accepted once each. There were 0 duplicate
deliveries, zero failures and zero pending publications after drain.
The later revisions added supervision, policy and maintenance changes.
This benchmark covers a single tenant and does not measure those later
changes, tenant fairness at saturation or provider latency.

Go vet, the offline race suite, example validation, the design verifier,
Compose configuration, 20 staging unit tests, 8 parity tests and all
38 reviewed file hashes passed. Supported v2 remains 43/43. Historical
strict 1.0.0 still exits 1 at the unmounted `resolveIncident` (43/44).

### Reproduction and evidence

Run the following with the local test dependencies and no live credentials.
The historical comparison is expected to exit 1.

```sh
export GOPROXY=off GOTOOLCHAIN=local GOFLAGS=-p=4
go run ./cmd/tessora validate examples/fork.yaml
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -v -s tests/staging
python3 -B -m unittest discover -s tests -p test_parity.py
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/parity.py || test "$?" = 1
docker compose config --quiet
go vet ./...
go test -race -count=1 ./...
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 6m -v
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=mixed TESSORA_MIXED_DURATION=60s sh tests/integration.sh -race -timeout 4m -v -run '^TestMixedSoak$'
TESSORA_TEST_TMPFS=1 sh tests/load.sh smoke
# For the measured sustained profile use 2567107 with the disk-backed harness.
sh tests/load.sh full
```

The Mac mini ran the equivalent prebuilt transport test with
`TESSORA_LOAD=full TESSORA_TEST_PREBUILT=t35 sh tests/integration.sh`.
The Commander evidence archive includes per-minute counts, the skipped
test list, checksums and the local evidence checker.

| Evidence | SHA-256 |
|---|---|
| T35 binary | `7542b4b65987499cc0e7d539126a3fa064d4967a9cd47a506a874f0ebc48d148` |
| Full T35 log | `f51805cd40f1ba096381c4bfa3407fbde3b859223e04864ec5c3f5bb1b53fa7c` |
| Service regression | `67a758b8b8f738d142243fbde5ac47e344cee28e99734e9f54fe973b2167bf70` |
| Mixed test | `30db1db70a2d4a4162c7b56df727d261830da44f0a61afaa5a015bbd5cc3a29b` |
| Upgrade | `45f0f75dbf2b1ccf6c9b4f3ca089025ee93effee0621e97ea37329bcaa72342b` |
| Smoke test | `85d1792e094a0b5951c8557c3d6cd8143373b187d5a0cd0340651f8a1e59fce0` |

Next backend work can address incident disposition with independently
verified reconciliation, preserving unknown outcomes without automatic
resubmission. Full staging, physical HA, production deployment and
public release were outside this exercise.

## 2026-12-27 · B03 / B04 · 0.13.0 workflow incident review

Integrated on `codex/managed-rollout` from `77c1abc`. The tested source
is `ea94925653cfde7dce1f9821b3ffab92928f82aa`.
See the [deployment and wire guide](stabilization/incidents-0.13.0.md)
and [v1 schema](../contracts/workflow-incidents.schema.json).

- Added the opt-in scoped POST `registry/incidents` command for paged root
  discovery, inspection, statement preparation, proposal and independent
  approval or rejection. A proposer, reviewer and original initiator
  must be distinct. Operators cannot supply actors or provider receipts.
- A dedicated reconciliation authority signs a short-lived statement.
  The engine rechecks the public key, registered evidence, membership,
  root history, child snapshots and histories, attempts and ledger
  digest before accepting an approval. A rejected proposal with intact
  identity can be retired even after the supporting evidence changes.
- Each approval can waive one remaining compensation or close the root
  as failed. An unknown attempt stays unknown. No automatic retry,
  provider submission, success event or replacement output is allowed.
  Service runs and trees with effects require separate reconciliation.
- All installations require 018 and an offline tenant policy refresh.
  The database rejects the legacy waiver shape in enrolled scopes.
  Unenrolled scopes retain the prior contract. Server startup and
  readiness check the configured key against the enrolled scope.
  The control command checks schema and binding and has no review API.

### Review and evidence

Claude and Agy reviewed the baseline on their existing Orca tabs
(W62 and W63). Claude reviewed `2d7c164` (W64). That review identified
deployment drift, a blocked rejection path, incomplete descendant
checks, missing waiver coverage and weak evidence provenance.
`ea94925` addresses those findings. The follow-up request timed out
in Orca. No independent review of the final delta is claimed.

- Local Go 1.25.3 passed the fork validator, vet and the race-enabled
  offline suite. The offline verifier, eight parity tests, all 41
  reviewed file hashes, Compose configuration and 20 staging helper
  unit tests passed. The supported v2 profile passed 43/43. The
  historical check still fails at 43/44 because `resolveIncident`
  remains unmounted. No legacy route was repurposed.
- The local PostgreSQL migration drill passed through 018 including
  legacy child rows, deadlines, binding and refusal of an old waiver.
  Local service attempts lost Docker and then ran out of disk space.
  A forwarded connection reset during setup of a remote run.
  Only the complete colocated run below counts toward acceptance.
- The Mac mini ran the unmodified integration script against an
  archive of the tested commit, dependencies from go mod vendor,
  Go 1.25.0 on darwin/arm64, PostgreSQL 16, JetStream 2.14.1 and
  SeaweedFS 3.96 on disposable storage. Exit 0 with 253 top-level
  passes, 47 skips and no failed tests. Skips include opt-in load,
  browser, helper-process, restoration and edition-specific checks.
  The build emitted macOS linker warnings about LC_DYSYMTAB.
- The five incident tests cover identity and scope denial, pagination,
  concurrent and idempotent decisions, expired and revoked evidence,
  rotation, changed attempts and child history, waiver, separate
  failure closure, rebuild and late delivery. The keys and records
  are synthetic. The services are real and disposable.

### Reproduction

Start with cached Go dependencies, Python dependencies, the Docker
images and nats-server on PATH. The service harness runs with the race
detector. Use a clean checkout of the tested revision.

```sh
export GOTOOLCHAIN=local GOPROXY=off
go run ./cmd/tessora validate examples/fork.yaml
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
python3 -B -m unittest discover -s tests -p test_parity.py
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/parity.py && exit 1 || test "$?" = 1
docker compose config --quiet
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -v -s tests/staging
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
```

SHA-256 for the retained run logs

```text
f6017e6e636d18196e3a7881b221825818aa2eb42ab51f2f6fc6760a01045937  ea94925-offline.log
96512a261b441b5bebd94e4fd55b2e5b8be3432095156391560d0d6344a7a097  ea94925-upgrade.log
0fa7ba712336d82e4de35ef39cf0e2fb28ba6f459595c4b6981ad3ed52b15d79  ea94925-staging-unit.log
ba6ecc47c2430af1cddf2801686149954a5ca1a324f3717634dfe73250fd735d  ea94925-service3.log
```

### Limits and next issue

The independent custodian supplies the provenance and retention of
archived evidence. Production directory enrollment, operator identity
uniqueness, external records, real provider reconciliation and key
custody remain operational responsibilities. No live payments, new
sustained load test, physical HA exercise or production release were
attempted. Next backend work is a supervised escalation and evidence
intake path for incidents that cannot be resolved by this pure-task
protocol. Keep unknown writes fenced.

## 2026-12-27 · B03 / B04, T23–T25 · 0.14.0 external operations (W66–W70)

Tested source `7867966c36b9ec775bfacac3fd6618f305c11763` on the integration branch.
[Host, custody and recovery procedure](stabilization/effects-0.14.0.md).

- Added a provider SDK and a root-scoped post-completion ledger.
  PrepareEffects pins an ordered plan. AdvanceEffects reserves each key
  before transmission. EffectProgress reports the current revision.
  The reservation command uses a login-bound, expiring grant. HTTP
  clients cannot send operations. The existing procurement path stays
  isolated from generic recovery.
- Added reviewEffects and incident escalation. A custodian registers
  independent evidence. Reconciliation requires a current provider
  observation and a signed statement. A provider with atomic Sealer
  support can permanently close an ambiguous key under escalation.
  A missing lookup alone never authorizes reversal. A second layer
  cannot reuse a compensation waiver reference.
- W66 Claude and W67 Agy reviewed the baseline. W68 reviewed the first
  implementation. W69 identified the missing-key dead end and the
  combined migration issue. Restored the original 019, moved approvals
  to 020, fixed the Compose mount collision and added explicit sealing.
  W70 found both issues resolved with no new blocker. A separate
  upgrade trial applied 020 twice to the combined 019 from 2acfb73.
  Legacy grants stayed unattributed and new grant metadata was recorded. Reviews were static. Test results below were measured separately.

### Verification

- Go 1.25.3 on darwin/arm64. Validation, offline bundle, vet, full Go race
  run, 8 parity tests, 20 staging helper tests, 51 reviewed source hashes
  and the order of 22 read-only Compose SQL mounts passed. The supported
  v2 API passed 43/43. The archived strict API still fails 43/44 with exit
  1 because resolveIncident remains unmounted.
- Ephemeral PostgreSQL 16 upgrade from 014 through 020 passed, including
  repeated 020, non-runtime custody, isolation and permanent revocation.
- The service harness with PostgreSQL, JetStream and SeaweedFS on the
  development Mac ran under the race detector. 259 top-level tests
  passed, 47 skipped and none failed. The evidence archive names
  each skipped test. No skipped check counts as a pass.
- Tests exercise five concurrent senders, a backend killed after the
  fixture persisted a receipt, loss during reversal, a withdrawn grant
  between reservation and send, a late delivery racing sealing, scoped
  access and invalid evidence. The two-layer waiver test checks reverse
  order, closure as failed and zero manufactured compensation successes.
  Provider records, identities and keys are synthetic.

### Reproduction

Use cached dependencies, the Docker images, nats-server and a clean
checkout of the tested source. Run the following at the repository root.

```sh
export GOTOOLCHAIN=local GOPROXY=off GOFLAGS=-p=4
go run ./cmd/tessora validate examples/fork.yaml
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
python3 -B -m unittest discover -s tests -p test_parity.py
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/parity.py && exit 1 || test "$?" = 1
docker compose config --quiet
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -v -s tests/staging
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
```

SHA-256 for the retained logs

```text
ac355426531cc2e8511db83f8d6978c129152977dd3219ef35267a6ec00b72fe  7867966-offline.log
0fa7ba712336d82e4de35ef39cf0e2fb28ba6f459595c4b6981ad3ed52b15d79  7867966-staging-unit.log
a15a84e6488b547d730bad857d4b5b38ec3e22b68499f75e9a8ede583613229b  7867966-upgrade.log
5fc3485178171cd924dea1c6c0b240ad3b9304c09f47afdec2efa260cc21cff9  7867966-combined.log
f01bf60c5c68127ff38585de69a381d39bf10f314adc2df8b5a95c5c8a83a2fa  7867966-service.log
```

### Limits and next issue

The host must authenticate the service, preserve its archive and certify
provider finality. The fixture is a single-directory demonstration.
Unknown outcomes at providers without a definitive observation or a
safe closure mechanism remain escalated. Expiry before transmission or a
refused undo can require independent correction. No production payments,
physical HA, new soak or release were attempted. Next backend issue is
offline inventory reconciliation across a restore boundary, including
provider records newer than the backup. Keep the recovery fence closed
until all operations are accounted for.

## 2026-12-27 · K05 / R01 / B04 · 0.15.0 public Domain Packs

Tested revision `54837f09d0f7c1612aa04de0e57dc99aa2d954e4` on
`codex/managed-rollout`, based on `b5cedd2`. See
[ADR-005 and developer instructions](stabilization/domain-packs-0.15.0.md).
The independent author contract comprises `sdk/go/pack`, `Worker.WithTask`
and host-selected, digest-checked catalogs. Only a pure worker runs outside
the host. The server keeps the transaction, reader checks, lease grants,
event history and result authority. New core installations omit six domain
tables. Optional native applications retain trusted adapters. The API
generator partitions 43 operations into core (36), procurement (3) and
NewChat (4), with no change to existing wire paths.

### Measured locally

- Go vet, race suite, M1 CLI, offline fixture verifier and 40 Python tests
  passed. The supported legacy profile passed 43/43. Strict historical
  parity still exited 1 for the unmounted resolveIncident, 43/44.
- The ephemeral PostgreSQL 16, JetStream and SeaweedFS regression under
  the race detector reported 265 top-level passes, 47 skips and no failures.
  Skips include helper entry points, external edition fixtures, browser
  tests and sustained load. No physical HA or production service was used.
- In a separate targeted run all six named tests passed. TestIndependentPack
  used the actual fresh installer with login isolation, a standalone Go
  module, a separate worker process and restricted broker access. The old
  run completed across a 1.0 to 1.1 switch. A distinct 1.1 worker completed
  a new run. An incompatible rollback while active, an unauthorized change,
  a stale host, a foreign tenant, a different pool and a result without a
  lease were rejected. Rollback and the empty 2.0 edition were accepted
  after retirement and drain. The fixture installer then added the optional
  procurement overlay on the original database. TestDomainPackRoutes,
  TestEffectCommitLoss, TestUnknownOrderNoResend, TestPackNativeEffect
  and TestT30 passed. These overlap with the full suite.
- The upgrade_015 drill passed historical migrations through 020. The
  database overlay is for a fresh core schema. No existing business data
  is converted or discarded.
- Claude reviewed selected source statically. The follow-up closed concerns
  about stale worker admission, publishing on cancellation, nil and panic
  outcomes, and routing to an unknown pool. The suggested NULL assignment
  counterexample is excluded by both 004 table definitions. The test runner
  supplied the execution evidence separately.

### Reproduction

```sh
go vet ./...
go test -race -count=1 ./...
go run ./cmd/tessora validate examples/fork.yaml
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
sh tests/upgrade_015.sh
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
```

Local log SHA-256 values

```
6c90345181062257e1c21159d9aa9fcb3bee8fb66ac082576d93a0ddcfd051d2  core-checked.log
b528434c4080b4cf2d17f5522566318b21866b8cfda3a165a854b7f6c59c1fc0  offline-checked.log
719c79eabbf2e1ad3fb51209dcc74bd2e12512380dfe3cc6fd0a7a7a38e8e802  python-checked.log
e6352731b569bc9eff246c8d02bef23460edb4c4e5fdc3a12e1828ff24852858  race-checked.log
04cc51d3ad8a559189b70763bb6e6fbacbaf9073bb66d6453187095e04cd5abb  service-checked.log
a15a84e6488b547d730bad857d4b5b38ec3e22b68499f75e9a8ede583613229b  upgrade-checked.log
```

### Next issue

Enforce publisher and worker image identity, runtime isolation and egress
limits before opening execution to untrusted publishers. Keep application
grant and approval SQL on the trusted path until a restricted policy adapter
can preserve legacy evidence and revocation. Generic provider restore
inventory remains fenced. No package publication, signing or deployment.

## 2026-12-27 · K05 / R01 · 0.16.0 signed Domain Pack execution

Local integration completed on `d92d7c800cfc5da0de5ce13eabe9ce50ea4dc8a4`
from `3931215`. [ADR-006 and runbook](stabilization/pack-execution-0.16.0.md)
cover the developer and operator boundaries. Added the public
`tessora.pack.release/v1` envelope, release-bound workflow locks and pools,
`cmd/pack-worker` inspect/run/watch/reap, migration 021 and operator approval
SQL. Runtime admission now checks a database permit under lock. Existing
unsigned development servers need an explicit legacy switch. Native
application factories and their data remain separate.

### Observed checks

- Offline verifier, validator, vet, Compose configuration, 40 Python tests,
  Go race suite (37 packages reporting ok), supported-v2 43/43 and
  core profile 36 + 3 + 4 passed. The historical strict check still exits
  1 at 43/44 for the deprecated unmounted resolveIncident.
- Real migration drill 015–021 passed with restricted runtime grants,
  operator approval, irreversible revocation and populated-scope rejection.
- Signed profile passed TestOutputBoundary, TestContainer, TestOrphan and
  TestSignedPack with a disposable local Linux image and ephemeral signer.
  A real gateway returned an inspection result through JetStream and the
  HTTP test host. PostgreSQL blocking evidence preceded revocation. After
  commit, an unsigned reader, publisher substitution, old adoption, claims,
  renewals and queued result application failed. Run state was unchanged,
  cancellation remained available and a fresh approval window worked.
  Killing the launcher left a task that survived an early cleanup and
  was removed by targeted cleanup after expiry.
- Legacy core TestIndependentPack passed. Both profile runs also passed
  the same five optional application overlay checks. Full service regression
  with PostgreSQL, JetStream and SeaweedFS recorded 267 top-level passes,
  50 skips, zero failures under the race detector. The special image and
  gateway cases ran separately. Counts overlap. Skips include optional
  browser, sustained load, historical edition and helper cases.
- Claude CLI reviewed selected source only. Earlier unsigned fallback,
  publisher substitution and abandoned-container concerns were resolved
  in static follow-up. Local checks separately confirmed the lock key and
  seed, READ COMMITTED requirement and watch loop retry. Supervised
  deployment, production OIDC, remote CI, real publisher trust, hostile
  isolation, long soak and physical failover remain unverified.

### Reproduce from the root with dependencies cached

```sh
export GOWORK=off GOPROXY=off GONOPROXY=none GOTOOLCHAIN=local GOFLAGS=-p=4
go vet ./...
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
go test -race -count=1 ./...
sh tests/upgrade_015.sh
sh tests/signed-pack.sh
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
# Historical negative control, expected exit 1
python3 -B tests/parity.py
```

Local raw log SHA-256 values follow. The Commander archive contains
filtered extracts only.

```
e9d2105d67940881f806f031705e15a8d727ecfaae220ff58519316a78164354  core-final.log
7cd4921d57c849757eb77dd177560ed72f36c72f93f79985106aecb9784319a9  offline-final.log
2e827bddfed1244f1cb11571f2722aa0ecf55e0e25dc66578a43c2df6bf22f86  race-final.log
fad1bb5ab1092c37ce2da5ba8cfdcb09249ae2808d0b9d67794980fe1d07b6e0  service-final.log
8e5cc5315ddbf62502f9fa13da3d90ca773c16ed2fcedd1cd1cea48a93bae826  signed-final.log
a27a297cd31fe80a2abe5f3c0882441fb0df3311236a62a98def0e7e91c911a1  upgrade-final.log
```

### Next issue

Define independent publisher enrollment, attest image provenance and
exercise a supervised deployment with key rotation and recovery. Preserve
the trusted boundary around application grants and external writes.
No public release, production signing or deployment was performed.

## 2026-12-27 · K05 / R01 · 0.17.0 developer registration and build provenance

Tested `d212931ad18da3bf52360755ec0402ae18174642` from `0713eec`.
[ADR-007](stabilization/pack-provenance-0.17.0.md) explains the approval
and migration procedure. The public Build and Attestation types link one
source artifact to a publisher-signed envelope. Host and gateway verify
the builder key and use a distinct worker binding. Migration 022 adds
a scope-bound registration and keeps old permit evidence. New approvals
require a fresh registered scope. The operator can permanently retire the
registration, including its active approval, in one database transaction.
The gateway supervisor can replace a killed cleanup child.

### Local results

- Offline verifier, validator, vet, Compose configuration and 40 Python
  tests passed. Go race checks reported 37 packages ok. Supported-v2
  passed 43/43, core profile 36 + 3 + 4. Historical strict still exited
  1 at 43/44 for the deprecated unmounted resolveIncident.
- 015–022 upgrade drill passed, including revoking a carried 021 permit,
  rejecting unregistered approvals, same-key and mismatched-builder
  cases, permanent retirement and runtime privilege checks.
- TestBuildEvidence passed signature, source, scope, image substitution
  and malformed-proof cases. TestSignedPack passed retire and rotate
  with PostgreSQL, JetStream, HTTP test host, real gateway subprocess,
  disposable Linux image and ephemeral keys. A wrong source yielded
  no approval output. After retirement a queued result was refused,
  the earlier completion remained and cancellation worked. A fresh
  publisher in another namespace required new enrollment and approval.
  An uncommitted approval blocked retirement, which then revoked it.
- TestContainer, TestOutputBoundary, TestOrphan and TestWatcherRestart
  passed. The watcher test killed both launcher and cleanup child and
  observed a new watcher PID before expiry. Its targeted sweep kept the
  running container until expiry and removed it afterwards. Independent
  pack compatibility and five optional application tests passed.
- Full service regression with race detection, PostgreSQL, JetStream
  and SeaweedFS returned 268 top-level passes, 51 skips, zero failures.
  The signed-image cases skipped there ran separately above. Remaining
  skips include historical editions, browser, helper and sustained load
  cases. Profiles overlap and counts must not be added.
- Claude reviewed the abstract design and acceptance criteria only.
  No source, environment, test logs or credentials were provided to that
  review. The tests demonstrate behavior in disposable fixtures. They do
  not prove independent human ownership, a reproducible supply chain,
  continuous OS service supervision, production OIDC or failover.

### Reproduce with cached dependencies

```sh
export GOWORK=off GOPROXY=off GONOPROXY=none GOTOOLCHAIN=local GOFLAGS=-p=4
go vet ./...
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
go test -race -count=1 ./...
sh tests/upgrade_015.sh
sh tests/signed-pack.sh
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
# Expected historical exit 1
python3 -B tests/parity.py
```

Raw local SHA-256 values follow. The Commander archive includes filtered extracts.

```
3f85ed9ad00a477a29e2067c1b4ed323056e57a6a47b24e3fd153f68fc2a3848  core-final.log
028d3475aa1bfa2bcff77022ce8e8c81b906bab833381a90387322b1c2912a31  offline-final.log
aa77d0a75205f4e796ca5431621e1e32b99b9154dd76553ed7321a28b6d632bb  race-final.log
83e02fc7878340bfe28f3f30910dc2aaf64b7c5356b699ad77d7d7e0b4b84c6e  service-final.log
cfaf8fc2b65a2e48a4169bfb5c649324700c74e12924622d5b42000850ed8f60  signed-final.log
d0fc999c92ffcc53611a71e9da57d443eeaf645e71f181d5b0eb1c8cc0804d28  upgrade-final.log
```

### Next issue

Verify reproducible builds and independent approver identity, exercise
a deployable service manager with authenticated hosts, and test recovery
of the supervisor itself. Keep domain-specific external writes behind
separate provider authorization. No public release or live deployment.

### 2026-12-27 · K05 / R01 · Claude source follow-up

After owner authorization, Claude CLI reviewed the scoped source and
deployment differences for d212931 and 5a20e84, then reviewed the
corrections in 6b5daf5790adfc8cd84582a41b1e133809b8719f. All review
was static. No credentials, live environment settings or execution logs
were submitted. Earlier design-only findings above refer to the original
acceptance pass.

- Reproduced the source-only inspection false positive on the original
  gateway. The same case now fails without approval output. Historical
  release inspection without a source request still works.
- Added [dedicated registrar provisioning](../deploy/pack-registrar.sql)
  with column grants, login mapping and negative privilege checks.
  The actual scoped login enrolled, approved and retired a registration.
  Cross-tenant writes failed and the other tenant's approval survived.
- The retirement script now queues for the reader lock before the row
  lock. Both direct SQL interleavings passed with observed blocking.
  A separate disposable drill exercised the script with an active reader,
  the same restricted user's 021 individual revoke, and 022 renewal.
- The supervisor now requests graceful shutdown before a bounded forced
  stop. Targeted watcher replacement and orphan removal passed. An idle
  supervisor and its child exited before the eight-second limit. This
  does not cover forced parent death, daemon failure or a large backlog.
- Claude reported no new blocking counterexample within the follow-up
  scope. Verified locally that the script holds the lock in its transaction,
  the watcher handles SIGTERM and individual revocation only updates
  revoked_at. Scope retirement is local. No global key denylist, automatic
  in-place key migration or production supervision is implied.

Reran the commands above on 6b5daf5. Go vet, race, offline verification,
40 Python tests, Compose configuration, 015–022 upgrade, signed and
independent pack profiles passed. Full service regression recorded 268
top-level passes, 51 skips and zero failures. Supported-v2 remained 43/43.
Historical strict still exited 1 at 43/44. The Commander archive includes
the supplemental drill. Run its extra.py with Python 3 from the repository
root against disposable local services. No external deployment or push.

```
5ecfe49bdfe8885efa47cefd4ea258c5410c25ff0da296de456945513a755293  core-final.log
ce3c655a189ef7ed4e2aeda18cd1684b94d89010ce44ef5cedb882f5f4834675  offline-final.log
36ecaa32d723ff6dd69fa0f4433e1012126294c3d8272718079e7156bf81d411  race-final.log
ca0f8c6d8450b6edb333e3712f3b46d880d623ac2a9fdc71a994b1a8a4881105  service-final.log
039530055f8a694f00a811377e5f342616cb94cd2609e097f7218d7edd275ef5  signed-final.log
babba6a45ff4ccfce0066a0fc584b03e647c48e17cb77d052ee55771aeca61ef  upgrade-final.log
2ce9fa247d42321a84a36bdd060fae011eee316223108114fbae20f8fb07a75d  extra.log
```

## 2026-12-27 · K05 / R01 · 0.18.0 workflow triggers

Tested d434a1c748bdf98b48f3514fbf58cc1ad3b55d79 on codex/managed-rollout
against fa08e43. [ADR-008 and producer guide](stabilization/triggers-0.18.0.md)
specifies sdk/go/trigger, POST /triggers/v1/{id}, the dedicated
trigger.v1 subject, TESSORA_TRIGGERS_FILE, migration 023 and upgrade
order. The CLI server mounts the optional ingress in its primary scope.
The operator owns the rules. Pure Domain Pack tasks can receive typed input.
The core contains no domain-specific trigger implementation.

### Local reproduction

Use an offline Go dependency cache, Docker, nats-server and the cached
Python dependencies. The shell scripts create disposable service instances.

```sh
export GOFLAGS=-p=4 GOTOOLCHAIN=local GOWORK=off GOPROXY=off GONOPROXY=none
go vet ./...
go test -race -count=1 ./...
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
sh tests/upgrade_015.sh
sh tests/signed-pack.sh
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
```

### Observed

- Go vet, race, Compose configuration, CLI validation, offline verifier
  and 40 Python tests passed. The original strict parity command still
  exits 1 for resolveIncident at 43/44. The supported legacy profile
  passes 43/43. The new endpoint is versioned separately. The initial
  route inventory regression on ea3450c caught its missing registration
  entry. The exact mount expression and path now have assertions.
- The service suite under the race detector with PostgreSQL, JetStream
  and SeaweedFS reported 278 top-level passes, 51 skips and zero failures.
  TestTriggerServerLoop started two hosts and checked durable disablement.
  TestTriggerCatchUpLoop caught up at one second per slot and batch one.
  TestTriggerCapacityLoop admitted eight serial executions within six
  seconds. These are bounded regressions, not throughput benchmarks.
- Eight simultaneous webhook submissions shared one receipt. A changed
  body for an accepted ID was quarantined. Retired-target replay recovered
  the original receipt. A restore fence blocked new starts. The broker
  test explicitly returned an unacknowledged delivery after SQL commit and
  received stream sequence one again on a recreated host. It terminated
  32 signed case-linked inputs before a valid event retried and succeeded.
  No process kill was used for this particular redelivery test.
- The completion rule observed a manually started successful root once and
  excluded a triggered root. The independent developer module received a
  typed custom event via local HTTP and the regular worker transport.
  Core installation, migration 015–023 with RLS and grants, signed Docker
  workers, restart supervision and five application overlay regressions
  also passed in separate runs. Counts overlap the main service suite.
- Claude performed static reviews in Commander. Corrections included
  input portability, replay after retirement, case binding refusal before
  capacity checks, faster catch-up after full batches and brief capacity
  pressure, and cursor privilege checks. No outstanding blocking finding
  in the final incremental review. Test results above are independent of
  the review.

### Limits and next work

No deployment, external producer or real key enrollment. No physical-host
failover, sustained mixed load, Studio browser run or release authorization.
Skipped tests include optional suites, fixture-only launch helpers and
historical editions. A near-saturated target may accumulate overdue slots.
023 does not grant receipt edits. A later explicit per-column UPDATE grant
on trigger_firing is outside the table-level startup check. Operator
key rotation needs a new rule ID, with no automatic receipt migration.
Next unblocked R01 work is scoped backlog visibility, receipt retention,
privilege drift checks and a measured sustained multi-tenant trigger run.

Raw local evidence SHA-256 follows. Commander contains filtered summaries.

```
70e23a8aada758bf8c9abc7629f41a6fbe05217aaea4c5fa0f1d5cc16c19a90a  core-final.log
8479482660833b8fd9a11bb4e15c57e1277cf3400b5cf0d25b24838a04b4b844  offline-final.log
2f1eb54a708727adda153f10b4eb594b86c866e1db93810c3f174bf7217fce5c  race-final.log
8c9bab89ffb2a0e0adce70420dd6518b24d132c5e0078b4b0d43b057b5f9320a  service-final.log
ba8e1870028d2d20fb1d9525252a2c552781fc60675bf23113f8777c8e4b23dc  signed-final.log
2833df22b35f78389eb7995c4bee87223b0d3a93e08e2f25202f7aa3e3a03d2f  upgrade-final.log
```

## 2026-12-27 · K05 / R01 · 0.19.0 workflow events

Local integration on codex/managed-rollout from 3c0d73e. The tested
runtime is ac526d86050198bbf774d86777113e0adc7536b3. Test-only commit
22ffe82 adds the disabled consumer backlog case. [ADR-009 and operator
guide](stabilization/events-0.19.0.md) describes 024, SDK Versioned and
CaseRef, trigger-control/v1, secondary routes and upgrade steps. Domain
policy stays with adapters. No new domain operation enters the kernel.

### Reproduction

Run from the integration root with cached dependencies, Docker and
nats-server. For the exact full suite count use ac526d8. The last command
requires the new test at 22ffe82. Use disposable databases only.

```sh
export GOFLAGS=-p=4 GOTOOLCHAIN=local GOWORK=off GOPROXY=off GONOPROXY=none
go vet ./...
go test -race -count=1 ./...
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
TESSORA_TRIGGER_SOAK=1 TESSORA_LOAD=target sh tests/integration.sh -race -timeout 4m -v -run '^TestTriggerSoak$'
sh tests/upgrade_015.sh
sh tests/signed-pack.sh
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=target sh tests/integration.sh -race -v -run '^TestTrigger(DisabledBacklog|BrokerRotate|Batch|CompletionReplay|Webhook)$'
```

### Measured locally

- Vet, race, Compose configuration, CLI, offline verifier, 40 Python
  tests and supported profile 43/43 passed. The historical command
  python3 -B tests/parity.py still exits 1 with 43/44. The deprecated
  resolveIncident route remains unmounted. The new API is separate.
- Service regression with ephemeral PostgreSQL, JetStream and object
  storage passed 285 top-level tests, skipped 52, failed zero.
  TestSchedulerHost exercised the secondary webhook during a primary
  database stall and rejected a primary signature on that secondary.
  Two rules contending for one root slot admitted one. Concurrent replay
  returned one receipt. A rule batch with a bad target preserved the
  old version. A prior revision retained its receipt after rotation.
- An owner authorized a wait, a scoped Store.Signal call advanced it
  and a manager decided. Observed denial after membership revocation, renewed grants,
  early delivery followed by operator replay, pinned call admission,
  child exclusion, A to B to C chaining and exclusion of C to A.
  An intermediate build edaeda4 accepted extra completion replay data
  while still using database input. The ID-only correction in ac526d8
  passed the exact 422 assertion and full rerun.
- Two parallel, paced synthetic tenants used a shared PostgreSQL service
  with disk storage and separate local JetStream servers. Each recreated
  both host objects at 30 seconds. Over 60 seconds each, alpha completed
  543 signed HTTP and 543 broker starts, beta 537 and 537. All 2,160
  roots completed. The 44 additional post-commit NAK redeliveries
  produced no extra roots. The test checked tenant-specific input,
  firing count and completion count. This uses in-process HTTP requests
  and immediate terminal workflows. It measures neither peak throughput
  nor recovery from a physical crash.
- Upgrade 015 through 024 preserved a 023 receipt with unknown ancestry.
  Core installation, independent pack, signed worker supervision and
  application overlay checks passed separately. At 22ffe82 vet, race and
  the five focused service tests passed. A disabled version 2 consumer
  reopened with backlog, deferred delivery and processed stream sequence
  one on its second delivery after re-enable. Separate runs overlap.
- Claude reviewed selected source in Commander without running tests.
  Counterexamples led to binding grants to a case reference, draining
  before rotation, durable wire quarantine, server-side completion
  replay, atomic profile changes and disabled restart checks.
  The last runtime review found no reproducible blocker. The subsequent
  test-only addition was executed locally.

### Limits and next unblocked work

No deployment, release authorization, physical failover, browser or
external producer validation. Skips include historical edition suites,
process helpers and optional long load and browser profiles. Trigger
soak and signed pack were run separately. Production rotation requires
a producer pause through pin commit. Quotas are fixed per scope at
first install. The default multi-tenant lane is plain engine only.
Dead-letter recovery depends on producers retaining originals.
Next R01 work is online capacity changes under audited authorization,
coordinated producer cutover, safe ledger archival with deduplication
tombstones and longer mixed load with process termination.

Local raw evidence SHA-256 follows. Commander exports filtered summaries.

```
a6e005b6b5dc8953411a3a6a5398b4fbdbbda0decfb6563bf866c00277bfad3c  offline-final.log
9d67f109ae68d36a2759361b394cf68261ec11e236f1e32239dc8cd8709c8813  race-final.log
ad420d701373f929f23afb37c8f77731f9afb10db4ad32da014a47d300cb02dd  verified-final.log
17dedba7ecb7e96863a0cc57089cd5cc9ded1ccc99e083f1c950cf765af968c8  soak-final.log
3dd520423aebcd3a9e80e5c32656dcdfe4d9d3ca9817b6dc2d169e074831f688  upgrade-final.log
899bc31958e421ac3505a7120eade0d8b5e871a1c036188cb60b4fd91c90f441  signed-final.log
74a42bd32b5c61a4d6535b68cd0e8a81eafc5ff8671a5d6cd6c3e47f9bdd9ed8  core-final.log
afe71a1a1f3b5f60c14b857b3f9936f18ae2db453c00bc00db301e811d366f03  restart-final.log
a789d7c186a2e8c5643bc3eccfaa158f1ab02059ea64cd3511a68402fe832d8a  recheck-final.log
0610205da92868f5752cbe0657e294205ae090555ca3972eb2380c6e23f8e88e  final-review.log
```

## 2026-12-27 · K05 / R01 · 0.20.0 workflow runtime governance

Local integration on codex/managed-rollout from 9ff27cb. Runtime and
service regression at edb38438e4643ae0f34a2baf1082e11b400fe8b0.
The history tool, extended upgrade drill, guide and final mixed run use
8d6cc100455fde08388e975787af60b5794a9154. The engine, SDK, commands,
migrations and integration harness are unchanged between those commits.
See [ADR-010](stabilization/governance-0.20.0.md) for migration 025,
trigger control, key handling, authority and upgrade order.

### Reproduction

Use cached Go and Python dependencies, Docker and nats-server. Run
from the integration root with disposable fixtures. For the original
service suite count use edb3843. Run the updated upgrade drill and
the sustained workload at 8d6cc10. Keep PostgreSQL on disk for the
mixed workload.

```sh
export GOFLAGS=-p=4 GOTOOLCHAIN=local GOWORK=off GOPROXY=off GONOPROXY=none
go vet ./...
go test -race -count=1 ./...
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
TESSORA_TRIGGER_SOAK=1 TESSORA_TEST_TMPFS=1 TESSORA_LOAD=target sh tests/integration.sh -race -timeout 4m -v -run '^TestTriggerSoak$'
sh tests/upgrade_015.sh
sh tests/signed-pack.sh
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
GOFLAGS=-p=2 GOMAXPROCS=3 TESSORA_LOAD=mixed TESSORA_GOVERNANCE=1 TESSORA_MIXED_DURATION=30m sh tests/integration.sh -race -timeout 40m -v -run '^TestMixedSoak$'
```

### Observations

- Vet, race, Compose, M1, offline verifier, 40 Python tests, core
  boundary and legacy-supported-v2 43/43 passed. Historical strict
  parity still returns 1 for unmounted resolveIncident, 43/44.
  The service regression passed 294 top-level tests, skipped 53 and
  failed zero. Skips include subprocess helpers, browser and historical
  verification profiles, T35 and opt-in soaks. Separate runs overlap.
  Independent pack, signed worker, orphan, restart and application
  overlay checks passed separately.
- Live quota changes use the same advisory lock as starts.
  Two same-generation writes had one winner. Forced lock order covered
  admission on both sides of a reduction. The old receipt survived,
  existing runs stayed active and new work was throttled. A held-body
  flood occupied 16 slots in one scope, the next rule got 429 and
  another tenant still started a workflow. Slots were reclaimed.
- Rotation preserved the address and pinned definition. The durable
  could not retire an old key while sequence 1 was unacknowledged
  behind the sequence 2 barrier. Sequence 3 used the new key and was
  processed after retirement. Verified cross-version reuse denial,
  partial replica provisioning, disabled restart and old-wire quarantine.
  Archived duplicates returned original receipts. Conflicting inputs,
  active archival, repeated replay and completion cycles were checked.
- Terminating the database session before the firing insert or
  while blocked at the final audit insert left no partial root, quota
  change, key stage or archived receipt. Retrying succeeded. A separate
  receiver was killed after trigger commit before ACK. The same stream
  sequence returned on delivery 2 after the normal ACK wait, with one
  root and unchanged history.
- An early 839d5d2 run and the interrupted 460-cycle edb3843 run
  are excluded. After the workstation restart, the fresh run at
  8d6cc10 took 30m0.066825375s for 599 cycles,
  5990 roots, 5990 results, 5990 redeliveries and 4193
  scheduler rounds. Two result receivers were killed once each.
  Both recovered. The ledger matched per tenant, including 1198
  released joins and 1198 completed compensations across both tenants.
  Archive batches checked 1180 receipts in total. Final WORK
  and RESULTS pending and unacknowledged counts were zero. Cycle p99
  was 1.336865083s and the maximum was 6.642993958s. This passed the preset
  minimum 540 cycles and p99 at most five seconds.
- The separate 60-second two-tenant HTTP and JetStream test completed
  1,035 starts per transport, 2,070 total. 42 injected redeliveries
  caused no extra runs. These figures are separate from the mixed test.
  Both exercises use synthetic input and in-process HTTP.
- Upgrade 015 through 025 preserved the original firing marker and
  rejected archival of a live root. Two scopes carried matching
  historical rules. A mapped login could record its own earlier key
  twice idempotently. Wrong digest and wrong scope failed. A temporary
  test calling Trigger.pin in the 9ff27cb archive with the historical
  fixture from TestRender reproduced its 6a9bde98…ee97 digest.
- Claude reviewed bounded source in Commander without running tests.
  Cross-version key reactivation was found and fixed by retaining
  generation zero, requiring history completeness and preserving the
  current key across broker upgrades. The final reviews found no
  remaining reproducible blocker. Local checks confirmed SDK subjects,
  the old digest and the lock key. The reviewed psql plan and scoped
  runtime login are trusted.

### Limits and next unblocked work

Local acceptance only. No deployment, production credentials, public
release, browser, peak capacity or physical host failover. Do not mix
old and new writers. Same-version rotation requires secret distribution
on all replicas and producer cutover confirmation. Rule changes still
need a pause. Archive storage and deduplication keys stay in PostgreSQL.
Next R01 work is verifying per-replica key readiness and producer drain
before retirement, then testing sustained overload across independent
server processes and validating recovery from a restored archive.

Local unfiltered log SHA-256 values follow. Commander exports filtered
summaries separately.

```
4b2aec78e43d731a28eceea41dbd74b8176d20a714d0c4bc45afdd6c88a01b8d  offline-final.log
1a922add2da6b7c8c15bb4e48d6848f78f73e6d23df8ea45418028f94f2d94f7  race-final.log
4f44c13daef37af35a45c621b11e3fa7d2c521a3d72cfd5ef300fc25cf6d2cea  service-final.log
31d84a124ebe6ee0651c61e0e357ad735388cbf3fe538bd103875da3cd837acd  governed-restart.log
ae42cb040d830a7ebb2cf875e1a910ead4b4f5b5fcbc63b5ec767c315ed17869  soak-final.log
ea0c521b17141f67e56dec942ab356049a6a24c55d6f63b83385a6b878af5368  upgrade-repeat.log
1bdde6ce9cd51b66c0b1bcf7bd5433a024fe9c6fad7b39887747fbe09d3dedae  legacy-pin.log
5e1240256633f9e24626a25561d8b5e90c4537619e2b48d5314446e533282196  signed-final.log
0ae25c63b41763bc8bf561d9cf161fc781e1081c3100405e4192b1bb15054156  core-final.log
ea58643de212fb67e2c15562bb919028f25e66a4108fd46623a9ca53b93017a5  tools.log
561fc62e48464861aea84a6de26cd006b47a8675ac4d7d732c5a304ed5f99889  pre.log
a791e88f39582c673d480474190e13d1976169eb1f6f92ddd15b785b90bbba20  source.log
d5d214302ccce4cc414c869d9eeffe1e7da6e0de565bfa95a7175c2b21da86d7  followup.log
7b35077425b2159003cecc2b1ee6cb6fbeb09c8f9866ca91851b70758a1c4a6a  key-review.log
f7e9f9d5fdeb0b4937e3037d30b6bccd1cf97e6410887af2b5ddd268dc91152b  final-review.log
f172e2d757bd95f595e1217da8c60dcdd9cb0eea909abd8b3c06aebaf597a4a4  confirmation.log
```

## 2026-12-28 · K05 / R01 / R03 · 0.21.0 distributed workflow execution

Local integration on codex/managed-rollout from 1c56d6e. The tested
implementation is 90fd30c6207ebbf41195fa57cf6b970d429433e6. See
[ADR-011](stabilization/distributed-0.21.0.md) for the replica profile,
producer SDK, drain endpoint, checkpoint command and upgrade sequence.
Stop older writers, apply 026 and refresh login isolation before use.

### Reproduction

Run in the integration checkout with cached dependencies, local images,
Docker and nats-server. Use a disposable database and synthetic keys.
Keep the distributed workload on disk. The signed worker drill expects
a local Docker socket at /var/run/docker.sock.

```sh
export GOFLAGS=-p=3 GOMAXPROCS=4 GOTOOLCHAIN=local GOWORK=off GOPROXY=off GONOPROXY=none
git diff --check
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 6m -v -run '^TestPureHandoff$'
TESSORA_DISTRIBUTED=1 TESSORA_LOAD=target sh tests/integration.sh -race -v -timeout 6m -run '^(TestDistributedLoad)$'
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
sh tests/signed-pack.sh
```

### Measured results

- Vet, race, M1 validation, Compose, offline bundle checks, 40 Python
  tests, core profile and supported legacy routes 43/43 passed. The
  strict historical 1.0.0 check still fails on the unmounted
  resolveIncident route, 43/44. Migrations 015 through 026 passed.
  The service suite passed 297 top-level tests, skipped 56 and failed
  zero. Skips include opt-in drills and helpers. Separate counts overlap.
- TestFleetHTTP and TestFleetDrain exercised both versions on two
  replicas. The last ready member enables overlap. A missing target key
  blocks renewal. False producer proof fails. A held JetStream message
  blocks retirement until the acknowledgment floor advances. An expired
  process cannot take a replaced boot's lease. Cross-version retries
  preserve the execution count. Managed key rotation in place returned 403.
- TestDistributedLoad used four HTTP servers, four schedulers and four
  active SDK workers in separate OS processes after one extra worker
  was killed after claim. The saturated tenant received 429 on event 65
  while the other completed. In 60.046 seconds the completed count rose by
  1,361 (22.67/s). Across prefill, window and drain the two lanes admitted
  745 and 682 events. All 1,427 completed. There were 68 concurrent
  duplicate submissions to the peer server with identical run IDs,
  zero client throttle iterations, one expired attempt and one epoch-2
  output. Both WORK and RESULTS durables had zero pending and unacknowledged
  messages after 29.29 seconds of drain. Each lane matched its counts of
  runs, tasks, outputs, firings and completion events to admissions.
- TestPureHandoff used pg_dump and pg_restore into different databases
  in one PostgreSQL 16 cluster and fresh JetStream. The archived event
  returned its original receipt. A lease, a queued task, a waiting map
  and a compensating run resumed. Three outputs and one compensation
  completion were recorded. Corrupt and missing archive rows, wrong
  digest, unknown external write, paused transition with a live claim,
  last attempt, mixed bindings and missing or unknown source evidence
  were rejected. A separate source with a real PubAck and zero SQL
  firings refused sealing and consumed the event afterward. A separate
  empty-cell CLI check exercised repeat seal, source rejection and
  one-time activation of a database clone.
- Independent pack and application overlay passed. The signed-pack
  script initially failed because /var/run/docker.sock was absent.
  A temporary test-only Docker CLI adapter selected the same local
  user's OrbStack Unix socket. Signed execution, orphan cleanup, watcher
  restart and overlay tests passed. No system configuration changed.
  Upgrade and pack tests preceded the last checkpoint-only tightening.
- Claude reviewed source without running tests. Review findings led
  to boot fencing, signed drain and acknowledgment checks, rejection
  of unportable leases, multiple bindings and broker ingress, and
  tests for missing keys and restricted rotation. Final review verified
  the historical key check in installRule and found no remaining
  blocker within these assumptions.

### Limits and next unblocked work

This is local evidence. The load fixture uses a shared PostgreSQL and
JetStream, synthetic echo, library paths and one partition per scheduler.
It does not establish production throughput, weighted fairness or
physical host availability. Online rollout assumes trusted membership,
honest producer stops and durable broker state. Source sealing requires
one offline pure scope and exactly one operator-selected destination.
Each disconnected copy can only enforce its own activation record.
JetStream and completion triggers, external writes and managed fleets
are excluded from transfer. No production deployment or public release.
Next R03 work is an independent destination interlock and broker ingress
inventory before expanding the restore profile.

Local log SHA-256 values follow. Only filtered summaries are exported.

```
2b7408ffb51943bab77d1f2235826d14229eeb15feedadd7d59de44421d62cf0  offline-final-confirm.log
d3f52e311b8de599b4a9d72e0590c7cb2db4de6d771912724534adfd80ca9af5  race-final-confirm.log
0a68a967f89f4917a6cb408853677a9208777c63c1b1b509e074fb664d291b3b  legacy.log
8ef5c8f15ccd07d0b7c88d10d4675772b0e38d7cbdfb51a93aabf89fd162e6ab  service-final.log
ec26471ba8143da407400ac961802c30732739b045f3339ad8d8baa1a7648c36  upgrade-final.log
0219d835ba8970c03de05c9718a5ab53094eff89637a4286d311ee950acdc8fa  multi-confirm.log
b5820b8c67fc70e65543a7f389c47b13b224dea6d2b6d8aa6f659224246cdc9b  checkpoint-final.log
eb934814e279e1a955340b4c97abec566a55947db58aff29f4ea84ffc250747e  cli.log
e2c11b95a6bd35f8ab9e726390b63f4854177e775179d2bdeedbc2a28f872bcb  core.log
fa6f1b57d9b902e1a6f7ec0819f8b038b68a05e162333e94d9c02245cb145e14  signed.log
a2094fa3962b321a050d0f3c3cf8f61c3da0da2d809d2c1e21bc26c16f35223a  signed-orb.log
3755b50088bc54f86c5bd782d456d4001649b8e337b5a1ee7ffa352ef76ece62  pre.log
c7eee631e7ce5eacdc8ffdd93dc9abb6c3a79e0d38fa816597970f0abdfcd2d9  fleet.log
ccaa79e03c186d476d5002912f2db4db672a137a2a159d8b5874a043d8edc73a  restore_review.log
b70c3f1cb876889f517f80e6cde82cb964a2fef796f3e86abace7f06bff9dfc3  review2.log
a2ec35f4f65e40b00c0089ba95905b22e3992ee031fcc533ca70983ad501b64f  confirmation.log
398596cf8c36c76ddacd93e1143f222154d8bbf11d8a669c6ec49065638b89ce  final-review.log
```

## 0.22.0 R03 / K05 — witnessed handoff and event reconciliation

2026-12-28 local integration. Tested implementation
`f0aa612438eb7f25f0c3d95e58399ff6b8b452ba` on `codex/managed-rollout`.
See [ADR-012 and the operating procedure](stabilization/recovery-0.22.0.md).
Evidence is from ephemeral services with synthetic identities and data.

- Migration 027, a separately provisioned witness, Store.PlannedCheckpoint,
  RecoveryCapture, SDK Event.Receipt and the checkpoint CLI bind a sealed
  database to one fresh destination. No new public HTTP operation.
- Real PostgreSQL dumps restored to two databases raced for the same seal.
  Exactly one writer was admitted. A forced local transaction abort after
  the witness commit preserved the winner across reconnect. Verified
  same-target retry, lost activation response, source and losing database
  fences, rejection of an activated clone and same-name recreation.
- Original JetStream had five producer acknowledgments. The checkpoint
  CLI inspected four retained deliveries after one consumer acknowledgment.
  Two distinct events started two roots, a duplicate shared its receipt,
  and two conflicting payloads were quarantined. Two completion firings
  ran on the destination. Redelivery on fresh JetStream added zero runs.
  Both inventory directions are checked using distinct event ID and digest.
  A missing delivery, invalid signature, over-capacity backlog, extra
  SQL receipt or invalid replay-created pool rolled back the seal and left
  the source ready. Capacity must be drained at the source before retry.
- The workflow fixture kept an unknown outcome in INCIDENT. Old login
  failed, a new session completed nested approvals and a parallel join,
  and four executions finished. A missing object reader blocked activation.
  A separately built inspection pack needed its original reader and
  rejected the old worker result while the new lease completed. The
  earlier archive, compensation, window and unknown-effect checks passed.
- Forced RLS and a restrictive INSERT policy were verified by removing
  each property separately in a disposable database. Upgrade 015 through
  027 passed. In an extra copy of the upgrade harness stopped before 027,
  a synthetic 026 seal made 027 fail on database_id NOT NULL under the
  migration role. The old row survived and the new table was absent.
  Do not attempt in-place conversion of an existing 026 handoff.
- Claude reviewed design counterexamples in the existing Orca worker,
  then source and deltas through the existing Commander. Reviews were
  static. The first review blocked on replay safety and ambiguous retry.
  Rechecked eligibility after replay, retained conflicting receipts,
  distinguished an already-active winner, and blocked sealed login and
  readiness. Follow-up found no blocking counterexample within the stated
  assumptions. The final policy-command check and numeric SDK round-trip
  test followed that review. The coordinator ran all executable checks.

### Reproduce

Use the local toolchain, cached modules, Docker images and nats-server.

```sh
export GOTOOLCHAIN=local GOWORK=off GOPROXY=off GONOPROXY=none
git diff --check 19915d1 f0aa612
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 6m -v -run '^Test(PureHandoff|Handoff.*)$'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
sh tests/signed-pack.sh
```

Offline checks passed including 40 Python tests, 93 reviewed hashes and
supported parity 43/43 (36 core, 3 procurement, 4 NewChat). Historical
strict `python3 -B tests/parity.py` still exits 1 at the intentionally
unmounted resolveIncident, 43/44. The service run recorded 299
top-level passes and 61 skips with no failures. Skips include
subprocess entry points, opt-in workloads, browser and edition tests.
Dedicated handoff ran seven top-level tests with no skips. Separate core
and signed pack checks passed. The latter used a temporary CLI adapter
to select the same user's local OrbStack socket in place of the missing
default Docker socket, without changing the gateway or daemon settings.
The auxiliary CLI smoke repeated the seal, rejected source activation,
then resumed and retrieved the activation receipt on a second request.

This is a planned one-time handoff on a single PostgreSQL primary.
The witness survives a workflow restore only. It assumes a trusted
custodian, durable independent witness history, stopped publishers,
complete producer records and honest pure workers. No cluster rewind,
network partition, physical failover, sustained load or production
deployment was tested here. Completion sources cannot change their origin
pin in place. The full-prefix limit is 10,000 deliveries across 64 cuts.
External operations stay on their original provider reconciliation path.
Next R03 work is a verified rolling inventory for larger histories and
independent evidence of producer shutdown. No public release.

Local log digests follow. Only filtered test names and summaries are exported.

```
80838d9c3bf4f8e3b86deefeaee807cc606486965c91f9885beb71907ac225cd  offline-final.log
9100999abd7860d1b4f22eca341b9efaa2d861db0e7ae84cd84f9bef7f4d5265  race-final.log
0a68a967f89f4917a6cb408853677a9208777c63c1b1b509e074fb664d291b3b  legacy.log
a21a44a6eafb44809fc5915c1a4dd8f72b4bc4a04a27a9a49ad3290e9a4fe573  service-final.log
298a6dad52da0e29d4811a7304ea12f40941c5d536ed847a00b1229a4fd9688a  upgrade.log
983840a8d78050473ac77b53e8f1a4cc7f137cdb9f18c02d58fc1c0b45607fac  legacydb.log
28942387e58d7ea4e67e9b1eb0f887ac76a4ef6826b2a70c256b6ba8ea427884  handoff.log
8c6bc1b4d9ef750edeb4407f66df4549d4525d603722b2cb18b9622a39d43127  cli-final.log
3d5301b6a7ee4209c6076abbd04207efd712061176e71663403facc7ce243fa6  core-final.log
60850acaa4be0b909bb1290b09d3b319a2e58c9cf19f6147262c983accc3ef16  signed-orb-final.log
279c87008be2cafd08ee3354fe84ef9d4e3ab9c554f35a0c14d0518cd14699f3  review1.log
ecb0146e4a8f33efb0da0b91e5ebe5f69c4aae753556a4a00363510aba56f710  review2.log
07d034288a0bac58bd17fe9c46369a1d343d3fb02b651b3c3b1f2aa8a44c97e7  final-review.log
```

## 0.23.0 K05 / B03 / R03 — workflow continuity

Local engineering acceptance on 2026-12-28. Implementation `07a6544` plus
checkpoint correction `aae3a2f2c7372b1448a5c6d470ef67f03c793b81` on top of `6be49fb`. See [ADR-013](stabilization/continuity-0.23.0.md).
The existing authenticated recoverWorkflow endpoint adds migrate,
continue and retry. Automatic cuts use the optional TESSORA_CONTINUE_AFTER
threshold. No SQL migration or public OpenAPI change. The separate recovery
request schema and the source review pins have been updated.

### Measured results

- 11 top-level TestSegment cases passed under the race detector against
  ephemeral PostgreSQL 16, SeaweedFS and a local JetStream server.
  An incompatible prefix, earlier version, changed timeout, retired target,
  other namespace, stale revision, locked correlation and absent or mismatched correlation
  could not commit. A migrated run used the new suffix with its prior output
  and deadline intact. A failed insert rolled the entire transfer back.
- A 12-task serial graph produced 11 closed segments and one completion.
  Each segment had at most six history events. The first output survived.
  Late results with fresh IDs targeting closed segments were stale.
  A corrupted predecessor caused one MISSING_EVIDENCE incident. The
  two accepted outputs survived and no third task was dispatched even
  after replay. A separate negative run against 07a6544 reproduced three
  failures in the newly added shape, initiator and missing-row cases.
  All four corruption cases passed on the corrected tree. The negative
  log is pre-fix evidence only. Wait expiry after a transfer fired exactly once.
  Three signals across two automatic cuts still hit the original loop limit.
  A timeout followed by a cut retained the empty wait result.
- Parallel retry preserved the successful sibling and released the join
  once. Unfinished siblings, unknown outcomes, altered attempts and altered
  outputs were rejected. Concurrent identical requests made one successor.
  A fourth retry and reuse of the same key for another intent were denied.
- A subprocess exited at DoubleAck after committing the result. Rebuild
  and delivery two of that same stream sequence retained a single
  successor, a single queued task and the original payload. The successor
  completed and the consumer acknowledgment floor reached that sequence.
- Full service suite with race detection passed 310 top-level tests with
  61 skips. The eleven checks above are included. Separately, all seven
  checkpoint tests passed, as did independent Domain Pack installation on
  the core schema and the subsequent example application regression.
  Counts for separate harnesses are not added to the suite total.
- Formatting, diff checks, Compose parsing, fork validation, vet, standalone
  race suite, offline bundle checks, 40 Python tests and 101 reviewed pins
  passed. Supported legacy profile passed 43/43 with 36 core, three procurement
  and four NewChat operations. The strict historical check still exits 1
  for the deprecated, unmounted resolveIncident operation (43/44).
- Claude reviewed the design in reused Orca task W74. Source reviews in
  Commander were static. Follow-up addressed independent cut budgets,
  preserved wait outcomes, timer eligibility, canonical comparisons and
  timeout evidence. The coordinator ran the tests. Claude's last two
  reviews found no remaining blocker in the four original corrections
  and confirmed the malformed snapshot and missing initiator fixes.
  Commander verified the event-count guard before indexing, the
  deferred timer foreign key, and successful JSONB round trips across
  eleven cuts. Missing evidence requires investigation, not task retry.

### Reproduce

```sh
export GOTOOLCHAIN=local GOWORK=off GOPROXY=off GONOPROXY=none
git diff --check 6be49fb aae3a2f2c7372b1448a5c6d470ef67f03c793b81
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -v -run '^TestSegment'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 6m -v -run '^Test(PureHandoff|Handoff.*)$'
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
```

### Limits and next work

Only independent, eligible roots can switch. Migration requires a single
compatible live signal wait. Automatic cuts are opportunistic. The old
history remains stored. Manual wait transfers are capped at 64 per chain
and confirmed retries at three. Active children, approvals, external
effects and partially settled parallel siblings remain outside this
protocol. No production cutover, host-failure, sustained capacity, browser
or release-signing claim. Next K05 work can extend typed data projections
and bounded reference handling without bringing application logic into
the kernel.

Local log digests follow. Export only test names and summaries.

```
cff0831ad1cc0d203c2c2ebbc6ae8d60c66f9a5e68d533a6ec647f9834cf467e  offline-final.log
a824abc4cd5fb42992f29f817a5523aad4243e4562544b66ebf49b2a06db3ebc  race-final.log
0a68a967f89f4917a6cb408853677a9208777c63c1b1b509e074fb664d291b3b  legacy.log
faa4cb87077d9c5656dd0d433489ab1b546799336f4c1e8f21050c6ed9d66e95  service-final.log
8e7c6e4aeddeab65f7b20f5329e11649a185b6a1172f3b525c6b3ee8aab177ee  finaltarget.log
4b59675ee19388618773f70d0a6155acab04e62d703df35894b51ae1e5701b4e  handoff.log
fae678dc44490753500ff97ff5e4e6d269f8d25b92a3c510e7af6d9867521c06  core.log
dee908bf28224d0e945318ad1f15f708c412cafb16fbeb7d7aa8f2baf2cdd0b5  review1.log
f3365c988e69ce22666775f852ccd78d0a8fefea0a61886352f4d8191ce9b1f6  review2.log
ef91bc121df12c481d618ee84ced76fb5eba14159651a82ea1ff748710070be0  final-review.log
583e59e8c42b0c465535aaf53b63af658188aee414fb5528cb6b85c293d5e431  delta-review.log
d1664677c26ac62820fa5213ef7feaec91039d2daa887926056529a83b59819e  negative.log
126030064067829126dfb36e455fcc353641c74003d5d462bb4a751a414a186d  evidence-review.log
```

## 0.24.0 K05 · Typed dataflow and retained workflow inputs

2026-12-28. Local integration on `codex/managed-rollout` from `a664137`.
Implementation `416a97ebdcce8a74c956e65e2b95719041a12123`. [ADR-014 and usage](stabilization/dataflow-0.24.0.md)
describe the opt-in data declaration, Go Pack ports, task input reader,
two execution API routes and PostgreSQL migration 028. Existing workflow
graphs and the frozen legacy API inventory keep their earlier wire forms.

### Evidence

* The compiler and SDK tests cover closed nested values, typed producer
  paths, invalid projections, missing versus explicit null, false, zero,
  bounded defaults, changed readers, both parallel completion orders,
  digest mismatch and refused redirect. The live transport tests verified
  an HTTP upload and JetStream task reading 125,014 bytes of JSON while
  keeping the dispatch below 64 KiB. A separate 160,000-byte fixture
  survived renewal and selective retry. Cross-scope, wrong worker, changed
  descriptor, stale attempt, tampered bytes and revoked access failed.
* The wait migration test aged an input by two days, denied a fresh
  attachment, rejected a changed default and preserved the pin through
  migration and automatic continuation. Three runs shared the input.
  The first draft of this test filtered for a root text field absent from
  this fixture. The corrected lookup inspects the queued task and the final
  persisted output. The migration drill removed only expired unpinned data.
  Seven isolated handoff tests passed including rejection of a restored
  database missing an object. Six core and application checks also passed.
* Service-backed race run on disposable PostgreSQL 16, SeaweedFS and
  JetStream passed 319 top-level tests including nine TestDataflow
  cases. 61 top-level tests skipped in this mode, including dedicated
  harnesses, edition fixtures, browsers and sustained load. Counts are
  per invocation. Specialized runs are recorded separately.
* gofmt, diff checks, vet, standalone race run, both CLI examples,
  declaration schema, offline verifier, 40 Python tests and core profile
  passed. Initial registration drift was resolved by recording exactly
  two new routes and one fallback. Compose mount inspection exposed a
  duplicate init target. Rendered migration 028, isolation and login binding
  now have separate targets. Supported contract parity passed 43/43.
  Historical strict parity still fails 43/44 for retired resolveIncident.
* Existing Orca Claude tab W75 reviewed the design. Claude CLI in Commander
  statically reviewed types and storage and rechecked the fixes. No blocking
  finding remained in reviewed excerpts. The previous SDK limited short
  ports to string and boolean. Artifact outputs fail task validation.
  PostgreSQL enforces a non-cascading pin foreign key. The maintainer
  respects restore fences. Claude did not run the tests.

### Reproduce locally

```sh
export GOFLAGS=-p=3 GOTOOLCHAIN=local GOWORK=off GOPROXY=off GONOPROXY=none GOMAXPROCS=4
git diff --check
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
go vet ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
go run ./cmd/tessora validate examples/dataflow.yaml
go test -race -count=1 ./...
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 4m -v -run '^TestDataflow'
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 6m -v -run '^Test(PureHandoff|Handoff.*)$'
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
```

### Limits and next work

Bounded input objects only. Eight top-level references at most and
1 MiB per object. No external streaming, output-object creation, trigger
or child attachments, automatic unpin or tenant storage quotas. Reads
hold the run lock while validating and auditing. Next K05 work can add
quota accounting and retention-aware unpinning with recovery tests.
No deployment, release signing, host failure or sustained load claim.

Local SHA-256 log digests follow. Export only summaries and test names.

```
6a9dc7b92749c87eb12a853c1f4e5c73c34bc0e71bd8c4579b67a22b822bcde5  offline-verified.log
9c276cab4d7f577df025f704f944f3f2e47afa87101a1eb5385ca025ea63d9d1  race-verified.log
0a68a967f89f4917a6cb408853677a9208777c63c1b1b509e074fb664d291b3b  legacy.log
f8246868a7cf1ff9c5b84817e8af56170124aeab60346dee31e05684252c42e8  service-verified.log
83ca9d4353039f9097ed44c291a1681923b4019d211645ece2ec90e440c5158a  finaltarget.log
18b3176818180587f3f39cf4601d3b09991985f00b463b1a457d0d03db4c31d8  typed-final.log
38673f525d8019f631ee916f39c4d6083fa74bc0a24cf07b34c2745c3fc06344  handoff.log
669ff4a9fb5903885154c1e1d481a491667bbde790ab072ab350c3d303133e29  core.log
cb4d244f1e8b62fccd9dadaa2276fbd629da81779762ff59a1747d4434ce6c9a  upgrade-final.log
903f491cb8a98e76b56ec4d016cab9d00a300fd7680b9c2bd84dc6894ade28df  registration.log
20b7d5db4a7e4ea441e6d171c7511a1bcc936a74dd64683431a194cb91df283a  compose.log
a49db7b6527a5b1005b3626ec8d1bd4ba0f123d83478814245b6dfc89ac60279  typing-review.log
69ee8bd67d9970199c510fb153b7b154d824dc6d7a534398e524609c43a2ed88  objects-review.log
96088289ffb3a61721f67f3b0a685ee1c3bb9a625edee0eacf49e472e612297d  final-review.log
```

## 0.25.0 K05 / B03 · Generic workflow control

2026-12-28. Local integration on `codex/managed-rollout` from `f7deb9e`.
Implementation `f19674dc8abfe72806f91cf287be545da5787db4`. [ADR-015 and usage](stabilization/control-0.25.0.md)
define the opt-in control schema, deterministic expressions, bounded
iteration, fork-scoped variables and the control digest in persisted
snapshots and history. No new storage migration or HTTP route.

### Evidence

* The compiler and reducer checks exercised both parallel completion
  orders, explicit merge selection, a direct branch into a loop barrier,
  nested cancellation and late results, null versus missing, short-circuit
  comparisons, nested loops, empty collections, break, continue and limits.
  Replaying the first task after the second iteration accepts its original
  output and rejects the newer value. Oversized fork frames leave the
  previous digest intact.
* On PostgreSQL 16 and JetStream a subprocess committed an iteration and
  exited before acknowledging its result. Redelivery of the same stream
  sequence was delivery two. After rebuild there was one queued successor,
  exactly two saves, count two, last value two and the original execution
  ID. Retrying a known failure reissued only the second item. An unknown
  outcome stayed in incident handling and the outbox stayed at two.
  Changing the persisted count caused an evidence error.
* A Do While signal wait rejected cross-release migration. The first
  signal split the run with one live timer. The next signal completed it
  with two consumed signals and no live timers. These are fixture-backed
  local observations with isolated PostgreSQL, SeaweedFS and JetStream.
* The service race run passed 332 top-level tests, including 13 control
  cases. 61 skipped in this mode. Dedicated subcommands covered seven
  handoff tests and six independent Pack and application checks. Counts
  remain separate per invocation. Browser, edition and sustained-load
  harnesses were outside this slice.
* Formatting, diff checks, Compose rendering, three CLI examples, vet,
  standalone race run, offline verifier, schema validation, 40 Python tests,
  core profile and supported parity passed. Baseline strict parity remains
  43/44 due to retired resolveIncident. Supported parity is 43/43.
* W76 in the existing Orca Claude tab assessed design counterexamples.
  Claude CLI in Commander reviewed compiler and runtime excerpts, then
  reviewed the changes. No blocker remained in the excerpts.
  The fixes cover direct loop joins, contested writes, restoring the last
  sealed frame on size failure, and checking the plan digest before
  continuation. A separate Go test overlay in the local evidence bundle
  verified the opposite any-join order, an incident before a sibling
  dispatch and rejection of an array of artifact references.
  All 120 tracked implementation hashes matched.
  Commander ran all tests.

### Reproduce locally

```sh
export GOFLAGS=-p=3 GOTOOLCHAIN=local GOWORK=off GOPROXY=off GONOPROXY=none GOMAXPROCS=4
git diff --check
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
go run ./cmd/tessora validate examples/dataflow.yaml
go run ./cmd/tessora validate examples/control.yaml
go vet ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B - <<'PY'
from pathlib import Path
import yaml, json, jsonschema
schema=json.loads(Path('contracts/workflow-control.schema.json').read_text())
jsonschema.Draft202012Validator.check_schema(schema)
doc=yaml.safe_load(Path('examples/control.yaml').read_text())
jsonschema.validate(doc,schema)
for k in ('control','data'):
    assert not jsonschema.Draft202012Validator(schema).is_valid({key:val for key,val in doc.items() if key!=k})
print('PASS control schema and example, missing control/data denied')
PY
go test -race -count=1 ./...
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 6m -v -run '^Test(PureHandoff|Handoff.*)$'
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
go test -count=1 -race -v -run '^TestControl' ./internal/compiler
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 4m -v -run '^TestControl'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
```

### Limits and next work

The control profile uses scalar variables and sequential iteration.
Its pure workers and typed waits can resume under the pinned plan.
Cross-release migration, effectful steps, child calls, human actions
and parallel Map inside the new profile remain excluded. The earlier
profiles retain their separate capabilities. Next K05 work can extend
typed bindings to child workflows and bounded parallel Map with explicit
result ordering and per-item recovery. Deployment, signing, physical host
failure and sustained load were not assessed.

Local SHA-256 digests follow. Share summaries and test names only.

```
63846ea3240bd2bcaaa735ceaa95dad0427aaad304e0cee7465912530fb14110  offline-verified.log
d084695831add934931b48526cdba12565487a5f10097912889566b6e80c5b47  race-verified.log
0a68a967f89f4917a6cb408853677a9208777c63c1b1b509e074fb664d291b3b  legacy.log
e4482c0181db4752ad73b92b55642eae071cbfd268b348c3d301bf6ad9043d08  service-verified.log
59bc99b25c594c4aa8f63fefb32d8c79282e705444d1bb5ed25523d8bb7c64d9  unit3.log
75e5a272adaa087bffc41a2961937ed51aea5ae24de7c1bec653eb3ea01d1b52  target2.log
0b945cf9b09b48863a8f4efae8eef3cd49ba6ae837ed4333810ca5e3a3d8bf56  handoff-verified.log
119fcec5b639e57c98d5fa99e1a08ba60b35047b5adab4dc232cf6cf01183c49  core-verified.log
bd5cbd16866092716cc74d6e92d2c5a182f27f74a3526952f587c213525a32e2  compiler-review.log
22ec6ded5d39495ea05669290940bcb8d3f569b5f56f0ee82cfa0fb6c8393aa4  runtime-review.log
4e0140ec9fa13bab3e37193a8b27f5526822a803d360dcf8a0f9bf73273a27fe  final-review.log
3c79d59cd7f28fdc5cbfcca5071bd74e27a2bdae89c7db9f3a8bfc5bf1960953  edges.log
```

## 0.26.0 K05 / B03 · Typed subworkflows and parallel collections

2026-12-28. Local integration on codex/managed-rollout from 59b1297.
The tested implementation is `3de5fcf63a553160280d9dfb3250d1cf7883ae11`.
[ADR-016 and the examples](stabilization/composition-0.26.0.md) document
the typed control schema addition. Call and Map use published release
digests, typed input projection and declared successful result fields.
The existing child generation table, timers and operator API provide
bounded, ordered recovery without a new migration.

The service run passed 343 top-level tests and skipped 61. Its 11
composition tests passed, including 3 compiler and 8 transport tests.
Separate lanes passed 7 handoff tests and 6 independent pack and application
tests. Counts describe invocations and can overlap. The local race run,
vet, Compose validation, five CLI validations, offline verifier, 40 Python
tests, control schema checks and core profile passed. Current route parity
passed 43/43. Historical 1.0.0 parity remains 43/44 with the deprecated
resolveIncident route absent. The default parity check still exits 1.

PostgreSQL and JetStream tests used disposable local fixtures. A five-item
Map completed in groups of two, two and one in both completion orders with
a scheduler rebuild between items. The broker case replayed both results
after negative acknowledgements and checked the final acknowledgement
floor and output counts under concurrent processing. Other cases exercised
empty input, re-entry with defaults, two failures in one batch, old attempts,
unknown results, deadlines, disabled recovery, namespace mismatch,
over-limit output and inconsistent history. No raw service logs are bundled.

The existing Claude tab provided a design review. Commander used Claude CLI
for read-only review of selected implementation and test excerpts. The
review prompted a per-child normalized input digest and bounded retention
of summaries. A PostgreSQL counterexample first reproduced a missing
evidence check when a completed child was relabelled FAILED in both state
and snapshot. The final query checks terminal history against both status
and output. The regression passed and Claude confirmed the specific fix.
The compiler rejects compensation on typed calls, so their children cannot
build an undo stack via legacy calls. Two additional overlay probes in the
Commander bundle exercised nested call → Map → Map with seven completed
runs, rejection of a distinct compensation pin and zero restart events or
pending timers after the forged status. Claude did not run the tests.

Reproduce from this implementation with Docker, Go, nats-server and the
offline Python dependencies installed. The bundle's review.md reproduces
the additional probes.

```sh
export GOFLAGS=-p=3 GOTOOLCHAIN=local GOWORK=off GOPROXY=off GONOPROXY=none GOMAXPROCS=4
go test -race -count=1 -v -run '^TestComposition' ./internal/compiler
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 4m -v -run '^TestComposition'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
git diff --check
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
go run ./cmd/tessora validate examples/dataflow.yaml
go run ./cmd/tessora validate examples/control.yaml
go run ./cmd/tessora validate examples/echo-row.yaml
go run ./cmd/tessora validate examples/ordered-batch.yaml
go vet ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B - <<'PY'
from pathlib import Path
import yaml, json, jsonschema
schema=json.loads(Path('contracts/workflow-control.schema.json').read_text())
jsonschema.Draft202012Validator.check_schema(schema)
doc=yaml.safe_load(Path('examples/ordered-batch.yaml').read_text())
jsonschema.validate(doc,schema)
for k in ('control','data'):
    assert not jsonschema.Draft202012Validator(schema).is_valid({key:val for key,val in doc.items() if key!=k})
print('PASS control schema and example, missing control/data denied')
PY
go test -race -count=1 ./...
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 6m -v -run '^Test(PureHandoff|Handoff.*)$'
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
```

The result covers local engine integration. It excludes deployment,
signing, browser checks, long-running load and physical failure tests.
Only successful batches emit results. Operator restart requires a confirmed
pure leaf failure. Next K05 work can extend checkpoint and continuation
support to child barriers while retaining pins, generations and deadlines.

Local SHA-256 digests follow.

```
b6d4ddb69925e22c3160747a57b8fa7520e38c32a3b245bf73504d56849235a2  offline-verified.log
07bdd0c33400dbff65069ff3945354e6b7b00767d73a271808dc05cc8e837481  race-verified.log
0a68a967f89f4917a6cb408853677a9208777c63c1b1b509e074fb664d291b3b  legacy.log
580ac4e125f23a4cff29ba4a20a4cc2f9715a23e4fef2ab5daa887240939ce71  service-verified.log
80f381fffe461ad865a9eda08c5f16b2dc29a72263be1ce10573eac6247beea9  unit-final.log
d3e8298690e680c6ea994324d8a9072ccc119569ceb846b69dbbe66075fe7f36  target-final.log
ae859d80858c383e6ffc80d5df78919716043dc040d56d63bb62e97451d1949e  status-red.log
9b0d4ec976dcce9feaf1010320f810873e3b6c367e3f0d9cb79b507e851b040d  handoff-verified.log
3476903104e9eef688435077aab076ee9a7890d89464e6e9fdc1940667cef9db  core-verified.log
58c49c1106e1df722dd526b2352538e51bbe8ea9eaf95e38342b3a99c030cbcd  types.log
caa1761a43b337c8419cfc2b89b0175d5c5cb680e17514c9ed6bb1f823821024  storage.log
de596d96b8fa1fac52311ba64a58ae68ae12d4063191dae3b80f372721b9a6d5  final-review.log
dfd91f42ec2a6676507e8ac9a4e209a4357056a2ce5c0dc748a5bd42f627bdb7  delta.log
43cdd4bc4baa69bc262f0c2993a88b4f8dff9f054d0629eefaa00520a052de01  extra/edges.log
```

## 0.27.0 K05 / B03 · Checkpoints at settled child barriers

2026-12-28. Local implementation 08dbf53a67fde1b924c4e240575ca9bfa9d3e57f on bb930df.
See [ADR-017](stabilization/barriers-0.27.0.md) for operation and downgrade limits.
A root waiting on a typed call or a bounded Map may continue on the same
release after a successful batch. Segment.Barrier carries the visit, absolute
deadline and ordered results. WAIT_OPENED records the carried count. The
existing recovery command and automatic event threshold share the scoped
transaction that closes the predecessor, creates the successor and moves
the timer. Child attempts and receipts remain with their original segment.
No new API, database migration, domain dependency or worker protocol.

The baseline failed manual and automatic continuation. Intermediate guard
tests caught altered root input and an open fork. Both now block the cut.
Seven TestBarrier cases passed against PostgreSQL 16 and JetStream with the
race detector. A scheduler stopped before COMMIT left the original wait intact.
After a consumer exited between commit and DoubleAck, competing ticks and
redelivery produced one continuation and ordered output. The five-item Map
preserved the deadline over two cuts and restarted only the failed item.
The service run passed 350 top-level tests including those seven, with 61
skips. Separate handoff and isolated core runs passed 7 and 6 tests.
Go vet, Go race tests, Compose config, four CLI validations, offline verification,
40 Python tests, core profile and supported route parity (43/43) passed.
The historical strict profile still fails at 43/44 because resolveIncident
is retired (legacy.log).

Claude reviewed the design in the existing Orca tab and code in three static
passes via Commander. Commander executed the checks. Five additional overlay
probes passed for overflow, cancellation, loop reentry, lease expiry and
sibling failure. A lost sibling's lease expired and its replacement succeeded
while the first item awaited restart. The subsequent cut left no open attempts.
The local evidence bundle includes the overlay and reproduction in review.md.

Live children, unresolved failures, open forks and external writes cannot be
transferred. The aggregate remains bounded at 64 KiB. No physical failover,
long soak, browser, deployment or release qualification was performed.
Next K05 work is chain-wide progress inspection and retention of checkpoints
without discarding pinned evidence.

Reproduce from the implementation tree with cached dependencies, local Docker
and nats-server.

```sh
export GOFLAGS=-p=3 GOTOOLCHAIN=local GOWORK=off GOPROXY=off GONOPROXY=none GOMAXPROCS=4
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -count=1 -timeout 4m -v -run '^TestBarrier'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
git diff --check
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
go run ./cmd/tessora validate examples/control.yaml
go run ./cmd/tessora validate examples/echo-row.yaml
go run ./cmd/tessora validate examples/ordered-batch.yaml
go vet ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
go test -race -count=1 ./...
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 6m -v -run '^Test(PureHandoff|Handoff.*)$'
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
```

Local log SHA-256 digests

```
d2207e279b6d8c9ad1a4a9cc65e42af88982f0d010d848f9e8c0f1041ce5cf6d  offline.log
36e86c8ea21381a3ad6ccec34104c9153927a313397e64f43ba3817fa8ce3024  race.log
0a68a967f89f4917a6cb408853677a9208777c63c1b1b509e074fb664d291b3b  legacy.log
95d52ac92b3f5a97bf28f9aeaec43bfebcf621affb29a388621fb71f8b1d670f  service.log
4acf968d2185781a50f6e45b3d4a6c92738e2f61676cbdfb7d93b79c2366037c  handoff.log
03013d80f8b70ef6a261dacfb273ebfa0ac064665cdd5c72e610e7e1d5777409  core.log
17ed1a231dc893e74704b237fc384b5e1727c54d21ea294dba58d2c53dbb8b68  baseline.log
3a25317af927495cfb4425cf1abd46ac00003ba401df48a52ba2e5874402dca0  guard.log
2d017a44b0c3efd0b24339fcac0f9e6d710d7d8a34e1c7245b512d2adaf7f96c  guard2.log
bfeb7e5e3c6e577b781ad92bd2d0185cc6dcf81956a9774c05ca759e02d1ef06  probe.log
b061f36dc8ed27839b51cc5da65a4eda7ccf4fb1c2f3d91d0e16958355e6feaf  first.log
62484b7190e35cf305d2380503a9383a99dc54b56e588d766c9f2e6d4117410c  review.log
18289594782c355ff8b10cacf6a93bf649d1c3dfb107afafe6b26dd53fa75b49  delta.log
```

## 0.28.0 K05 / B03 · Workflow chains and reversible history retention

2026-12-28. Local implementation 4766c5b97d6bc57c66045fa51e0aa096058f846d on c628699.
[ADR-018](stabilization/chain-0.28.0.md) extends the recovery command
with trace, compact and a keep count. The operator can inspect a scoped
root chain from any generation without locking the active run. A completed
tail serializes retention choices under READ COMMITTED. An audit revision
protects the decision even after restoration to an earlier layout. Replace
only duplicate predecessor Events with a digest and rebuild from history.
No migration, new worker authority, change to the event ledger or domain logic.

Before implementation the two new entry tests returned HTTP 422. An
intermediate build accepted a terminal input changed in both the run and
snapshot. The final version compares across generations and checks terminal
output against the completion event. Standalone tests exercise branch and
seal integrity, sibling links, dropped history, lost leases, pending work,
operator separation, expiry of old decisions and active reader concurrency.
A forced duplicate audit event after the snapshot and receipt writes rolled
both back. Concurrent same-key retry returned a single decision. A migrated
workflow kept three pins to the original 80,000-byte object after compaction.

Commander executed the following local checks with disposable PostgreSQL 16,
SeaweedFS and JetStream. The service run passed 358 top-level tests and skipped 61.
The separate focused run passed 27 with no skips, including eight TestChain
groups and 13 TestChainEvidence subcases. These overlap the full run.
Seven handoff tests and six isolated core and application tests passed.
Go vet, Go race tests, Compose config, four CLI validations, offline
verification, 40 Python tests, core profile and 127 source pins passed.
The supported route inventory passed 43/43. Historical strict parity
(`python3 -B tests/parity.py --write`) still exits 1 at 43/44 for the
retired resolveIncident operation. No route was re-enabled.

Measurement on a synthetic 12-generation chain with two predecessors kept
in full and nine compacted is in checked-probe.log. The sum of JSON text
lengths changed from 29,890 to 19,556 bytes. The sum of pg_column_size for
the snapshot columns changed from 19,822 to 18,822 bytes. The full history
digest stayed unchanged, all restored snapshots matched and dispatch and
output counts stayed at 12. The Commander evidence bundle includes the Go
overlay and reproduction. These numbers do not measure disk reclamation.

Claude reviewed design counterexamples in the existing Orca tab W79 and
performed static source reviews via Commander. Changes included checking
a current fingerprint for the child incident rejection, measuring the limit
per segment, avoiding active row locks, tracking retention decisions and
rejecting stale fingerprints after rehydration. The final isolation check
and explicit cycle classification were tested by Commander after that review.
Cross-namespace requests returned 404. The review did not run tests.

Reproduce from the implementation tree with cached modules and Python
packages, local Docker and nats-server.

```sh
export GOFLAGS=-p=3 GOTOOLCHAIN=local GOWORK=off GOPROXY=off GONOPROXY=none GOMAXPROCS=4
git diff --check
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
go run ./cmd/tessora validate examples/control.yaml
go run ./cmd/tessora validate examples/echo-row.yaml
go run ./cmd/tessora validate examples/ordered-batch.yaml
go vet ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
go test -race -count=1 ./...
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 8m -v
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 6m -v -run '^Test(PureHandoff|Handoff.*)$'
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -count=1 -timeout 5m -v -run '^Test(Chain|DataflowMigration|Barrier|Segment)'
```

The chain view is bounded to 4096 segments and 64 MiB per reconstructed
snapshot before Go decoding. Active, failed and ambiguous trees retain all
copies, including superseded child incidents. No automatic deletion, production
capacity, physical failover, signing or release claim. Next K05 work is indexed
and paginated inspection for larger chains with stable retention revisions.

Local log SHA-256 digests

```
195821e046ae31b70205337a66ed4cc385d407b64838aefec55adc56cd09f168  checked-offline.log
50be8dc757cadaa588687a38036a59c9672520f10c92a085c1224aca1dbedccd  checked-race.log
0a68a967f89f4917a6cb408853677a9208777c63c1b1b509e074fb664d291b3b  legacy.log
46a0fa193df52be9c73dd70fffd482dbe03fe89e0f9fb86f32fa4525af9e54f8  checked-service.log
cf6411168cb930b07f2d96657444cb2e6e3aae09fa0c3865b8926f7df064843f  checked-handoff.log
378623dd82b1246280c7db816c9bcf20afe83ec520c471fe8eac7adec597e2f2  checked-core.log
4c07a26e61c6d2818ae2629706f94e7027ea200fc674ca62c00d0bc336161177  checked-focus.log
f0b7707a70d4f9775b325894ae7c2fc619f1656dac11b2f19e45301b0f240e06  checked-probe.log
33f27cc132348874ae114a2a632be7d8e5f9a6cc0ec777dca40b1f8c84e21388  red.log
d01c643ebf97a17ac955ae68eddf6076c9180808b570db5bff160193c440b30c  negative.log
6a59943c497c6b0c523d705dd1fc2b56063efdcdfa6b9bae4f90841cb1fad9d7  first.log
d10b95010d7f7a497942732638603a57d7a4c2f3472698a3abecee8f37170b44  delta.log
0d2000b824cf062d5f3af4339ae04c5a3084057220bdc430d5eebca6b6508386  final-review.log
```

## 0.29.0 K05 / B03 · Indexed long workflows and resumable retention

2026-12-29. Local implementation 0f698439daba672acc5380814cd81bcf1807ff06 on 68aaba3.
[ADR-019](stabilization/long-chains-0.29.0.md) and
[recoverWorkflow](../contracts/workflow-recovery.schema.json) add scoped
segments, events, compactBatch and abortBatch. No new worker permission,
domain rule or runtime iteration budget. Migration 029 adds indexed
positions, generated reverse link keys and append-only progress. Apply
with old writers drained, refresh login policies and run scoped backfill.
The planned handoff inventory covers both tables. Keep keys and history
together. Recovery checks index completeness before republishing work.

Claude W80 used its existing Orca tab for design counterexamples. Claude
CLI in Commander reviewed the implementation and the revisions read-only.
The review identified an upgrade gap and a possible same-sequence fork
after restore. Rebuild now checks positions even with the feature disabled.
Tests exercise missing positions, repeated backfill, a changed prefix,
same-key retries, distinct keys racing on a stale target, audit failure,
interruption and restart with a separate pool. Manual and automatic cuts
apply the child exclusion. The tail lock precedes the target check. The
target includes epoch, phase and next generation. Accepted batches including
abort advance the audit revision. Stopping preserves committed batches.

The review also raised retained child effects. PrepareEffects excludes
children and the example adapter creates separate service executions.
A different case was reproducible for a completed tail. TestChainLateEffect
prepared a series after preflight and received 200 on the first apply.
The revised apply checks the tail tree on every write under the same lock
as the decision. The counterexample now returns 409 without changing a
snapshot or advancing progress. Claude confirmed this exclusion in the last static review. No external
submission is required. If eligibility changes partway through apply, prior
committed batches remain readable. Stop the job with abortBatch.

Commander measured local PostgreSQL results. The original expression
indexes left the JSON field comparison as a filter under RLS. The initial
scale run was stopped after compaction to replace those indexes with
generated-column probes. A redundant run was stopped after the last guard change. Only the final completed run is reported below.
This fixture loads synthetic sealed history with two events per generation,
then walks every segment and event in order. It checks the original
authoritative history digest after both operations and the snapshot digest
after restoration. While an actual PostgreSQL lock blocks the first apply
batch, reads and a separate live Map complete. Another real echo run completes
while restore waits. All use the same tenant and namespace.

```
synthetic 10001 generations indexed in 2m21.138736334s including fixture
seek from 5000 to 9876 1.015207375s
read and live execution with blocked batch keep=0 elapsed=2.4196165s
keep 0 changed 10000 in 80 requests 39.988373041s
segments read 10001 in 10.693609166s
events read 20002 in 11.586595s
read and live execution with blocked batch keep=10001 elapsed=1.093615042s
keep 10001 changed 10000 in 80 requests 34.32657275s
```

Top-level test counts overlap across these invocations.

- Isolated service regression with race detection over two invocations,
  367 passed, 62 skipped.
  The earlier tree before the last apply guard passed 366 and skipped
  62 in a single run. On the final tree the package-wide eight minute
  deadline expired one second into TestDomainPackRelease after 243 passes
  and 45 skips across packages. No assertion failed. A fresh isolated run
  selected all 141 remaining transport tests starting at that test. Comparing
  test names gives the complete earlier inventory plus TestChainLateEffect.
  The second run passed 124 and skipped 17. It used the same isolated
  service script with -timeout 30m and an anchored alternation generated
  from go test -race -list '^Test' ./internal/transport starting at
  TestDomainPackRelease, inclusive. Both test orders used Go race detection.
  No duplicate passes are counted. No claim of a single uninterrupted run.
- Chain, segment, migration and barrier focus, 36 passed, 1 skipped.
  TestChainScale is opt-in and passed separately.
- Handoff, 7 passed, 0 skipped. Independent core and pack, 6 passed, 0 skipped.
  Those dedicated runs preceded the last apply-only guard.
- Upgrade 015 through 029 passed as a restricted migration role, including
  duplicate backfill, service exclusion, immutability and a second tenant.
- gofmt, diff checks, Docker Compose config, fork/control/echo-row/ordered-batch
  validation, vet, go test -race -count=1 ./..., offline verification, 40 Python
  tests, core profile and supported parity 43/43 passed. Frozen legacy parity
  remains 43/44 because resolveIncident is retired.

Reproduce from the checkout with local images and nats-server.

```sh
export GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GOWORK=off GOMAXPROCS=4 GOFLAGS=-p=3
git diff --check
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
go run ./cmd/tessora validate examples/control.yaml
go run ./cmd/tessora validate examples/echo-row.yaml
go run ./cmd/tessora validate examples/ordered-batch.yaml
go vet ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
go test -race -count=1 ./...
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 30m -v
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 6m -v -run '^Test(PureHandoff|Handoff.*)$'
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 6m -v -run '^Test(Chain|DataflowMigration|Barrier|Segment)'
TESSORA_CHAIN_SCALE=1 TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 12m -v -run '^TestChainScale$'
```

These are local fixture measurements. No production throughput, long soak,
host-failure, old-database PITR, deployment, signing or release claim.
The scope check can scan history at startup. Every page validates its
local range and neighboring seals. Very dense individual generations
still cost a full per-segment reconstruction. Next K05 work is bounded
event reads inside a dense generation with long-duration mixed load.

Local log SHA-256 digests

```
20bfc7b58f6b20c6a75a25dbeabe3000a168debb9aedacf3a589944e5c466934  accepted-offline.log
1147f5230034bec926179bbb40685d0f3741b2b62f9beb34a998b2b18ade2f8d  accepted-race.log
f58eb1a124376ef5b47e9f6068ba0f7a80e364bbcb2bcee0d12c04afe520c7e5  accepted-service.log
3d5c7da3ff70ec0e441c3971e09873d365debfac3294c4dd7d4f86698b51021e  resume.log
1b023ab7f32a5505b2cfadc31c1376e76b6d767ec99ea9d0ddb4d087bc43f4d6  final-service.log
a5fa004f0e452addfe595667b7bb088217932549cfff63e247d4c62d94a9da25  final-core.log
c3bc109da940224b707328f4fa7cd7f7b217d488f5c4dad6d891f99b4268c8b2  final-handoff.log
78e21cbedc4c3d430ccfc9e5db79fd28a65816a59add525af43d8d755bb13669  upgrade.log
715c98ecf99d8de2a25749fe9cf8296b0714fd130e74cd68cc7705a5685c4f41  accepted-focus.log
fdac336c8fde3fc748e1e1f4e4b7c967dfb95076f63151da431fb04ad53a4d98  accepted-scale.log
0a68a967f89f4917a6cb408853677a9208777c63c1b1b509e074fb664d291b3b  legacy.log
38e2104a4a0a10ba0a5d14e77c5ed7cedfcf8b135bfd5414d778307a1530b66d  review.log
67ef57f59b8dc574d34168d25e59835e719660df3a3df3d5a4f0f1b1d1ac2de0  delta.log
02153c206507af51f2299997091b6de4110cc8cb81dfc76af16929e1ff43b621  final-review.log
63a7dd99b57c7a3a36e59ca897bf5c63564209b9f604ce1b0cb5f0ee0bc1801e  closure.log
4fec2392242acea3d7e7cdfb70a8c40c380dd644ca3204bcf2534c919f34c46e  tail-review.log
8ffd30bad5bda928ef573c43f40a5a7b78109e9b54a89153e443ccc0398af138  late-before.log
```

## 2026-12-29 · K05 / B03 · 0.30.0 dense event history and background retention

Local integration on codex/managed-rollout from 904afdd. Implementation
and guide 153b61a0245603badf2cadabd910fd3a7646ad4e. No production rollout.
See [ADR-020](stabilization/dense-history-0.30.0.md) for compatibility,
ownership, recovery and the 030 exclusive table rewrite.

### Behavior and counterexamples

The existing events operation now checks a signed view of a verified
generation and its neighbors. Stable pages use ordered sequence ranges
and an incremental keyed prefix. First reads, old cursors and changed
layouts still validate against authoritative history. The cold path keeps
the 64 MiB frame guard. Startup uses a partial index for structural events
and checks both directions. A separate chain-maintainer process executes
one authorized decision, with deterministic request keys and durable
server receipts. It neither chooses chains nor removes ledger rows.

Claude returned a design pre-review on the existing Orca tab and reviewed
the code and fixes statically in Commander. TestDenseTruncateGuard and
TestDenseConcurrentAppend reproduced failures before the fixes. Both now
pass. A statement trigger rejects TRUNCATE. A normal append racing the
header yields REVISION_CONFLICT and the same cursor resumes without an
evidence incident. Mutating a consumed event invalidates the view. A
trace probe after a pool reset observed ten ranges, seventy event rows
and no second frame load until the layout changed. The HTTPS job tests
cover interruption, a lost response after commit, restart, restore,
abort and authorization failure.

### Local evidence

- Compose init order 029 through 032, four graph validations, go vet,
  offline bundle checks, 40 Python tests, core profile and Go race
  suite passed. Supported legacy parity 43/43. Frozen 1.0.0 remains
  43/44 with resolveIncident retired.
- Service harness 374 top-level passes and 63 skips. This includes
  TestUpgrade calling the control migrate function twice under the
  staging migration role. The separate SQL drill stamped existing runs.
  The dense/chain race selection recorded 43 passes and one opt-in skip
  (TestChainScale passed separately). Independent packs 6 passes and
  handoff 7 passes. Counts overlap between runs. Skips are not passes.
- Synthetic PostgreSQL data under the race detector on tmpfs. One
  generation of 100,000 events read in 391 pages, 27.022 s total.
  Scoped rebuild 90.529 ms. Cold page 7.252 s, warm p50 14.362 ms,
  p99 316.660 ms. Checked every sequence, event type and output shape.
  Separately, 10,001 generations and 20,002 events, seek from 5000 to
  9876 in 161.671 ms. Compaction and restore each changed 10,000
  generations in 80 calls (21.033 s and 15.721 s).
- Paced mixed exercise on tmpfs with PostgreSQL and JetStream, race
  detector enabled. Two active tenants plus a third reading 100,000
  ordered synthetic events. Duration 30m0.073983917s, 594 cycles,
  5940 roots, 5940 results, 4158 scheduler rounds, cycle p99
  4.102974958s, longest 8.179131916s. Both receiver kills landed between
  commit and ACK, with zero broker backlog at completion.
- Excluded the interrupted pre-fix run (deadline at cycle 182) and a
  disk-backed run that failed the hard-stop assertion (child exit 1,
  underlying cause undetermined). The tmpfs run kept the same thresholds.
  A separate disk-backed 30 s probe observed both kills, 9 cycles
  and zero backlog. The subsequent complete disk-backed run passed in
  30m0.048787542s with 599 cycles, 5990 roots, 5990 results,
  4193 scheduler rounds, cycle p99 1.362371416s, longest 7.112155042s,
  100,000 ordered reads, two verified receiver kills and zero backlog.
  Both 30-minute tests required at least 540 cycles and p99 <= 5 s.

### Reproduction

```sh
export GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GOWORK=off GOMAXPROCS=4 GOFLAGS=-p=3
docker compose config -q
for f in fork control echo-row ordered-batch; do go run ./cmd/tessora validate examples/$f.yaml; done
go vet ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
go test -race -count=1 ./...
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 30m -v
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 8m -v -run '^Test(PureHandoff|Handoff.*)$'
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -timeout 8m -v -run '^TestIndependentPack$'
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments TESSORA_DENSE_SCALE=1 sh tests/integration.sh -race -timeout 10m -v -run '^Test(Dense|Chain|DataflowMigration|Barrier|Segment)'
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments TESSORA_CHAIN_SCALE=1 sh tests/integration.sh -race -timeout 15m -v -run '^TestChainScale$'
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=mixed TESSORA_GOVERNANCE=1 TESSORA_DENSE_MIX=1 TESSORA_MIXED_DURATION=30m sh tests/integration.sh -race -timeout 40m -v -run '^TestMixedSoak$'
TESSORA_LOAD=mixed TESSORA_GOVERNANCE=1 TESSORA_DENSE_MIX=1 TESSORA_MIXED_DURATION=30s sh tests/integration.sh -race -timeout 4m -v -run '^TestMixedSoak$'
TESSORA_LOAD=mixed TESSORA_GOVERNANCE=1 TESSORA_DENSE_MIX=1 TESSORA_MIXED_DURATION=30m sh tests/integration.sh -race -timeout 40m -v -run '^TestMixedSoak$'
```

Local measurements depend on load. No peak capacity, production role
validation, upgrade downtime, physical-host failure, signing or release
claim. Next K05 work is limiting verification and snapshot write costs
on continuously changing histories, with a sustained concurrent reader
and writer test.

Local log SHA-256 digests, including failed probes and excluded attempts

```
d595ddaea4dd01f65a6c79ff8f0a4a68ebccd5b3390876ef1f94f4a04021b879  red.log
d07037412c6519b07e9d2c42418b14678e289aab95ed2219e19b98d135969d90  append-red.log
ee567f3c5474fa0cebcf142dc7823819d0cb68a608bfcf128bd5623d79c2f312  review.log
1285ef40437a05c86944d752090869d0307989ece776e7296a18769b32fe7bb1  delta.log
ba98591806400d32d626fae8a282b4e35bba321664f9a3da5d7a085f2afc97d2  closure.log
e72304206767ca2bd7962a3c2c07fbd55196850a092fa89e6afbc19395f422ed  offline.log
9cbb27855b9c0fb43e24ac923f2247a5171c30a417039b713e3e26c48ee54f5f  race.log
c399cfa9b1ce55e0e0a6a6c61c1fce88c96b24cfb2481488405135b12d232e12  upgrade-final.log
140600425a87e9bbba49d74c4014235752b6a2d63aac0693f1519447765cb590  service.log
a7c36ceb4a45cad4ea1f53fc1b0e8881d48001ba4da07555bf615aba22a28f6a  core.log
d215f8412781caa6d5674ae2231f8af8a16f88b7580a2001f10d00daf8be1fac  handoff.log
4187859a71ee456d6a00146e70a9dedf8a4d98fe89754dd58d1752a6c93dd9ed  focus.log
d7d9cd4b49fc4af8a7fbd591c3da81fa9440ba7209c260c09ad2cc1b48cae4ed  scale.log
55c5b3fa4fbd15fae8b2459c2370db3f5eaab3d4991db8412ddb7917369c8fe3  mixed.log
63c941d4a96dabdcf744f1e987a9f78c08ddb76777c716cd990cf6d4593d9a36  mixed-final.log
10f95e71c6df7faf44e41ea09592f50bda81e6e77587e06214a3235f430ab667  mixed-timed.log
1aaee77088796aae57603f49c4c8e36f0b309ebc0c3e69d38fd6b69aa707dfee  mixed-disk-recheck.log
80e18e9a05f226a7dbabc2ab00ce77ef41e6cbea9cac25b4b86ef0188050fe85  mixed-disk-full.log
```

## 2026-12-29 · K05 / B03 · 0.31.0 active workflow history

Local integration `aa2cad2aabcbf313a4fc9cf8719eaf60cc154e24` on
`63ef8514847de95e52deb471c369d601e9ba181d`. See [ADR-021](stabilization/live-history-0.31.0.md)
for migration, rollback and the [recovery contract](../contracts/workflow-recovery.schema.json).
No change to the worker protocol, permissions, effect policy or wire fields.

- Migration 031 adds a guarded epoch on runs and a nullable rolling
  prefix on history. An indexed active root converts on an append with
  at least 256 earlier events. The store checks the inline array against
  ordered history before conversion. The snapshot, revision, new events
  and receipt share a transaction. Claim and simple pause/resume without
  pending waits can use the indexed tail. Other execution paths rebuild
  the typed events and check the entire digest.
- A signed cursor now binds the active epoch and the prefix at its
  position. The store validates the view again after reading the page.
  A changed layout requires a full check. Handoff seals include non-null
  event proofs and exclude the derived epoch. Startup checks guard_live.
- W82 used the existing Orca Claude tab for design counterexamples.
  Claude also reviewed the scoped implementation in Commander and
  rechecked the two P1 corrections. Both were closed in static review.
  The integration runs below are separate evidence.

### Counterexamples and checks

The baseline rewrote 74,285 bytes as 74,391 on the first pause.
Development probes found a sequence ordering bug and reproduced a
restored branch accepting a divergent cursor (HTTP 200). Corrections
compare numeric sequence numbers and bind each new cursor position
to its actual prefix. An intermediate change lost the missing-tail
classification. The final dense, fork and invalidation tests pass.
A changed prefix conflicts and missing evidence blocks progress.
A forced duplicate history ID rolls back the restart image and receipt.
Retrying the key commits once. Eight writers on one revision produced
one success and seven conflicts. Another test ran 260 actual transitions,
continued at a task boundary and verified identical events via the same
cursor across compaction and restore.

On the local ephemeral PostgreSQL and JetStream regression, 380 top-level
tests passed and 65 skipped. Separate selections overlap. The scoped
history selection passed 52 with one large test skipped and run separately.
Handoff passed 7 and independent core plus extension passed 6. The
upgrade from 0.10 through 031, Compose validation and initialization
order, four CLI validations, gofmt, go vet, Go race suite, offline verifier,
40 Python tests, supported parity (43/43) and core profile passed.
The legacy profile remains 43/44. The separate large test, without
the race detector, used a synthetic 68,158,184-byte snapshot. After
conversion the restart image was 812 bytes. A cold recovery page
returned 409 and cancellation succeeded with 1,102 events retained.

### Measured local samples

- Disk-backed disposable PostgreSQL under the Go race detector.
  TestLiveFollow seeded 100,000 synthetic historical events, converted
  with one real pause and ran 6,000 paced resume/pause commands alongside
  an authenticated reader. Conversion took 2.368 s and reduced the
  restart image from 7,767,491 to 814 bytes. It stayed at 814 bytes.
  The paced phase took 93.671 s. Write p50 was 4.594 ms and p99 was
  11.019 ms, excluding each 10 ms pacing delay. The reader reset its
  connection pool, served 6,270 successful page calls with 1,389
  revision retries and made one full frame read across the test.
  Snapshot size measures JSON text only. All 106,001 events were checked
  for sequence, run, generation and type. The full chain was read at
  the end. The frame count covers the concurrent paging reader only.
- Separate tmpfs fixtures checked 100,000 static synthetic events in
  391 pages (11.906 s) and 20,002 events across 10,001 synthetic
  generations. Compression and restore each changed 10,000 generations
  in 80 requests.
- The 60 s disk-backed mixed smoke run completed 19 cycles, 190 roots
  and 190 results. Both receivers were killed after commit before ACK.
  The broker drained. The additional reader checked 3,840 events.
  Cycle p99 was 6.667 s. The 30-minute 5 s p99 threshold does not run
  at this duration and this sample cannot establish that target.

### Reproduce

```sh
export GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GOWORK=off GOMAXPROCS=4 GOFLAGS=-p=3
docker compose config -q
for f in fork control echo-row ordered-batch; do go run ./cmd/tessora validate examples/$f.yaml; done
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 30m -v
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 12m -v -run '^Test(PureHandoff|Handoff.*)$'
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -timeout 12m -v -run '^TestIndependentPack$'
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments TESSORA_DENSE_SCALE=1 TESSORA_CHAIN_SCALE=1 sh tests/integration.sh -race -timeout 20m -v -run '^Test(Live|Dense|Chain|DataflowMigration|Barrier|Segment)'
TESSORA_LIVE_LARGE=1 TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -timeout 6m -v -run '^TestLiveLargeCancel$'
TESSORA_LIVE_SCALE=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 12m -v -run '^TestLiveFollow$'
TESSORA_LOAD=mixed TESSORA_GOVERNANCE=1 TESSORA_DENSE_MIX=1 TESSORA_MIXED_DURATION=60s sh tests/integration.sh -race -timeout 6m -v -run '^TestMixedSoak$'
```

Run with cached dependencies and local disposable services. Stop old
readers and writers before 031. Cold recovery still has a 64 MiB budget.
Other state can grow. Complex actions may materialize all events and
terminal writes still require a full JSONB value. Next K05 work is to
bound those paths and reduce retry pressure on hot cursors. No production
throughput, constant-cost execution, signing, deployment or release claim.

Local SHA-256 digests include early failure probes. Raw logs stay private.

```
c0e334e25e1fffed43d974afd853396d3538f246ce42e1668135bbdf6e732d4e  red.log
c1ba3646b5aed63d2da5ff49c5971337170a40dc03db6f95566e2e2de8dd41e2  green.log
4f81059095b13e789c4b4b1a9ee5e0edd450d0e984e36ce7d0d0eaa5e88e4ab6  fork-red.log
30efe557d8245c9b457d7ab96be0a0badb1b8c0483ba475d6b1eff765ac760c2  fork-green.log
02c44cf02da2865dd27659b5e2c4ecac9205cc5171d0360ba3bbd8274d18d5cb  review.log
828ff8886b8c0f3d3bcf1a98c52bd176d6b4d287242821d782f5ae001a05770b  delta.log
227c83ed4f3145e4a940c13ed31ec20df7bab87f3bddd7a9965f7d552c2a6b4e  guard.log
8baa9e9aeb51005ffbcc3e1b9e34f08bffb679d6813bbb1debf6fa19602acd73  offline-final.log
c0c5c78d748f1aec3c8cdd9a1773494d0f6e9282efeb01d65c7ef76b53e3a314  race-final.log
d82a620fb1e7dd7239d539aee0acd270c51cc91230e95124aeb8cf46079fe076  service.log
1b4b6a415d3303892367a0b66d25540e451086d287ae7436fa4ebfaaf8a8c25c  focus.log
c3cf776ca1736fe07250445ba6909f90362f22fe9dbe43a9b2fdd348be79a2db  upgrade.log
73be3c9c8688e1a694953466b3ec78ad8f84837202032f955be76b5619413be6  handoff.log
6c50831037be9f88da7efc6d3e9d834acdb2615c8eb8cda9919a4e435997308e  core.log
45dfb19226ed843b522a08b3449d8b8388fbb728ae31ae085aebe9d0426e1fab  large-rerun.log
86ecf6b5128206ecb7683dda97e73f0c32d3ad92bc1c66defdf2cf371cfb629a  mixed.log
05984b59cab7764c3c89fcaf388ee6c64131dce68e9c123901c86b63a45e7a20  scale-final.log
```

## 2026-12-29 · K05 / B03 · 0.32.0 workflow execution and terminal history

Local implementation `dffe760184d988801b246ec5958285c2764f0c4f` on
`15b00eafd6649f8ebe465c98ddbc48bf0d96d88d`. See [ADR-022](stabilization/terminal-history-0.32.0.md)
for storage, rollout and rollback. The [recovery contract](../contracts/workflow-recovery.schema.json)
and worker and pack protocols are unchanged.

- The store projects task success, wait opening and missing-reader evidence
  for ordinary live execution. It numbers the suffix from the locked tail.
  More than 4,096 selected events and paths requiring complete evidence
  use a full read. Automatic continuation expands after eligibility checks.
- Eligible completed, cancelled and rejected roots retain a scoped
  `Closed` reference to the immutable ledger. Migration 032 indexes
  selected events, protects the closing boundary and freezes the image.
  A cold event page on a standalone closed root verifies the ledger in
  order and retains the requested slice. Signed incident resolution
  retains its previous full evidence shape.
- Verified active cursors use the first view's range and revision on
  concurrent appends. Epoch, prefix, adjacency and generation checks
  still apply. Deploy after 031 with old readers and writers drained.
  Existing volumes require explicit migration.
- W83 reused the existing Claude tab for design counterexamples.
  Claude reviewed selected implementation files in Commander, rechecked
  the lock and numeric corrections and checked the final continuation
  ordering. No remaining blocking finding in the reviewed source.
  Review was static. All measurements below come from local tests.

### Regression and acceptance

The 0.31 implementation with the new probes returned HTTP 409 on a
concurrent append and rewrote 38,460 bytes at close after a 512-event
seed. The final controlled cursor test appends on either side of the
first view and sees the new sequence exactly once. A two-connection
result race reproduced a spurious MISSING_EVIDENCE after waiting for
the closing transaction. A fresh statement checks the now-visible tail.
One result succeeds and the other returns a stale lease. Numeric negative
zero is normalized on a copy to match jsonb. An intermediate implementation
broke inspection of a manually closed incident. Keeping FAILED inline
restored inspection. Closure replay, ledger mutation rejection, loop,
human decision and timer reminder tests passed.

Ephemeral PostgreSQL and JetStream integration with the race detector
passed 387 top-level tests and skipped 65. Counts across suites overlap.
The focused history selection passed 58 with one opt-in large case skipped.
That case passed separately without the race detector. Handoff passed 7.
Independent core and extension checks passed 6. The existing upgrade
fixture through 032, Compose configuration and initialization order,
four CLI validations, gofmt, go vet, Go race suite, offline verifier,
40 Python tests, supported parity (43/43) and core profile passed.
Legacy parity remains 43/44 with resolveIncident deprecated and unmounted.

### Measured local fixtures

All long histories below are synthetic. Store calls and concurrent
database connections are real. Timings are single observations.

| Same 100,000-event seed, one successful Apply under race | 0.31 | 0.32 |
| --- | ---: | ---: |
| Final snapshot JSON text, bytes | 7,768,621 | 1,346 |
| Go TotalAlloc delta, bytes | 256,772,688 | 323,384 |
| Apply wall time | 2.095 s | 9.276 ms |

The 0.31 probe failed the new size bound as expected. The 0.32 test
enforces a 4,096-byte image and at most 8 MiB allocated at scale.
These numbers measure one call after conversion. They exclude setup,
peak RSS, database memory, WAL, indexes and ledger storage.

- A separate 100,000-event seed converted from 7,767,491 to 814 bytes
  in 2.332 s. After conversion, 6,000 paced pause/resume operations
  took 93.858 s with p50 4.737 ms and p99 12.732 ms. The reader verified
  106,001 events over 7,753 page calls with one full frame and zero
  retries. This applies to ordinary appends with a verified cursor.
- A 68,158,184-byte inline image converted to 812 bytes. Cold active
  reading still returned the expected 409. Cancellation succeeded.
  After a pool reset, the reader retrieved all 1,102 events in order.
- Static dense reading verified 100,000 events in 391 pages, 11.857 s
  total and 22.141 ms warm p99. A separate chain test read 10,001
  generations and 20,002 events. Compaction and restoration each changed
  10,000 images in 80 requests.
- The 60 s mixed smoke test completed 19 cycles and 190 roots, checked
  3,840 ordered events and drained the broker after two receiver kills.
  Cycle p99 was 6.591 s. This run did not exercise the 30-minute gate
  requiring a complete dense walk, at least 540 cycles and p99 at most 5 s.

### Reproduce from the implementation commit

```sh
export GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GOWORK=off GOMAXPROCS=4 GOFLAGS=-p=3
docker compose config -q
for f in fork control echo-row ordered-batch; do go run ./cmd/tessora validate examples/$f.yaml; done
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 30m -v
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 12m -v -run '^Test(PureHandoff|Handoff.*)$'
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -timeout 12m -v -run '^TestIndependentPack$'
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments TESSORA_DENSE_SCALE=1 TESSORA_CHAIN_SCALE=1 sh tests/integration.sh -race -timeout 20m -v -run '^Test(Stream|Live|Dense|Chain|DataflowMigration|Barrier|Segment)'
TESSORA_LIVE_LARGE=1 TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -timeout 6m -v -run '^TestLiveLargeCancel$'
TESSORA_LIVE_SCALE=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 12m -v -run '^TestLiveFollow$'
TESSORA_LOAD=mixed TESSORA_GOVERNANCE=1 TESSORA_DENSE_MIX=1 TESSORA_MIXED_DURATION=60s sh tests/integration.sh -race -timeout 6m -v -run '^TestMixedSoak$'
TESSORA_LOAD=segments TESSORA_STREAM_SCALE=1 sh tests/integration.sh -race -timeout 6m -v -run '^TestStreamClose$'
```

Next K05 work is bounded cold access for active roots and for generation
cuts, tracing and compaction that still require a full frame. Initial
inline conversion and reducer state can still grow. No production
rollout, latency guarantee or release authorization follows from this run.

Local SHA-256 digests include development counterexamples. Raw logs stay private.

```
6ddf1a7d7bf35adcc4a09b937a2c17dc4776ceee6ccbc83861ff2bfbd45f56b2  baseline.log
526a80fc2bbb7e6c81ca0f0129c846932511cb0261876f47b373e4c3274c9529  close-final.log
61e40eb59568d6c0e9e3bcbfb34f209f84cff0a88bcd82ccaaec3f0827ade523  core-final.log
d6f621c7a763b6ee6a442d1a9dc78ee2fd0ce9a968658540d9a36aa9990daff8  core.log
50ce9a3d34aeafd7a939e09007fafca71ebab041a939e44be7580bb3a68a7c3d  delta.log
b3c3d9c30eabf4b604b22723428ddcadd97dbf44483de0a54d689abe2834c924  final-review.log
3123767c413bcd649f94141c1c167368084b4a1c9da462b63d133e688784b41f  first.log
631659b2e78cbad1247611230e486e8b3f48bd0223e8a32594c82b950efbc04f  focus.log
c836634179b030127893080c4bc5cf31beb70ff9235959121d67d2b0420e2017  green.log
1eadb70f649d7e363616c5310de17dcc087e077afc12b1fb212b91917cbe9bd8  handoff-final.log
f1fe7e0152abb2f7bf80b941af543025dae558f19497afede2589f9ed327dec4  handoff.log
fac7666dfbce6f3343a03307585661da90f69abce1257e8fa371a654f828c8c5  incident-red.log
b22e2cb60c4bfbe9b8757c35455012a9b63fe2c0df8baa215f5c6553103a7a95  large-check.log
8f6e3523dcc7a9af733301852ace4bb048b3ea6ba9b6f2b648e1127f2d2aa942  large-final.log
c3b2bd8d8b2e6f9dd27bb15875bae1056ffc8dcabfd7e1f61f570553ff3bd07d  large.log
948de7d2a4b90bb36e0eb4a02ea69c65cba519cd296facad140456531dae699b  live-scale.log
6cf1305b75fc6558a3e0b1be696fb465265e5506729d49e5e51947ec9b5ddb6a  mixed.log
663318bd31feffac1083280731af168fe310f516d924b91255cc529f104322dd  offline.log
d0e0fec106ac952fdfbd79ac3143336073c4a1c1af3e35ba3c198d62eaecb2c3  race-red.log
f257ac6f76d36519579c2b8e6a17a32713a717356712c3ce47e1bc5bf2978d8b  race.log
418521b5638de76ee9568826bc3bb91112b41a19b8f9a38572e64ed03faf2d79  red.log
c9e082bc0b0213ad1898f23a651ce25ea705fdda027bb096072376b688b9464a  review.log
f981c4728c6a0a2949a59c5d868e1005da4b35668159918090124e49498c10ae  service.log
b675d4f5db24fb9d13fd18fc26097c3da5ab120289a32271fa48683b896fd988  stream-scale.log
ca3457a08ef46c874c3cfc4c9463d45472aa5264c000d0c2048239e39225777f  upgrade-final.log
ca3457a08ef46c874c3cfc4c9463d45472aa5264c000d0c2048239e39225777f  upgrade.log
8b5b2257bc771e534c89d55a445a9266369a703001891ff28e22b5a5b1ae735d  wait-fixed.log
737fb4e0bc37de060d1f3df0e65f87bffc39aa678dc9818b2aecff8fbc9e4c11  wait.log
```

## 2026-12-29 · K05 / B03 · 0.33.0 streaming workflow history

Local implementation `9aadec5d421a551a81ad9dd7ce45ca5226f50418` on
`d7b7ee85df2e7e6ea07bbe890b212308fbbc8982`. [ADR-023](stabilization/streaming-history-0.33.0.md)
covers cost and rollback. The [recovery schema](../contracts/workflow-recovery.schema.json),
storage through 032, worker protocol and Domain Pack API are unchanged.

- Readers stream scoped ledger rows in sequence, checking inline events
  by ordinal, recomputing Live and Closed proofs, and matching HistoryRef
  and continuation seals to the typed canonical checkpoint. Headers and
  individual payloads retain a 64 MiB check. A response waits for the
  entire requested span and its required neighbors to pass.
- An initial live page can advance to the ordered statement's view.
  The signed cursor retains the original position proof across appends.
  Revalidation still applies to storage changes and generation boundaries.
- A live cut retains the first event and selected receipt fields, verifies
  the prefix under the run lock and numbers new events from its count.
  The existing inline predecessor image is built in PostgreSQL and
  rechecked before the successor can commit. Incident evidence remains
  on the full path.

### Regression and review

The 0.32 reader failed both the inline trace and cold live request at
68,158,184 bytes with HTTP 409. Separate tests reproduced a conflict
when a writer appended immediately before or after the first scan.
Both schedules now produce matching status, revision and event sequence.
Changing only the last event in an inline, Live, Closed or HistoryRef
generation gives MISSING_EVIDENCE without a page or cursor. For the three
reference formats the disposable database deliberately suppressed trigger
invalidation to test the proofs themselves. Digest tests compare the
stream to full state and legacy tuple encodings including null, numeric
and Unicode cases and nested keys named Events.

W84 reused the existing Claude tab for design counterexamples. Claude
then reviewed selected source in Commander. Its concerns about SQL NULL,
projection bounds, wait evidence, a duplicate test declaration and empty
legacy polls were checked. The payload column excludes SQL NULL. A valid
JSON null survives the old cursor path. The provisional 4,097 limit gave
a false MISSING_EVIDENCE on a synthetic 4,100-row prefix. The fix uses
the shared admission budget and selects only required receipt fields.
Manual and automatic Map cuts preserve deadlines and ordered outputs.
Wait validation reads authoritative payloads. A temporary duplicate
barrier test failed compilation and was removed before the final checks.
The updated cursor test polls twice at a legacy tail across a layout
invalidation. The single-generation reader supplies the new stamp even
on empty pages. Migration 031 clears the epoch when leaving Live.
No unresolved blocking finding in the reviewed paths. Claude's reviews
were static. Runtime results below come from separate local tests.

### Local checks

Ephemeral PostgreSQL and JetStream integration with the race detector
passed 394 top-level tests with 66 skips. The focused scale suite
passed 64 with two large cases skipped. Both ran in a separate eight-test
large suite without the race detector. Handoff passed 7 and independent
core and extension tests passed 6. Counts overlap. The 032 upgrade
fixture, Compose initialization order, four CLI validations, gofmt,
go vet, Go race suite, offline verifier, 40 Python tests, supported
parity (43/43) and core profile passed. Legacy 1.0.0 remains 43/44
with resolveIncident deprecated and unmounted.

### Measured local fixtures

Long histories were seeded synthetically. Operations used real store
calls. Results are individual observations on a shared development host.

- A 68,158,184-byte inline image passed trace, live conversion, ordered
  paging of 1,102 events and an automatic cut. The held cursor crossed
  the cut. Compaction and restoration preserved the event page and
  checkpoints after pool resets. Two outputs remained. Sampled Go heap
  growth above a post-GC baseline was 3,947,976 bytes for inline trace,
  4,671,552 for the first live page and 4,226,120 for the cut. A 5 ms
  sampler can miss peaks. These numbers exclude database memory and
  filesystem cache and do not bound process RSS.
- A static 100,000-event walk used 391 pages in 10.109 s including a
  4.331 s first verification. Warm p99 was 20.054 ms. Another chain
  returned 10,001 generations and 20,002 events. Compacting 10,000
  predecessors took 80 requests and 11.609 s. Restoring them took
  80 requests and 11.817 s.
- On disk, a 100,000-event prefix converted to an 814-byte live image.
  After the converting write, 6,000 paced pause/resume operations took
  93.655 s with p99 13.511 ms. The reader verified 106,001 events in
  7,706 page calls with one full frame and zero retries. Separately a
  successful Apply closed a 100,000-event seed in 9.898 ms with a
  1,346-byte image and 324,760 bytes of Go TotalAlloc growth.
- The disk-backed 30-minute mixed run under race completed 599 paced
  cycles across two scheduler tenants, with 5,990 roots, 5,990 results
  and 5,990 forced redeliveries. The separate dense walk verified all
  100,000 events in order. Two receiver exits after commit and before
  ACK left zero pending or unacknowledged messages at the end. Cycle p99
  was 716.349 ms and the maximum was 6.627 s. The gate requires at least
  540 cycles and p99 at most 5 s. This measures a paced workload, not
  saturation throughput. The recorded run used the final engine sources
  before later test and documentation additions. An earlier build also
  passed 599 cycles with p99 831.338 ms. Its log is separate (soak.log).
  The two isolated runs overlapped.

### Reproduction

```sh
export GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GOWORK=off GOMAXPROCS=4 GOFLAGS=-p=3
docker compose config -q
for f in fork control echo-row ordered-batch; do go run ./cmd/tessora validate examples/$f.yaml; done
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with PyYAML --with jsonschema python -B tests/verify.py
uv run --offline --no-project --with PyYAML --with jsonschema python -B -m unittest discover -s tests
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/core_profile.py
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 30m -v
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 12m -v -run '^Test(PureHandoff|Handoff.*)$'
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -timeout 12m -v -run '^TestIndependentPack$'
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments TESSORA_DENSE_SCALE=1 TESSORA_CHAIN_SCALE=1 sh tests/integration.sh -race -timeout 20m -v -run '^Test(Wide|Stream|Live|Dense|Chain|DataflowMigration|Barrier|Segment)'
TESSORA_LIVE_LARGE=1 TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -timeout 6m -v -run '^Test(LiveLargeCancel|Wide.*)$'
TESSORA_LIVE_SCALE=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 12m -v -run '^TestLiveFollow$'
TESSORA_LOAD=mixed TESSORA_GOVERNANCE=1 TESSORA_DENSE_MIX=1 TESSORA_MIXED_DURATION=30m sh tests/integration.sh -race -timeout 40m -v -run '^TestMixedSoak$'
TESSORA_LOAD=segments TESSORA_STREAM_SCALE=1 sh tests/integration.sh -race -timeout 6m -v -run '^TestStreamClose$'
```

Next K05 work is to reduce PostgreSQL memory and temporary storage
during initial conversion, continuation writes and inline restoration.
Cold verification still scans all required rows. Non-event state,
full-evidence paths and large projections can grow. Rollback to 0.32
restores the combined frame limit. No production deployment, physical
host failover, release approval or service-level guarantee is implied.

Local SHA-256 digests include negative probes and intermediate builds.
Raw logs stay private.

```
e2789ec5ae7f239b20d97e399da75b1d1f4af052356a15144ca40ccab2277ac9  barrier-both.log
306fc7f76ab47767f938a944950530edbd693bc30b0b1a80ee1554279f1e4f0c  barrier-verified.log
9a245879c64db81dafca4882b80a4cc5003b9d9971d8c9aa02d599e4725732a8  barrier-wide.log
8a668f0be8fd39bad7f497864887a0493bd44b9d6026743da5ef6f81fdbd3b29  budget-green.log
7c477c4144e333ec6aea7506583be806f979c3dbd2bf6ef969f3cc3fe460e7fe  budget-red.log
cb81d150a523efec311997a6fd7cd3ae2a002a47b13875723afcbd8f2845fbb7  cold-green.log
1572a306504bf15a27c58ea3fcd00a2f7db1ba59130a46f91b633c16a5a4a47a  cold-red.log
a9978b48795f5971df9a59cb2eb1f82090c46662912256076909d9a57bf78c50  core.log
a87005fb4f5aa34061425910ea1ca04df6a9dd3469add8be7f8ff443b1d12ef0  cursor-tail.log
904ba687f8bb197346ba5f7fddee8ae5b487942f148f3c13b6ed872ecb2c5c3a  cuts.log
913661d5dd505d0cef451de19593d96db0e983986675d06c6cf9c33211eebd07  focus-final.log
1ea7090d05396ee7ee697d6109553cb799abca34498f0682f3c0c5851ad48acf  focus.log
9a9890462ab20075aacb204b93c92026f5a2f4d9611e03020ef9fd69e3aebd41  handoff.log
c3477bb15cba5937c56ba572d865a58f0c7178c6e562d3cb90e33d7b9cea4dcd  large-cut.log
32a18527df9aff8256ab6d18a87224515d7bbb9d13a1e5564c8fbd01bea72b82  live-scale.log
0582a62d76efbfe96af0fbfe19c94e15ea04c40907a04c86f66c318b9cc1a984  mixed.log
bbe224ea44d47fa25dc3aa911e982ff57b886fa255562012a0bdebf022c60bcc  offline-final.log
e0ff17aed3552253a828c589f44ab9f454729a6ad6d44e2c827c7b10646d85c4  offline-head.log
bd6017056623fc716f51c0efdeccc4f78b6eb513b9e1f8eccd729ddf9b6e5dc3  offline.log
e4157f0ef5ceb1763600008136aa4c47bee6af237cd4358dc527294e83d92c8a  proof-fixed.log
f06b29a148dfabda3a7ab32821b9094e6abd6d92e8dec672a9bccc67ca540036  proof.log
d29817ba49ecde264262025f50cace3c54dd5580bbe57b3ef6ef2eca1580a7ad  quick.log
54f73781ef9967a26431671aa6e9bdcf2f947c54044638e128df4d11f91ae85f  race-final.log
9c21de900c20b33781db00f345391fa800866d5ed5116dc846b649f5696fa17c  race-head.log
f3d272ff4c54e51199c65b988f5d168d7b4683aa10519e4fac3750cfb63ab112  race.log
fdb11ca37bd026963f6a5305d8b759d47fe8aa0e4961921aaa8365526a7d61cb  red.log
76f78be02e7dd210a9a0b0f7b28dfae8662b0829d7e0eb3d63956691181c3483  review-barrier.log
dc45e45e0cee7b4db579f87b04ce88445c7c9a04429314ba44c5b4afce7cd5c6  review-budget.log
663625a92f810ba3b86a3dee8a8eea5a0d1ed86ed953bcab9b4674611e903d98  review-cut.log
e28693e26aa01918585068c767f36ad23ac831593a19a45bc2baea65d5447779  review-final.log
0f98d7c95e217020b6d874f82cfd1c97dbf6e599e72b75203687a170ebee7709  review.log
f4256e93b4229966a85f319040860a32ae8c23acfc708f91621567580b516250  service-final.log
b9d5ff1544f818c3974204a3770d25ae3a85b45992b134194bc4c24bfcbac00c  service.log
913af7b159ab247df82e11ee3956bdf8defb0c65e4d0f762684f8e3f6bb2b62c  soak.log
4d1392f7f9f66c8259cb2914bb4f925c50db875f9049b234b2dc98c98475d43a  stream-scale.log
ca3457a08ef46c874c3cfc4c9463d45472aa5264c000d0c2048239e39225777f  upgrade.log
bb0bf873c33560e414e0a8048c3480d8e30ae2d66ee39b4778873131a93e5572  wide-all.log
299100427e17e0e57a168660ecd586e4a7882fceeefaa297bd73a8c82fb271e1  wide-final.log
f7deb4bb3667e0d6300e4fbd33266f87c43f06423539c2f16a1a0fde69d47bcc  wide.log
```

## 2026-12-29 · K05 / B03 · 0.33.0 main integration and offline pack CI

Main advanced from `7371217` to `9aadd82`. The local merge check passed
Go vet and race checks, 75 Python tests, the 43 supported legacy routes,
migration through 032, 62 history tests and four opt-in scale tests.
The scale runs used synthetic data and disposable services.

[Linux CI](https://github.com/tessora-dev/tessora/actions/runs/52475628518)
failed in TestIndependentPack. The separate developer module needed
`github.com/go-logr/logr@v1.2.2/go.mod` through stdr. Loading only the
selected packages in an empty cache reproduced the failure. The existing
go.sum covers that metadata. CI now loads the graph during dependency
setup. The pack build still runs with GOPROXY=off and GOWORK=off.

Reproduce in a disposable checkout with a fresh module cache and access
to a populated module proxy for the two preparation commands.

```sh
export GOMODCACHE="$(mktemp -d)"
go list -deps -test ./... >/dev/null
# Before priming, the independent build can fail on missing module metadata.
go mod graph >/dev/null
GOPROXY=off TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
```

With a local file proxy, the independent build and all five overlay
checks passed after priming. Claude reviewed the integration and CI
delta statically. No engine, dependency version or public API changed.
The next check is the complete Linux verification job on the new commit.

### 2026-12-29 · #16 compatibility and #18 stabilization follow-up

Local acceptance branch off integrated f27ab8e. #13 and #17 were closed for the
pilot. No deployment, frozen profile change or release approval.

**#16 · conditional.** Keep incompatible semantics behind a separately approved
profile. The rehearsal builds two Go probes against 7cf9a75 (0.7.0) and f27ab8e
(0.33.0) from git objects. PostgreSQL 16 ran a real WAITING parent with a
queued child. The old kernel schema and migrations through 013 compared equal.
Drain the old program, disable its login and revoke runtime membership, verify
zero sessions and refused reconnects, then apply 014–032, install tenant
isolation, bind the replacement login and index existing chains. The rehearsal
used an administrative migration account and restricted execution accounts.

Both maintenance readers reproduced the pinned release digest. Reject a wrong
pack, adopt 1.0.0, stage and adopt 1.1.0. The stale reader's Tick and Claim
returned conflict. Repeating the applied result and submitting it under a
different key (stale) left history, attempt and output counts unchanged.
The parent completed with one successful attempt and one output. To downgrade,
stage the compatible 1.0.0 pin at the current revision and adopt it, verify
that 1.1.0 is fenced, read the unchanged terminal state and history, then
start a fresh case on the original release. This is a pack downgrade only.
Never reuse the replacement login in a pre-management executable. In a
disposable clone the old code could still write with that login. Keep old
processes drained and credentials isolated. No database downgrade or physical
host failover was exercised.

**#18 · partial.** A 64-run invalid OpenAPI probe on f27ab8e returned four
different first failures (a 7, b 9, c 10, d 38). The verifier now sorts
reference objects, paths, methods, media, examples and response codes.
The stabilization.2 verifier selected a 64/64 and unresolved_reference
64/64. The existing two-invalid-controls evidence ID check passed. Compare
IDs within a verifier version only. No public API or authority change.

* F5. A denied cancellation stops the pass at the first entry. A transient
  lock and a separate bad row still permit the later eligible row to expire.
  Revoking receipt INSERT after preparing cases caused SQLSTATE 42501 after
  case cancellation. Restoring the grant and running a fresh planner twice
  recovered one expiry receipt, one closure and one outbox entry. Stop on
  missing authority. No automatic supervisor restart is claimed. An early
  probe exhausted PostgreSQL slots (53300). Reusing test clients and closing
  fresh ones promptly fixed it without raising the connection limit.
* F8. Missing receipt verification blocked delivery and authorized recovery
  before provider I/O. Shadow rejected a bit-flipped enrolled signature in
  a separate database with one write, one lookup and MANUAL_REVIEW. All four
  TestProviderLoss cases passed. Fixture trust only.
* Go vet, offline verifier, fork validation and the race run (234 top-level
  passes, 227 skips) passed. Full service integration with race passed 424
  and skipped 37. M2 passed 7 with zero skips. Shadow passed 13 with two
  subprocess-only entry points skipped in the outer run. The integration
  run preceded the last M2-only assertion and packaging of the #16 probes.
  The final M2, offline race and compatibility runs covered those changes.
  On the base, 14 selected service checks passed after provisioning S3,
  plus the 12-cell smoke matrix. No endurance claim. Claude reviewed the
  diffs statically in the existing Orca tab. Tests were run separately.
* Frozen edition 0.6.0 from the consolidated 0.6.1 archive on stabilization.2
  passed schemas. Histories returned 1 (68 trials, 936 rows). At sequence 11
  history-publish-lost expects EffectObserved and sees IncidentClaimed.
  ADR-001's explicit comparison matches but keeps strict failure. Signatures
  returned 2, independent_trust_required, 23 bindings. Archived 0.6.3
  evidence is separately verifiable and its policy expired 2026-12-25.
  Next for #18 is independently sourced historical public bindings with
  their authenticated pin and owner disposition of the frozen discrepancy.

Reproduce from the repository root with both git objects, cached dependencies,
fixture images, nats-server and the original extracted spec and parent ZIP.
The last two commands intentionally return 1 and 2 on these inputs.

```sh
export GOPROXY=off GOWORK=off
: "${TESSORA_VERIFY_ROOT:?extracted spec}" "${TESSORA_PARENT:?parent ZIP}"
sh tests/compat16/replay.sh
go vet ./...
python3 -B tests/verify.py
go run ./cmd/tessora validate examples/fork.yaml
go test -count=1 -race -v ./...
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -timeout 20m
sh tests/m2.sh
sh tests/shadow.sh
out=$(mktemp -d)
go build -o "$out/tessora" ./cmd/tessora
"$out/tessora" verify schemas --root "$TESSORA_VERIFY_ROOT" --report "$out/schemas.json"
"$out/tessora" verify histories --root "$TESSORA_VERIFY_ROOT" --sandbox docker-local --schedule-correction confirm-before-claim-v1 --report "$out/compare.json"
"$out/tessora" verify signatures --root "$TESSORA_VERIFY_ROOT" --parent "$TESSORA_PARENT" --report "$out/signatures.json"
```

## 2026-12-29 · A02 / #15 · 0.34.0 workflow failure recovery

[Recovery guide](stabilization/portability-0.34.0.md). Local test commit
`c2c8a154b7489d71a8491b6dbc1808a78a9bb097` on main baseline
`f27ab8eb9309a81eafdf0d7176bfed83f18ce961`. Added TestPortability
and a skip-sensitive runner. No production, schema or wire changes.
The separate #16 / #18 acceptance branch was not included.

Reproduce from a primed checkout with the service dependencies in the
guide, Python 3.11+ and the local verifier inputs. Leave load selectors
unset and provide the Chrome path for browser tests.

```sh
export GOPROXY=off GOWORK=off GOTOOLCHAIN=local
go vet ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
go run ./cmd/tessora validate examples/fork.yaml
go test -count=1 -race -v ./...
sh tests/portability/run.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -timeout 20m
```

The dedicated service run passed 15/15 leaves without skips. Its filtered
stdout SHA-256 was
`ff2244b7c0d2f1ec2cc4706463e15c8cc145d86191217eb4d6ac2e05b3ab5275`.
PIDs and times vary. In a separate synthetic parser check, missing,
duplicated and skipped markers each returned exit 1. The original output
returned 0. Vet, offline verification and CLI validation passed. Standalone
race tests passed 233 top-level tests and skipped 228, including the new
suite. The service run with race detection passed 424 and skipped 37
top-level tests. These totals overlap. Skips include subprocess entry
points and opt-in scale, soak and handoff suites.

- Two fresh-process replays of separate commands saw delivery 2 and
  retained UNKNOWN_OUTCOME. One lost reply had exactly one Submit, one
  provider record and one signed settlement. The other cut had no Submit.
  A missing record stayed unresolved until atomic sealing and signed
  reconciliation. A revoked observer could not reach lookup. The existing
  TestEffectSeal also exercised same-key late delivery and the seal race.
- The fixture model kept 1,000 units held at each budget level on an
  unknown outcome. A committed decision charged 320 units once. A real
  object survived process exit before SQL insertion. Its replacement
  produced identical bytes and one report for the original child.
- Substitution, revocation and intervening writes did not overwrite either
  target. Preflight conflict left the reverse step READY. A lost conditional
  update inside Submit produced a durable negative correction receipt.

During development the expiry test used two clocks, the reversal check
counted a forward refusal using the post-transition direction, and adding
a second target exposed unscoped fixture updates. Shared time, reservation
joins and explicit environment filters corrected these test failures.
Claude reviewed the design and successive test diffs in the existing
session, confirmed both final review concerns addressed and did not run
the tests. The coordinator verified the runner selects the race-enabled
branch with TESSORA_LOAD unset.

These are controlled host cuts, synthetic decisions and a session-local
deployment target. No infrastructure outage, real external service,
production approval or release was tested. #15 remains open for scope and
integration review. Next unblocked work is measuring PostgreSQL cost for
first conversion, rollover and batched restore on long workflows (0.35).

## 2026-12-29 · K05 / B03 · 0.35.0 long workflow capacity

[Lab procedure and limits](stabilization/capacity-0.35.0.md). Based on
`aa1c14b` (0.34.0). Harness `0b83043`, implementation and final suite
`9c74b40`. No change to the public wire contract, schema, permissions
or domain extensions. Conversion, checkpoint and frame checks compare
complete scoped objects by positive sequence and size. Legacy and
batched restores populate Events directly. Rollover still builds a full
inline image. Reproduce with
`python3 -B tests/capacity.py run /tmp/tessora-035-trial`.

### Local measurements

Three runs per version. Cells show baseline → candidate medians.
The primary metric fell 56.7%. The other tenant's per-run p99
median moved from 1740.314 to 1774.762 ms (+2.0%).
Both experimental goals were met. Light tenant observations include polling delay.

| Phase | PG MiB | Go MiB | Temp MiB | Lock samples | Elapsed ms |
| --- | ---: | ---: | ---: | ---: | ---: |
| dense-convert | 246.59 → 106.75 | 91.18 → 86.60 | 0.00 → 0.00 | 0 → 0 | 394.63 → 341.89 |
| dense-page | 65.68 → 65.60 | 6.10 → 5.95 | 9.34 → 9.34 | 0 → 0 | 371.36 → 371.38 |
| wide-convert | 544.83 → 545.23 | 267.75 → 267.04 | 0.00 → 0.00 | 0 → 0 | 675.05 → 652.89 |
| wide-append | 25.96 → 26.11 | 3.32 → 3.30 | 0.00 → 0.00 | 0 → 0 | 14.46 → 17.13 |
| wide-page | 27.18 → 27.12 | 7.85 → 8.28 | 0.00 → 0.00 | 0 → 0 | 920.99 → 941.04 |
| wide-cut | 624.75 → 624.95 | 7.74 → 7.95 | 65.03 → 0.00 | 0 → 0 | 1557.48 → 1544.88 |
| wide-pack | 228.18 → 224.11 | 7.56 → 7.74 | 130.07 → 0.00 | 0 → 0 | 2592.80 → 2549.26 |
| wide-restore | 625.59 → 559.64 | 7.84 → 7.62 | 65.03 → 0.00 | 0 → 0 | 2718.96 → 2690.76 |
| chain-seek | 54.26 → 54.21 | 3.23 → 3.16 | 0.00 → 0.00 | 0 → 0 | 39.27 → 36.05 |
| chain-keep-0 | 65.95 → 66.18 | 6.20 → 6.24 | 0.00 → 0.00 | 9 → 9 | 2591.76 → 2472.70 |
| chain-keep-10001 | 77.08 → 77.07 | 6.21 → 6.23 | 0.00 → 0.00 | 7 → 7 | 2468.67 → 2639.73 |
| mixed-page | 200.92 → 195.84 | 6.61 → 6.22 | 24.98 → 10.40 | 0 → 0 | 5192.39 → 4907.76 |
| mixed | 130.21 → 127.25 | 10.51 → 10.27 | 0.00 → 0.00 | 0 → 0 | 1800071.85 → 1800074.67 |

All six scale suites followed 106,001 ordered events (6,000 writes,
one initial frame, zero retries), restored 10,000 predecessors in
a 10,001-generation chain with unchanged ledger and images, and
preserved checkpoint and page contents through a 68,158,184-byte
inline round trip. The cold seek targets generation 9,876. Both chain
maintenance phases deliberately sampled a lock wait. Temp bytes are
database-wide deltas. Zero observed bytes do not exclude physical I/O.

The same-run writer p99 median rose from 18.48 to 23.23 ms in this
sequence. In a separate diagnostic with three simultaneous baseline
and candidate pairs (`TestLiveFollow` alone, same scale settings),
medians were 13.94 and 15.36 ms respectively. This diagnostic does not
replace the original measurements. Already live appends bypass the
changed inline check. Shared load, limited repeats and observed variation
prevent a general latency claim. The 65 MiB cut still reached about
625 MiB in one backend.

All six race-enabled mixed runs completed 30 minutes (596–597 cycles
apiece), walked 100,000 ordered events, killed two receivers apiece
and drained broker backlog. There were two scheduled tenants per test
and additional history scopes on each isolated database. The fixtures
overlapped on one Darwin arm64 machine with Go 1.25.3, nats-server
2.14.1 and PostgreSQL 16 Alpine (image 24fe5bafb6d4), limited to
two CPUs and 1536 MiB per database. Scale runs alternated by pair.
Other regression jobs shared this host. Data and failures were
synthetic, database and broker operations were real.

The long runs used frozen Go overlays. The candidate soak began before
the restore-only jsonb_set edit. It never issues retention commands.
The scale runs used both changes. The final harness limits alternating
submission order and peer timing to capacity mode. Both final modes
passed a 21-second smoke run. This is a local comparison, with no
production, physical failover, deployment or release claim.

### Verification

- `gofmt -l` on modified sources, `git diff --check`, `sh -n tests/integration.sh`,
  `go vet ./...`, `go run ./cmd/tessora validate examples/fork.yaml` and
  `uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py`
  passed. All 144 local review digests match.
- `go test -count=1 -race -v ./...` passed 236 top-level tests, 230 skipped.
  `TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -timeout 20m` passed 429,
  37 skipped. Opt-in and subprocess skips are excluded from pass counts.
- `TESSORA_LOAD=segments TESSORA_DENSE_SCALE=1 TESSORA_LIVE_LARGE=1 sh tests/integration.sh -race -v -timeout 10m -run '^Test(LiveFork|LiveLargeCancel|DenseScale|WideLateFault|WideProofFailure)$'`
  passed all five, including a 391-page walk and damaged evidence
  returning 409 with no first page or cursor.
- The first integration run caught two fixtures falling under the
  256-event threshold after deletion. Both now start at 257. A temporary
  overlay accepting all inline comparisons at conversion and checkpoint
  made five corruption cases and the rollover test fail. Restoring the
  guards passed. A forced duplicate audit ID rolled back the second
  restore transaction. Reconnecting and replaying the same key preserved
  the first batch and restored exactly two images. Both restore commands
  refused empty source history. The existing scope denials still pass.
- Claude read the baseline paths, implementation patch and follow-up
  tests in the existing Orca tab. No blocking issue remained in static
  review. The coordinator ran the tests and measurements.

Next unblocked work is the 0.36.0 independent developer pack kit.
Track the writer tail and full-image rollover separately.

## 2026-12-29 · K05 / R01 · 0.36.0 independent Domain Pack kit

Implementation 90460b5 on the local 0.35.0 baseline e1e0d4e.
[Developer guide](../examples/pack-kit/README.md) and
[operator lab](stabilization/developer-kit-0.36.0.md). Added public
pack/author Pair and Serve, the allowlisted offline source exporter,
independent inspection and classification modules, a canonical pair
checker and optional enrollment/approval duties in pack-registrar.sql.
The historical combined default stays available. Updated its reviewed
pin. No runtime host registration, kernel, migration or wire change.

Reproduce with Go 1.24+, Python 3.11+, the cached dependencies and local
integration services described in the operator lab. Use a fresh path.
The broad runs used Chrome and the existing offline 0.6.1 verifier
fixtures where available. Counts are top-level tests for each command,
with overlapping cases counted separately across commands.

```sh
python3 -B tests/export_pack_kit.py kit.zip
python3 -B tests/pack_kit.py --kit kit.zip
sh tests/upgrade_015.sh
(umask 077 && sh tests/signed-pack.sh)
go vet ./...
go test -race -count=1 -v ./...
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -timeout 20m
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
go run ./cmd/tessora validate examples/fork.yaml
python3 -B tests/parity.py --profile legacy-supported-v2
```

Observed locally on darwin/arm64, Go 1.25.3 and Python 3.15.2.

- Repeated exports matched SHA-256
  `02bad0846a3f11f03079ecdaffc3fc15f30a67b44725b4a1f1af90260859f276`.
  A different ZIP failed before extraction. A removed dependency blocked
  the build. Two clean modules and rebuilds from their separate source
  archives matched byte for byte, including four Linux image contexts.
  Each pair of no-cache builds produced matching local image IDs.
- The kit lab passed both TestDeveloperKit subtests and five follow-up
  regressions. It exercised local Docker tasks, PostgreSQL and JetStream
  with synthetic identities, ephemeral Ed25519 keys and real scoped SQL
  sessions. Each domain completed one old task after adoption of the
  newer reader and one new task before downgrade. Downgrade with active
  newer work conflicted. The restored reader accepted new work.
- Swapped source and bundle, self-attestation, wrong key, expired release,
  wrong namespace, repeated enrollment in a used scope, wrong duty and
  designer staging were rejected. After revocation the live lease could
  neither renew nor submit success and the queued task stayed unclaimed.
  Reactivation was rejected. Retirement preserved the two completed runs.
  The used-scope test exercises the combined guard, without isolating
  each table. Recovery of deliberately interrupted work is outside this lab.
- Upgrade regression passed. The legacy signed fixture failed three
  container tests with umask 077 because /task was owner-only. With
  an explicit 0555 mode on that fixture, all ten tests passed under 077.
  The integration run passed 431 and skipped 38. The standalone race run
  passed 238 and skipped 231 with optional fixtures. A clean-environment
  repeat passed 212 and skipped 257. The dedicated labs exercised the
  otherwise skipped kit and signed-pack paths. The broad runs preceded
  the final test-only re-enrollment assertion and ZIP option, both covered
  by the final kit lab. Vet, offline verifier, fork validation and all 144
  reviewed pins passed. The supported profile passed 43/43. Historical
  1.0.0 remains 43/44 with deprecated resolveIncident unmounted.
- Claude reviewed code and negative cases in the existing Orca session,
  built classification in a clean extraction and ran the exact kit lab
  with exit 0. Commander checked its individual results. This same-host
  rehearsal does not certify an independent human handoff, key custody
  or reproducibility across machines. No deployment or public release.

Next unblocked work is the 0.37.0 internal deployment rehearsal, including
the #16 isolation checks. Keep independent human acceptance open.

## 2026-12-29 · A01 / #16 · 0.37.0 repeatable internal pilot

Local implementation 87cf726 builds on d4d99ff. See the
[operator handbook](stabilization/pilot-0.37.0.md). New interfaces are
deploy/pilot-preflight.sql, deploy/pilot-upgrade.psql, the trusted
pilot_client credential check and tests/pilot. No runtime wire,
workflow, migration, Pack or product binary behavior changed.

Reproduce in a clean checkout with the prerequisites in the handbook.

```sh
sh tests/pilot/accept.sh
```

- The full local gate used --kit with the delivered 0.36.0 archive
  (02bad0846a3f11f03079ecdaffc3fc15f30a67b44725b4a1f1af90260859f276).
  Exit 0. Two clean PostgreSQL 16 cells, each initialized from 7cf9a75.
  The old session survived NOLOGIN and saw termination. The migration
  owner applied 014–032 without superuser or RLS bypass, then an unbound
  read returned zero and a write was denied. Wrong tenant and namespace
  controls were populated. Only the approved client received the fresh
  login through the fixture launcher.
- In each cell the legacy waiting case completed once, the maintenance
  Pack moved 1.0.0 to 1.1.0 and back with a second case, and two restored
  copies raced for one witness receipt. Source and loser rejected new
  work and both logins. Winner admitted only the runtime login among
  ordinary login roles. Three root completions, attempts and outputs,
  unchanged releases, same-key replay and late-result rejection.
- On separate fixtures in that gate, seven checkpoint tests, fifteen
  portability scenarios, ten chain tests and both developer kit examples
  passed. This repeats the correctness gates, without new capacity claims.
  During development the unchanged product suite passed go vet ./...,
  offline tests/verify.py, fork validation and legacy-supported-v2 43/43.
  go test -count=1 -race -v ./... passed 238 top-level tests and skipped
  231. TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -timeout 20m passed
  431 and skipped 38. Test-only Go clients in testdata are built separately
  by the pilot. Historical API coverage remains 43/44 (resolveIncident).
- Claude reviewed in the existing Orca terminal. We isolated image identity
  from command arguments, required a clean checkout, restricted restored
  databases, and checked outstanding sessions. Claude ran the handbook
  command on the same Mac, exit 0. Commander compared both sets of eight
  milestones, final cleanup marker, three image and binary identities and
  commit IDs. Both logs identify
  87cf726, correcting the reviewer's later assumption about an older build.
  The independent human sign-off is still open. Preflight encountered a
  real old session. The final connection-count guard observed zero without
  a separate retained-session fault at that point.

Keep #16 conditional. Trust in the DBA, isolated launcher, local daemon and
migration owner is required. This does not protect against a new password
given directly to an old program. No production deployment, migration
crash recovery, multi-host outage, partition arbitration, or #18 historical
certification was tested. Next gate is a second human operator following
the handbook on a separately provisioned internal cell.

## 2026-12-30 · K05 / B03 · 0.38.0 advanced composition

Integrated the 0.34–0.37 pilot series and the separate #16 / #18 follow-up
at 6d062fc, preserving the two evidence histories. The candidate under
test was aa5b1a7. See [advanced composition](stabilization/composition-0.38.0.md)
for the additive control schema, execution rules and deployment boundary.

- A typed call or Map can explicitly inherit the active case and revision.
  The parent input is checked at launch, including later windows. The
  projection cannot supply either identifier. A typed human decision can
  join a scoped signal and a task at a quorum without starting outside work.
- Nested loops retain per-item recovery on pure leaves. An inherited case
  or compensated call rejects a restart allowance. Mixed child checkpoints
  remain on the original run. No migration or role change was required.
- A sequential root can register a pinned handler on each successful call.
  Before dispatch, the control path verifies the outstanding order and the
  settled child's return against both queued inputs. An unknown outcome
  keeps the incident open. No external provider gained a replay path.

### Reproduction and observations

With the local Go cache, Python requirements, Docker images, nats-server,
browser and archive prerequisites described in the test guides, run from a
clean checkout. The final kit argument may point at an independently saved
0.36 export. Omit it to rebuild the kit without comparing the saved zip.

```sh
go vet ./...
go test -race -count=1 -v ./...
python3 -B tests/verify.py
python3 -B tests/parity.py --known
python3 -B tests/parity.py --profile legacy-supported-v2
go run ./cmd/tessora validate examples/fork.yaml
go run ./cmd/tessora validate examples/nested-batch.yaml
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 5m -v -run '^TestAdvanced'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -timeout 20m
sh tests/pilot/accept.sh --kit "$KIT"
sh tests/compat16/replay.sh
```

- Vet, offline verifier and both CLI validations passed. Standalone race
  run had 242 top-level passes and 233 skips. Service-backed race run had
  437 top-level passes and 38 skips. Counts overlap. The supported route
  profile passed 43/43. Legacy remains 43/44 due to retired resolveIncident.
- All 18 focused service scenarios passed. Six quorum cases check ordinary
  arrival, cancellation, expiry, stale evidence and racing votes. Ten undo
  cases cover rejection, ambiguity, cancellation, handler failure, lost or
  reordered entries, corrupt inputs and a cancelled in-flight pure child.
  The other two cases verify nested item replacement after restart and
  reversed completion of two case-bound Map items. Compiler tests also
  check the 192-leaf maximum and reject incompatible or untyped handlers.
- The pilot ran twice on fresh disposable cells, with seven handoff tests,
  fifteen portability cases, ten segment tests and both independent Pack
  lifecycles. The saved developer kit matched SHA-256
  `02bad0846a3f11f03079ecdaffc3fc15f30a67b44725b4a1f1af90260859f276`.
  The earlier compatibility replay at 6d062fc reproduced old code writing
  with a current login in the isolated clone. Keep #16 conditional.
- Claude reviewed the implementation and counterexamples statically in
  the existing review terminal. Follow-ups checked the compiler rejection
  location, exact incident code, outstanding order, cancellation and
  catalog restrictions. No open integration blocker was identified.
  The local coordinator ran the tests separately.

Trust still depends on admitted pure workers respecting their contract.
The new history checks apply to typed control calls. No new production
load measurements, independent historical certification (#18), physical
host failover or public release was attempted. Next unblocked gate is an
independent human operator running the pilot handbook on a separate cell.

## 2026-12-30 · K05 / B03 · 0.39.0 complex workflow lifecycle and recovery

Source under test was 45e164b on top of 2003658. See the
[lifecycle contract and examples](stabilization/lifecycle-0.39.0.md).
The scoped recovery command adds tree. A root operator can replace a
failed pure descendant without replaying its siblings. A settled manual
checkpoint can carry verified reversals, including a call that has settled
before the scheduler collects it. Reversal handlers can compose pure
children. No schema migration or domain adapter is required.

Reproduce on a clean checkout with the existing local fixtures, Go,
Docker, nats-server, Chrome, the offline verifier environment and the
0.36 developer kit at `$KIT`. Keep live providers disabled.

```sh
go vet ./...
go test -race -count=1 -v ./...
python3 -B tests/verify.py
python3 -B tests/parity.py --profile legacy-supported-v2
go run ./cmd/tessora validate examples/fork.yaml
go run ./cmd/tessora validate examples/nested-batch.yaml
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 6m -v -run '^TestLifecycle'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -timeout 20m
sh tests/pilot/accept.sh --kit "$KIT"
```

- Vet, offline verifier and both CLI checks passed. Standalone race run
  passed 244 top-level tests with 235 skips. Service-backed race run
  passed 441 top-level tests with 38 skips. These totals overlap.
  Supported routes passed 43/43. Historical routes remain 43/44 because
  resolveIncident is retired.
- All 18 lifecycle scenarios passed. Seven cover nested recovery, including
  simultaneous equal and different keys, stale results after cancellation,
  an expired ancestor, changed evidence and an unknown outcome. Nine
  cover reversal across segments, early cancellation, failed handler
  recovery, two separately reviewed waivers and corrupted origin, result,
  deadline or visit. The remaining two cover a human and signal quorum
  across scheduler restart and an all-of branch replacement.
- Claude reviewed source excerpts and tests in the existing Orca terminal.
  Follow-ups covered waiver matching, cut-before-collection, cancellation,
  result integrity and actor boundaries. No blocking finding remained in
  that review. The coordinator ran the tests, adding competing keys and
  deadline and visit corruption after the last static review.
- The 0.37 pilot passed twice on fresh local cells. Companion gates passed
  seven handoff checks, fifteen portability scenarios, ten segment checks
  and the independent Pack kit with digest
  `02bad0846a3f11f03079ecdaffc3fc15f30a67b44725b4a1f1af90260859f276`.

No transfer of live human authority, automatic mixed-workflow split,
arbitrary child undo stack, external write replay or cross-version transfer
was added. The pilot uses local disposable services and fixture identities.
Production throughput, physical failover and independent historical
certification remain unverified. Next unblocked gate is independent operator
handoff on another cell. Keep #16 deployment isolation and #18 historical
evidence separate from this result.

## 2026-12-30 · K05 / B03 · 0.40.0 workflow continuity

Tested 52d8f4a on f6eb698, including 0.39.0. See the
[upgrade and pause contract](stabilization/continuity-0.40.0.md).
The recovery endpoint adds previewUpgrade and lineage. Compatible typed
barriers accept migrate. TESSORA_CONTINUE_MIXED opts into automatic
continuation with the existing threshold. Root actions now pause and
resume active descendants in the same transaction. No new storage schema
or business adapter is required.

Reproduce with the same local prerequisites and kit as 0.39.0.

```sh
go vet ./...
go test -race -count=1 -v ./...
python3 -B tests/verify.py
python3 -B tests/parity.py --known
python3 -B tests/parity.py --profile legacy-supported-v2
go run ./cmd/tessora validate examples/fork.yaml
go run ./cmd/tessora validate examples/nested-batch.yaml
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 6m -v -run '^TestContinuity040'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -timeout 20m
sh tests/pilot/accept.sh --kit "$KIT"
```

- Vet, the offline verifier and both CLI checks passed. Supported routes
  passed 43/43. The historical contract remains 43/44 with resolveIncident
  retired. Standalone race passed 246 top-level tests with 238 skips.
  Service-backed race passed 446 top-level tests with 38 skips. Counts
  overlap. The CI selection explicitly checks all nine top-level lifecycle
  and continuity tests for PASS alongside route parity.
- Eleven new service scenarios passed. Map checks a rolled-back preview,
  incompatible input and node changes, competing migration keys, ordered
  results after restart, bounded signed cursors and scope isolation.
  Five pause cases check root and nested leases, resume, expiry and
  cancellation. Three human cases cover automatic and requested transfer
  and buffered evidence after a parent timeout. A fork checks both arms.
  A subprocess exits before the outer commit after successor insertion
  and savepoint release. Recovery and cancellation reverse the call once.
- Claude reviewed design, source excerpts and tests in the existing Orca
  terminal. The coordinator changed traversal to follow durable child
  edges, excluded child-bearing plans from asynchronous drains and added
  current-revision, root lease and expired signal checks. No blocking
  issue remained in the static review. The coordinator ran the tests.
- Two disposable pilot cells passed with cleanup. Seven handoff tests,
  fifteen portability scenarios, ten segment checks and the independent
  Pack kit passed. The kit digest matches the 0.39 entry.

Before rollout, drain pausing work and resume older paused trees manually.
No automatic fleet-wide upgrade check, transfer of live authority or
external replay is provided. A contradictory busy descendant still stops
a cut. Production performance and physical failover remain unverified.
Next gate is independent operator handoff on another cell. Track deployment
account isolation (#16) and historical evidence (#18) separately.

## 2026-12-30 · K05 / B03 · 0.41.0 dynamic workflow upgrades

Branch codex/upgrade-041 on c0d64a2. Engine a760218, pilot inventory
0015cfb, final runtime and policy checks 7c8ed86. See the
[operator guide](stabilization/upgrade-0.41.0.md) for the recovery commands,
ticket and role requirements, scoped admission and abort semantics.
Migration 033 adds upgrade_job, upgrade_item and upgrade_log. Refresh the
login policies after migration and replace old writers before draining.
No production deployment, publication or mainline merge in this run.

Reproduce from the integration checkout with the same local dependencies
and developer kit as 0.40.0. KIT names the existing 0.36.0 kit ZIP.

```sh
go vet ./...
go test -race -count=1 -v ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
python3 -B tests/parity.py --known
python3 -B tests/parity.py --profile legacy-supported-v2
go run ./cmd/tessora validate examples/fork.yaml
go run ./cmd/tessora validate examples/nested-batch.yaml
docker compose config -q
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -v -run '^TestUpgrade041'
TESSORA_UPGRADE_SCALE=1 TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -timeout 10m -v -run '^TestUpgrade041(Capacity|Crash)$'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -timeout 20m
sh tests/signed-pack.sh
sh tests/pilot/accept.sh --kit "$KIT"
```

- Offline verification, vet, both CLI validations and Compose passed.
  Supported operations passed 43/43. Historical parity remains 43/44
  because resolveIncident was retired. The local CI continuity selection
  at 0015cfb passed 18/18 without skips. No remote CI run was requested.
- Standalone race passed 249 top-level tests with 247 skips.
  Service-backed race passed 457 with 39 skips. Top-level counts overlap. The opt-in capacity
  run and the pilot cover cases skipped by the default suites.
- Eight service-backed upgrade tests cover three sequential moves with
  pause and resume, multiple incompatible contracts, arrivals between
  preview and drain, competing jobs and ordered output, an interrupted
  second batch, pending compensation, admission locks, stale revisions,
  role and namespace boundaries and one busy root alongside a safe root.
  A subprocess exited 77 after successor insertion and before outer
  commit. Concurrent identical retries advanced one item. Changed
  content with the same key was rejected. The existing no-resend
  fixture passed separately.
- The separate local capacity test at 0015cfb used real PostgreSQL 16
  on tmpfs, eight producers and generated inputs with an injected clock.
  Creating 10,000 roots took 35.40 s, planning took 0.65 s and scanning
  in batches of at most 32 took 18.85 s. One ready Map moved and 9,999
  roots with queued tasks stayed blocked. Finish failed closed and abort
  kept the first successor. This fixture has a single eligible root.
  Production throughput and a 10,000-move rollout remain unmeasured.
- The first pilot stopped on the old migration inventory before any
  rollout. Adding 033 and checking the three login policies let both
  isolated pilot cells pass and clean up. Companion checks passed for
  seven handoff tests, 15 portability cases, ten segment tests and the
  independent kit. Isolated worker and signed Pack checks passed.
  Upgrade SQL rejected a competing drain. Binding probes rejected excess UPDATE, DELETE and TRUNCATE grants.
- Claude implemented compiler compatibility and tests, then identified
  a missing compensating state, lock inversion and old admission reopening.
  Agy implemented four service cases and checked deployment and CI scope.
  The coordinator fixed admission, strengthened binding checks and ran
  the services. Review used the existing two Orca terminals.

Next gate is an independent operator rehearsal with a high proportion
of eligible checkpoints. Measure concurrent admissions, provider-specific
traffic and lock waits separately. A job cannot move an active lease,
an ambiguous provider outcome or a live approval. An incident needing
a same-release retry requires abort before individual recovery.

## 2026-12-30 · K05 / B03 · 0.42.0 automatic workflow upgrades

Tested implementation `b850d7a` builds on 0.41.0. See the
[operator guide](stabilization/automatic-upgrades-0.42.0.md) for commands
and deployment order. Migration 034 stores one scoped delegation per job.
`autoUpgrade` authorizes preflight, admission drain, bounded transfers and
finish. `upgradeStatus` reports progress and retry state. A permanent
`takeOverUpgrade` leaves the current phase and admission gate intact.
Each batch rechecks the delegating member revision. Per-root audit entries
distinguish automatic decisions from manual commands and scheduler passes.

Reproduce with Docker, PostgreSQL 16, JetStream and the repository test tools.

```sh
go vet ./...
go test -race -count=1 -v ./...
python tests/verify.py
python tests/parity.py --known
python tests/parity.py --profile legacy-supported-v2
python tests/core_profile.py
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 12m -v
TESSORA_UPGRADE_SCALE=1 TESSORA_LOAD=segments sh tests/integration.sh -timeout 22m -v -run '^TestUpgrade042Capacity$'
sh tests/pilot/accept.sh
```

- Independent race run, 229 passed and 286 skipped. Service integration with
  race detection, 446 passed and 69 skipped. These top-level counts overlap.
  All twelve standard 0.42 service scenarios ran. The capacity fixture
  was run separately. Vet, verifier, core profile, Compose validation
  and fork validation passed. Supported parity passed 43/43. The known
  legacy profile still has 43/44 with resolveIncident unmounted.
- The initial separate migration login lacked REFERENCES on the scoped
  member key. After granting only those columns, migrations 015 through
  034 passed. Both isolated pilot cells and cleanup passed, along with
  seven handoff checks, 15 portability cases, ten segment checks and the
  independent kit. No production deployment was attempted.
- A generated single-tenant, single-case workload on local PostgreSQL
  created 10,000 eligible signal waits in 13.86 s and planned in 0.34 s.
  From automatic approval through finish, 667 passes took 145.70 s.
  Concurrent destination starts numbered 1,322 with observed p95 16.44 ms
  and p99 48.42 ms. All 10,000 distinct successors retained deadlines
  and correlation keys, the source refused new starts and a signal
  reached the designated successor's intentionally failing suffix.
  No production latency bound or multi-tenant capacity is inferred.
- Claude implemented the runner and timing tests and reviewed the store.
  Agy implemented service tests, checked the runner and verified pins and
  CI coverage. The coordinator added lock rotation, scheduler attribution,
  revocation takeover and further crash, contention and scale assertions.
  The pre-commit process failure rolled back the successor before recovery.

Next gate is a separate operator rehearsal with dependency-aware routing
and mixed tenant traffic. A planned delegation can reserve the source
even after revocation or takeover. Abort or complete it before another
drain. An incident reported as not_waiting or an unusable target may keep
retrying with backoff and needs operator attention. Takeover is one way.
Unknown external outcomes and active approvals remain ineligible.

## 2026-12-30 · K05 / B03 · 0.43.0 coordinated workflow upgrades and tenant routing

Implementation `642327f` follows `af434e0`. See the
[traffic guide](stabilization/traffic-0.43.0.md) and
[startRouted contract](../contracts/traffic-start.schema.json).
Migration 035 appends operator revisions and per-run routing receipts.
Refresh login isolation and replace all writers together before activation.
`setTraffic` checks both published dependency trees and requires an exact
revision. `upgradeStatus` includes current counts. `stopTraffic` ends a
finished route without reopening its source. Routed starts use the new
traffic endpoint. Explicit release starts and signed triggers keep their pins.
The scheduler requires 100 percent promotion for a routed drain and
rechecks the pinned map before each batch. Only future compatible typed
children can change at a safe boundary. Active windows retain their pins.

Reproduce from the repository root with the offline Python requirements,
Go, Docker, nats-server and the local pilot prerequisites.

```sh
go vet ./...
go test -race -count=1 -v ./...
python tests/verify.py
python tests/parity.py --known
python tests/parity.py --profile legacy-supported-v2
python tests/core_profile.py
docker compose config -q
go run ./cmd/tessora validate examples/fork.yaml
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 12m -v
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -v -run '^TestTraffic043'
TESSORA_TRAFFIC_SCALE=1 TESSORA_LOAD=segments sh tests/integration.sh -race -v -timeout 12m -run '^TestTraffic043Scale$'
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -count=5 -v -run '^TestTraffic043(Race|HTTP|Protection)$'
sh tests/pilot/accept.sh
```

Local results

- The first service run caught two missing route inventory entries.
  Registering the explicit traffic endpoint and fallback fixed the check.
  The service rerun passed 460 top-level tests and skipped 70.
  The independent race run passed 234 and skipped 296. Counts overlap.
  Vet, Compose configuration, fork validation, core and offline checks passed.
  The supported route profile passed 43/43. The legacy inventory still
  reports the known unmounted resolveIncident route at 43/44.
- The local CI selection passed all 39 required cases, including all nine
  standard traffic cases. The final focused run additionally exercised
  the composed API and forced both PostgreSQL lock orders between retirement
  and route activation. Only one contender committed in each order.
  Five repeats of HTTP, protection and contention passed 15/15 on the
  implementation commit with the race detector enabled.
  The scale case ran separately. Changes after the service rerun started
  were tests, commentary, a refreshed source pin and CI summary wording.
- Migration 015 through 035 passed. Two clean pilot cells verified the
  six upgrade tables' login policies, application takeover, Pack rollback
  and witnessed restore. Companion gates covered checkpoint handoff,
  portability, ledger segments and the standalone developer kit.
- Generated mixed traffic on one local PostgreSQL instance alternated
  one-item and three-item Maps. With 30 percent assigned to the destination,
  acme started 676 old and 324 new roots. At 70 percent, beta started 68 old
  and 182 new roots. Promotion to 100 percent admitted 500 and 125 more new
  roots alongside two schedulers. All 1,875 route records matched the bucket
  rule and release. Every tenth request was replayed with its original key.
  The 744 routed source roots and two seed roots all gained successors.
  Elapsed time was 66.88 s including 53.31 s for promotion and drain.
  Start p95/p99 in ms was 23.18/29.98 for acme and 26.68/34.02 for beta.
  This measures scoped admission and migration, with no production SLA.
- Claude implemented the dependency pairing checks and reviewed the store.
  Agy implemented routing and isolation tests and checked deployment, pins
  and the mixed workload. Review led to protecting live targets and shared
  children against competing drains and retirement. The coordinator added
  the storage protocol, API, migration, integration and contention checks.

Next gate is an independent operator rehearsal with separately provisioned
tenant endpoints, sustained worker completions and contention across jobs.
A reserved route can hold both trees even at zero percent. Abort unused
plans and stop finished routes once callers switch. A waiting automatic
job can require intervention. No live traffic or production deployment.

## 2026-12-30 · K05 / B03 · 0.44.0 dual-tenant workflow pilot

0.43 merged in PR #26 at 69d5b60. Its tree matches 38ef4ac and the
post-merge verify run 52715922942 passed. The 0.44 pilot at aab1942
adds a test-only integration mode, SQL census, reconciliation CLI, CI step
and [operator rehearsal](stabilization/pilot-0.44.0.md). The public
protocol, storage schema and production deployment are unchanged.

- On macOS arm64, Go 1.25.3, nats-server 2.14.1, PostgreSQL 16 and
  SeaweedFS 3.96, run
  `TESSORA_PILOT_BATCH=4 TESSORA_PILOT_ROUNDS=25 sh tests/pilot044/run.sh`.
  From 09:03:13 to 09:04:09 UTC the wrapper ran 18 synthetic checks and
  a race-enabled service test (35.89 s). Each tenant completed 102 maps
  and 25 reviews, with four migrations, 127 original admission receipts
  and 331 attempts matched to 331 outputs. Combined Map and review p95
  observation times were 1274.435 and 1008.727 ms respectively.
  The summary SHA-256 was
  `df9536ae2492b591737e8271bb05532b63a17ff15553784e779b122ed70adc3d`.
- Agy independently followed the runbook on a clean aab1942 using
  `sh tests/pilot044/run.sh` with fresh services (09:03:27–09:04:02 UTC,
  service test 20.92 s). Each tenant completed 10 maps and two reviews,
  with three migrations, 12 admission receipts and 32 outputs each.
  The summary SHA-256 was
  `e4128ddd018f4037dd9d9cd46eabefc67ae5893c67f8e15b8b96925ed5ac58d1`.
  Both runs ended with no incident, in-flight run or mismatch. Recomputing
  each summary from its client report and scoped SQL exports reproduced
  the original bytes. The two runs used the same test binary SHA-256
  `3389ebb1244da33cea5884060d0b9f9be579af3140219c1687671769cf97b18c`.
- Local `go vet ./...`, `go test -race ./...`, `python tests/verify.py`,
  `python tests/parity.py --profile legacy-supported-v2` (43/43) and the
  39 service tests selected by verify.yml passed. The legacy --known
  probe still reports the deprecated resolveIncident route absent (43/44).
  Remote CI for 0.44 and the full service matrix were not run.
- Claude implemented broker isolation and reviewed the census and service
  pilot. Agy implemented the report validator and synthetic tests and
  reviewed role isolation. The coordinator added the workload, worker
  processes, permission checks, cutover barrier and separate SQL audit.
  The two tenants reach a shared first-window barrier. The test does
  not require their migration transactions to overlap. The census covers
  the fixture's direct children. Bucket choice, release and ordered output
  assertions are in Go. CI prints the summary only.

Next gate is 0.45 sustained fairness, including slow and noisy tenants.
Agent rehearsal and scripted approvals leave independent human handoff
open. No live provider, shared broker stress, physical failover or
production deployment was attempted.

## 2026-12-30 · K05 / B03 · 0.45.0 fair tenant dispatch

0.44 merged via PR #27 as 3c5e67c with an identical tree to 7ac8fd9.
Main verification run 52719124902 passed. Branch codex/fair-scheduler-045
adds an opt-in process-wide gate, per-slot metrics and alerts. See the
[configuration and test procedure](stabilization/fairness-0.45.0.md).
No schema, domain behavior, workflow profile or public route changed.

- Claude implemented the virtual-time gate, Agy implemented scheduler
  metrics and both cross-reviewed the integration. Their review prompted
  separate saturated service coverage, a cancellation-safe release of
  unsubmitted work and explicit scope for replica limits. The coordinator
  added dispatch integration, configuration, pressure tests, controlled
  traffic, reconciliation, alert rules and CI coverage.
- An initial census included six release publication receipts. The fixed
  query joins admission keys, run IDs, attempts and outputs. An early
  ten-second diagnostic at 12 grants/s measured a 1.3459 light p99 ratio.
  To bound collision delay, the sustained profile uses 32 grants/s with
  ceilings of 8 and 28. The p99 gate remains 1.20. These trial lengths
  and profiles differ, so do not infer a causal speedup.
- At 0d793b0, `sh tests/fair045.sh sustained` exited zero. The local
  arm64 run used Go 1.25.3, nats-server 2.14.1, PostgreSQL 16 and the
  race detector from 09:22:25 to 11:23:54 UTC. Three 30-minute baseline
  periods produced 5,400 light completions and a pooled p99 of 279.207 ms.
  In the 30-minute mixed period acme completed 1,800 workflows at one/s
  (p50 121.778, p95 215.332, p99 245.953 ms), beta 7,200 at four/s
  (p50 101.835, p95 170.576, p99 195.282 ms). Every measured minute
  recorded 60 and 240 completions respectively during mixed traffic.
  Light p99 ratio 0.8809. Maximum observed ready-to-publish delay across
  all phases including warm-up was 667.204 ms for acme and 413.577 ms
  for beta. Including warm-up both tenants matched 7,260 roots, admission
  receipts, attempts and outputs each. No quota deferrals in this run.
  Original service.log SHA-256
  `c569348445ec6d5777c9d1521d42e9de9ae4e8527f6eb651695e2b8d5af15510`.
- Saturation is a separate real-broker test. At 16 grants/s, weights 1
  and 3 produced 6 and 18 deliveries in the first 24, with 48 durable
  messages matched to 48 published outbox rows in 3.000 s. Pressure and
  cancellation probes independently checked lease release. Synthetic
  weighted and starvation tests are separate from these measurements.
- At 8e5b7cd run
  `TESSORA_PILOT_FAIR=1 TESSORA_PILOT_ROUNDS=5 sh tests/pilot044/run.sh`.
  The independent SQL census matched 44 maps, 10 scripted reviews, six
  migrations, 54 receipts and 142 outputs. No incident, residual work
  or unmatched record. Recomputed summary SHA-256
  `ce40af8607babf935ecd244c653b4141f6cf43860b6fde6d5442653cae6e21f5`.
  The delta since the sustained run affects only the mixed test and CI.

- On 8e5b7cd, `go vet ./...`, `go test -race ./...`, the offline
  `python3 tests/verify.py` and `python3 tests/parity.py --profile legacy-supported-v2`
  passed (43/43 supported routes). Legacy 1.0.0 remains 43/44, with
  resolveIncident intentionally unmounted. YAML parsing and shell syntax
  checks passed. `TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 18m -v`
  returned zero with 476 top-level passes and 73 skips. The repeated
  saturation test again gave 6 and 18, with 48 total in 3.029 seconds.
  The ordinary suite skips TestFairLoad045 and TestPilot044, both run
  separately above. Other opt-in skips are outside this acceptance.
- Limits are process-local. The long test measured unsaturated latency
  and the saturated service trial was short. The two trials do not
  establish distributed quotas or sustained overload capacity. CI adds
  smoke and service checks, with no hosted 0.45 result claimed.
  Next exercise failure recovery and operator handoff under backlog.
  No production deployment or release authorization.

## 2026-12-30 · K05 / B03 · 0.46.0 fault recovery and operator handoff

[Runbook and evidence contract](stabilization/handoff-0.46.0.md).
Based on 957f148 (0.45.0, PR #28). Adds an opt-in fault exercise to
TestPilot044, TestEffect046Reconcile, a live legacy-session write probe,
post-activation checks and a local run/verify command. No production
interface or schema change. In a clean checkout with the documented
prerequisites, run:

```sh
python3 -B -m unittest discover -s tests/recovery046 -v
python3 -B tests/recovery046/handoff.py run
python3 -B tests/recovery046/handoff.py verify "$EVIDENCE" "$REVISION" "$MANIFEST_SHA256"
```

- On 1b3e0d5, Commander and Agy ran independently with fresh cells. Both
  matched the scoped SQL exports at 44 Map and 10 scripted reviews, 54
  receipts and 142 outputs, zero unmatched, in-flight or incident rows.
  Five and six migrations respectively. Each exercise ran two fresh
  upgrade and restore rounds. Each had one witness winner, three finished
  roots there and no new history at the source or the losing copy.
- Each run interrupted a real SDK subprocess after claim (exit 86).
  The other tenant completed one result before replacement. WORK and
  RESULTS each delivered sequence one twice, with one attempt and one
  output. Both ACK waits returned to 90 seconds. TestReliabilityReplay
  separately observed consumer exit 76, two deliveries, two blocked
  writers and ACK floor one. The local provider lost a committed reply.
  Reopening and reconciling did not resubmit the unknown operation.
  Discarded reconciliation replies replayed the original receipts.
  Wrong evidence and revoked authorization were denied.
- Each live legacy session passed a zero-row UPDATE control, then failed
  it with 42501 after role revocation. Termination and login denial held.
  The migration and Pack rollback exercised the local pilot only.
- On 1b3e0d5, `go vet ./...`, `go test -race -count=1 ./...`, the offline
  verifier, 18 tests under tests/pilot044 and supported parity 43/43
  passed. Known legacy parity stays at 43/44 (deprecated resolveIncident).
  `TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -timeout 20m` returned
  zero with 477 top-level passes and 73 skips. The opt-in pilot ran
  separately. No pass claimed for other omitted profiles.
- On 519cd32 the only subsequent code changes are stricter Python evidence
  validation and tests. All 19 passed. Both prior reports passed again.
  A fresh full run and offline verification passed at this revision.
  Manifest SHA-256 `0531b7777db5c6e4e18df75a1ae52a10e555ebb4951eb3d85822dd9f01c7abda`.
  Claude implemented the provider exercise and reviewed the handoff.
  Agy implemented legacy-session checks and independently reran the drill.
  OpenCode independently reported rejection of 18 synthetic negative
  examples. These are separate from measured application outcomes.
- The original worker lease remained valid. The witness shares the
  PostgreSQL cluster. No physical outage, real provider, independent
  human sign-off, hosted 0.46 CI, deployment or release is claimed.
  Next unblocked work is 0.47 external developer onboarding and a
  separately witnessed operator handoff.

## 2026-12-30 · K05 / R01 · 0.47.0 Domain Pack developer preview

Implementation 7d12471 on be0f4eb (0.46.0, PR #29).
[Operator guide](stabilization/developer-preview-0.47.0.md) and
[author quick start](../tests/developer047/START.md). Adds a standalone
project initializer, data-only intake, source-pinned operator exercise,
an external astronomy example, gateway and lifecycle tests, and CI steps.
The core, host, public SDK contracts and migrations did not change.

Reproduce from a trusted checkout with the documented local prerequisites:

```sh
python3 -B -m unittest discover -s tests/developer047 -v
python3 -B tests/developer047/preview.py export preview.zip
python3 -B tests/developer047/preview.py sample
python3 -B tests/pack_kit.py
go vet ./...
go test -race -count=1 ./...
python3 -B tests/verify.py
python3 -B tests/parity.py --profile legacy-supported-v2
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -timeout 20m
```

Local evidence on darwin/arm64 with Go 1.25.3 and Python 3.14.4:

- Both exports matched SHA-256 `d06d005b9d30ad808f38187206c8cd63641a8a6b62e7486710ce63f2eec631e5`.
  The SDK subtree matched the 0.36.0 export. Its two original modules
  passed the signed service regression after the new tests were added.
- OpenCode authored stargazing using only the extracted 0.36.0 kit.
  The 0.47 sample recreated its exact source ZIP
  `3b030a7113f4700e658a3b2574a78a6b214db51508be0ea52c70a169a69d8ffa`.
  Agy checked the two task versions independently. Commander reran
  32 classifications and 34 malformed input refusals from the reviewed
  archive. Only the clear, dark, moon-up, faint case changes the result.
- Agy implemented the initializer. On the exported preview,
  observatory was created with new_pack.py, built with check.py and
  reviewed before running with approved source SHA-256
  `f9324ed0c365e50c1c92f3c837aa35ebb26ade5efccc60fcc23a9573d986476b`.
  A wrong digest was refused before build. OpenCode checked the starter
  and flagged missing SDK and UTF-8 BOM handling. Intake now explicitly
  rejects a BOM to match the Go reader. Fourteen offline tests passed.
- Claude implemented and cross-checked the service tests. Agy reviewed
  the withdrawal paths. Commander fixed the gateway location after the
  first negative run, tested wrong tenant, namespace and source at the
  gateway, and required the registration and approval roles to withdraw
  separately after draining. For each new ID the second build matched
  both image IDs. Three runs completed across upgrade and rollback.
  An emergency revocation denied the active lease, queued claim and new
  starts. A separate scope stopped admission, finished its one pending
  run and retired with readable history. Both scopes used live local
  services with ephemeral test signatures.
- Vet, race, offline verification and 43/43 supported routes passed.
  The legacy inventory remains 43/44 with resolveIncident deprecated.
  Service integration returned zero, 478 top-level passes and 74
  skips. Counts exclude nested tests. Opt-in Pack suites above were
  measured separately. Other skipped profiles remain unverified.
- This exercise used one machine and trusted build inputs. An agent
  acting as author does not establish independent human acceptance.
  Next obtain a fresh handoff from an external human developer and
  separate signers, and complete independent operator acceptance.
  No hosted 0.47 CI, production deployment or public distribution claimed.

## 2026-12-30 · K05 / R01 · 0.48.0 Distributed fair dispatch

Base `003945f`, tested implementation `fdef451`.
[Rollout and limits](stabilization/distributed-fairness-0.48.0.md).
The new server option `TESSORA_SCHEDULER_DISTRIBUTED=1` uses the
existing 0.45 weights with a protected PostgreSQL dispatch gate,
shared rate clocks and expiring per-slot ownership. Apply
`deploy/tenant-isolation.sql` before enabling it. Standby and slot
health are exposed on the existing metrics endpoint. No workflow
contract, domain behavior or worker credential changes.

Reproduce with local test services, Go 1.25.3 and the verifier environment.

```sh
export GOPROXY=off
go vet ./...
go test -race -count=1 ./...
python3 -B tests/verify.py
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -timeout 20m
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -run '^Test(Pressure045|Weighted045|SchedulerHost|DistributedHost048|DistributedProcess048|DistributedFailures048|T38)$'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -run '^Test(DistributedProcess048|DistributedFailures048)$' -count=3
python3 -B tests/parity.py --profile legacy-supported-v2
```

- Claude built and reviewed the two-host service fixture and checked the
  takeover tests. Agy implemented slot metrics and reviewed the selector.
  OpenCode implemented the selector and 5,000 seeded comparisons with
  the 0.45 gate, then checked metrics and startup behavior. Commander
  integrated the shared gate, outbox checks, failure paths and process
  harness. The review identified a failed publisher retaining ownership
  and a weak crash assertion. The revised tests require a live lease
  after SIGKILL, a different surviving PID at a higher epoch and no
  displacement by the restarted replica through the end of dispatch.
- An early run counted 9 of 24 primary grants across a replica join.
  The original 4–8 acceptance interval now measures the steady backlog
  before joining. Through join, crash and restart the database observer
  also checks every weighted charge, eligible tie and clock interval.
  A sequence retains violations even if a transaction rolls back.
  A failed probe releases its delivery with the existing 100 ms deferral.
  A healthy peer must dispatch within one second.
- All seven focused checks passed. The three-process test used real
  PostgreSQL and JetStream. With two tenants and weights 1 and 3, the
  first 24 backlog grants split 6/18. The observed shared and tenant
  spacings met 62,500 and 125,000/62,500 microseconds respectively.
  The test recorded 74 committed grants, 55 distinct WORK deliveries,
  55 attempts and 30 plus 25 completed roots. Joining replicas may
  rebuild work with the same dispatch ID. The harness submitted each
  result twice and verified the queues drained. Three additional runs
  split 6/18, 7/17 and 6/18 with 74, 73 and 74 grants, each completing
  55 roots. These ratios are observations under contention.
- Vet, race, offline verification and the 015–035 upgrade exercise passed.
  Full service integration passed 493 top-level tests and skipped 75
  with the same runtime, before expanding the process test from 50 to
  55 roots. The seven focused checks, three repeated process and fault
  checks, vet and race used the expanded fixture. Skips are unverified.
  The route inventory matched the historical contract. Both parity
  commands stop at design/phase2/reviewed.json. Nine scheduler source
  pins await approval. No pin or historical baseline was changed.
  Run python3 -B tests/parity.py --known as well as the profile above
  after review.
- This was a single-machine, single-writer-database lab. Consumers called
  Claim and Apply directly. Separate production workers, sustained mixed
  load, hosted CI and deployment remain unverified. Next exercise two
  independent Pack scopes, three-replica broker failover and withdrawal
  of one tenant under load. The shared host still refuses these profiles.
