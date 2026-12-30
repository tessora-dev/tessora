# Historical record only

# Review register and delivery gates

This is a design record. All runtime evidence remains pending. The current specification supersedes prior planning examples.

## Evidence and review register

* T refers to Technical Review, the shorter Markdown and its DOCX counterpart. T-A1 through T-A5 follow the five attention sections in order. Preserve the narrow demonstrator, measure contention and certify adapters.
* S refers to Spec Review, the longer Markdown and PDF. S-P0 and S-P1 preserve source numbering. S-P2.01–34 follow bullets in printed order across the six categories. S-V1–8 follow its verifier list. The ten suggested contract additions are covered by F01–F12. Answers to the eight open questions appear below.
* E refers to Engineering Baseline Review, the remaining Markdown. E-B and E-S preserve source IDs. E-G01–12 follow the smaller-gap table and E-V1–8 follow its verifier table. Authorship is unassigned. Equivalent formats count once.

### Answers to the eight specification questions

1. Use a statically checkable schema subset and lower shorthand into it. Unsupported comparisons fail publication.
2. Core rejects return with 422. Business return arrives in B03.
3. Bind sources to verified principals and a pinned declaration. Matching evidence needs a protected assertion.
4. Receipt replay requires live authority. Expired leases never regain rights. See docs/runtime.md.
5. Scope releases and manifests by tenant and namespace. Share blobs by digest only behind scoped authorization. Use tenant-wide effect uniqueness and privileged, audited scope selection for sweepers.
6. Use the signed payload and staging sequence in docs/security.md and docs/runtime.md.
7. M1 closes with K01–K05 and the K04/K05 joint gate. M2 closes at B05. M3 closes at R04.
8. Proposed lab targets appear below. Service owners must confirm workload and objectives before B01. No SLA is promised.

## Order and stop conditions

| Gate | Required evidence | Blocked work |
|---|---|---|
| M0a | F01–F05 and F10, strict parsing, typed IR, pinned fixtures, diagnostic corpus | K01 may start only after M0a |
| M0b | F11, scoped DDL and receipt uniqueness tests | K02 requires M0b and K01 |
| M0 complete | All F tickets, S-P0 and E-B1–6 plus V3-B1–3, verified signatures, negative vectors and an independent executable evidence report | K03 and K05 require this gate even for the fake provider |
| M1 | Two distinct workers, restart trace, T01–T12, E-S1–9 designs reviewed, operational targets ratified | No B01 until this gate |
| M2 | T13–T23, full case with return and rejected bid, live directory revocation simulation, fake provider only | No live external money |
| M3 | T24–T32, recovery and load reports, security and provider certification per deployment | Separate explicit production approval remains mandatory |

Use roadmap dependencies as well as these gates. M0 tests are design vectors and schema checks. Their corresponding runtime tests remain mandatory later. K01 and K02 may overlap unfinished M0 work within the two early gates. Do not build the full marketplace, federation, unrestricted scripting or complete third-party compatibility during hardening.

## Operating assumptions for ratification

Proposed isolated benchmark uses three engine replicas, two worker pools, 100 concurrently active runs and one 10,000-item burst. Record CPU, memory, storage, DB version, replication, worker count and broker settings. Run 30 minutes at 50 accepted commands/s. Target p95 committed command latency under 500 ms excluding provider time and p99 eligible dispatch below 5 s under available capacity. Target 99.9% monthly control API availability, recovery within 60 minutes and general data loss window at most 5 minutes. Financial operations require independent provider reconciliation across the entire possible loss window. Unknown exposure keeps writes frozen regardless of recovery targets. No duplicate effects, unauthorized grants or lost acknowledged records within the retained recovery horizon. Measure and review before adopting targets.


## Review disposition versus completion

The original 100 entries in review-matrix.tsv track source observations, including duplicates. Adopt and Adapt define proposed changes. Defer identifies a subsequent phase. Open means implementation and verification evidence is outstanding. No disposition auto-closes a production issue. The next 12 V3 entries are cross-referenced in v3-resolution.md. The target column describes a work product, not necessarily a literal filename. Use the following crosswalk to locate the normative treatment of both blocker lists.

| Finding | Decision location | Evidence still required |
|---|---|---|
| S-P0-1, E-B2 | docs/effects.md, payment-intent and approval schemas, payment.yaml | C03, C04, T16 |
| S-P0-2 | docs/effects.md, signed-assertion schema | C09, C13 |
| S-P0-3 | docs/effects.md, decision and workflow schemas | T15–T19 |
| S-P0-4 | docs/security.md, principal schema, OpenAPI operation security | C05, T04 |
| S-P0-5, E-B5 | docs/runtime.md, receipts key in 001-reference.sql | C05, C08, T14 |
| S-P0-6, E-B3 | docs/runtime.md, docs/security.md, signed-result schema, worker routes | C02, C06, T05–T07 |
| E-B1 | docs/effects.md, effects/begin, record and status operations | C01, C02, C04, C11, T11–T12 |
| E-B4 | error-registry.json and result schema | C07 |
| E-B6 | docs/effects.md, subscriptions PK and active_wait index | C09 |

Before implementation approval, assign named reviewers for security, payments, database and operations. Record accepted performance targets, provider authority mapping, live directory claim mapping, issuer rotation process and tenant retention schedule. Unknown values block the affected integration only.

## Separate design and engineering sign-off

For design review, require a normative rule, a traceable contract location and an expected oracle per V3 finding. Before K03 and K05, engineering review must independently run F12 verification including signature, digest, calendar, compiler and database negative cases. S1 is intentionally split at this boundary. No code delivery is part of this specification revision. B03 later closes the separate S7 fixture dependency for T18 and T19.

## 0.3.2 amendment

The 19 subsequent dispositions in review-031.md correspond to C27–C45. Keep worker transport and holder checks in F06 before K03. Require the kernel role and atomic task lock design in F11 before K02. The manual proof, retry, consumption and permanent reservation contract must pass the payment review before K05. F12 owns diagnostic translation, the six positive signed envelopes and the 28 negative vectors. T18 and T19 still require the full B03 procurement workflow. The 0.3.2 contract is a specification candidate. Passing a static example does not close a runtime acceptance case.

## 0.3.3 entry criteria

The V32 prefix separates the two latest reports from prior IDs. All 47 items retain open engineering evidence. C46–C57 extend the previous corpus. For current gates apply the edition plan in addition to the dependency column. The two documents track specification readiness and runtime delivery separately. F12 requires independent controls for every negative, including the two corrected policy examples. K02 requires 002 and the transition catalog. K03 requires JetStream conformance. K05 consumes F08 fixtures before live B02 issuance. No implementation changes are scheduled against the 0.1 repository through the 0.6 specification baseline.

## 0.4.0 specification handoff

The M1 transition, worker, storage and execution-policy contracts are supplied in this edition. C58–C77 extend the corpus. Design coverage is independent from engineering acceptance. Use implementation-04.md for build dependencies. No M1 runtime evidence is asserted.

## 0.4.1 evidence gates

Apply review-040.md and C78–C108 in addition to previous gates. F12 requires the reproducible verifier described in acceptance/verifier.md. A static schema pass cannot waive a causal replay, isolation or performance failure.

## 0.4.2 extension

Apply Runtime conformance and C109–C132 in addition to the inherited corpus. Historical 0.4.1 counts remain scoped to that snapshot.

## Current release gates

H01–H26 add mandatory checks to the historical gates. Prior design coverage is not evidence of runtime closure.
