# F7 liability duty checks for PostgreSQL 16

This optional overlay applies only to the isolated M2 profile. The frozen
transition and posting triggers stay active. The two immediate invoker triggers read
the scoped liability and all its events under forced RLS. Only the reporter
may quarantine. That actor cannot participate later. Investigators cannot
adjudicate in any round, and the accepting actor cannot settle. An investigator
may settle after someone else accepts. A conflicting prefix blocks the next
event even when its author has no previous duties.

In 050-profile.sql lines 412–423, liability_fence checks the latest state,
phase and capped amounts. It never compares investigators with adjudicators.
Before each settle insert, F7 checks all rounds of the unique liability for
(tenant, ns, op), including on namespace and root postings. Operations without
a matching liability pass through. The original fence still checks ACCEPTED.

Each settle leg queues a deferred constraint trigger. At commit or when
constraints are forced immediate, it requires a SETTLED event for the same
tenant, namespace and liability linked to the operation, with the same
evidence digest as the leg. Keep the original scope active until the check.
Write all three legs before SETTLED and only then force constraints immediate.

The optional test also exercises real COMMIT. Missing or mismatched evidence
must abort the transaction. After the rollback checks, it reinstalls the overlay
for the normal final transition and reads the three committed legs joined to
the matching version-six event in a second transaction before removing it.

## Acceptance

From the repository root, use the authenticated v0.6.1 spec directory and a
locally available postgres:16-alpine image with Docker, OpenSSL and Go.

```sh
export TESSORA_VERIFY_ROOT=/path/to/tessora-0.6.1/spec
GOPROXY=off TESSORA_TEST_F7=1 tests/m2.sh -run '^TestProfile$'
```

Require a passing TestProfile and the F7 log lines. A skip is inconclusive.
The harness creates a disposable cluster. A separate management connection
rehearses installation over a self-dispute and a self-acceptance in separate
transactions that roll back. Require all three raw settlement legs to pass
deferred checks before installation, then each leg individually to fail with
F7 after installation. An unrelated operation must still reserve and settle.
It switches to m2_metering for the fixture writes. Service clients retain
their original logins. The regular metering client must reproduce raw
self-acceptance before installation and after removal, rolling back both.
With independent review and acceptance, three legs without SETTLED must
pass before installation and after removal. While installed, the same probe
and a SETTLED event with a different digest must fail at SET CONSTRAINTS
with SQLSTATE 23514 and constraint f7_liability_settlement.
While installed, require SQLSTATE 23514 with constraint f7_liability_duties
for the reporter investigation, same-round and cross-round conflicts in
both directions, and settlement by the acceptor. Require successful raw
independent settlement and Go settlement by the second investigator with
three 70-token, 145-microUSD legs. The rehearsal transactions roll back.
The last authorized transition commits under the reinstalled guard. The
cluster is disposable and the original profile SQL stays unchanged.

## Recovery

The harness runs rollback.sql before resuming the baseline and destroys
the cluster on exit. For a separate disposable installed profile, use an
isolated management session in the isolated database with psql, outside
any transaction. Run each step once and only remove a successful install.

```sql
\set ON_ERROR_STOP on
\i tests/f7/apply.sql
-- After testing
\i tests/f7/rollback.sql
SELECT to_regprocedure('tessora_m2.f7_liability_duties()') IS NULL
 AND to_regprocedure('tessora_m2.f7_liability_settlement()') IS NULL
 AND NOT EXISTS (SELECT FROM pg_trigger
   WHERE tgrelid IN ('tessora_m2.liability_events'::regclass,
                     'tessora_m2.postings'::regclass)
     AND tgname IN ('f7_liability_duties','f7_liability_settlement')) AS removed;
```

Expect true. Installation is a single atomic DO statement. Removal drops
only the three named triggers and both functions in one transaction. On error, roll back
any open transaction and inspect the object names before retrying. No data
is repaired. Install and remove on an idle isolated profile. Use fresh READ
COMMITTED transactions. Existing accepted prefixes are append-only for
metering, and ACCEPTED can only advance to SETTLED. Concurrent inserts cannot
erase a duty conflict. A deferred rejection aborts the transaction
and rolls back its projections. F7 cannot authenticate actors or evidence.
Keep service authorization, evidence checks, operation locks for concurrent
liability creation and disposition, and atomic posting plus event writes.
