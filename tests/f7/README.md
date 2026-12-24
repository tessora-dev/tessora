# M2 revision 001 on PostgreSQL 16

## Deployment

Use the Go management entry points in `internal/m2/migration.go` with a
dedicated idle pgx connection as the original database owner, without
superuser or BYPASSRLS. Keep the isolated database separate from the kernel.
The up and down scripts under `migrations/m2` are embedded in the binary. Do not feed
them to the kernel migrator or run them directly. All three entry points
authenticate the external v0.6.1 spec directory with verify.ProfileFiles.

1. Stop writers, drain sessions, record a recovery point and check the
   installed edition against the deployment record. Use the ten restricted
   service roles shown in TestProfile. Keep installer access temporary.
2. For an empty database call `m2.Install(ctx, owner, root)`. The installer
   needs temporary SET membership in m2_head for the frozen scripts.
   Scripts 050, 053, 054, 055 and 060 and F7 commit together. Revoke that
   membership after setup. Never use Install on an existing database.
3. For an authenticated, unmodified 060 database call
   `m2.Upgrade(ctx, owner, root)` once. This preserves rows and installs
   three triggers and two invoker functions. The duties function comment
   records M2/060+001. Duplicate or partial installs fail. A historical
   hand-installed overlay needs separate owner review. Do not adopt an
   unknown version or drop conflicting objects automatically.
4. Require success, close the owner connection, disable installer login and
   verify the scoped service startup checks before resuming traffic.
   The source manifest authenticates inputs. It cannot attest every live
   database object or retroactively validate old settlements. Investigate
   previously posted conflicts separately. Never rewrite evidence.

## Existing data before upgrade

Keep writers fenced. Confirm the authoritative scope list independently.
Before step 3, run [preflight.sql](../../migrations/m2/preflight.sql) through
a scoped audit login for every tenant and namespace. Example for the lab
using psql from the repository root follows.

```sql
\set ON_ERROR_STOP on
BEGIN READ ONLY;
SET LOCAL ROLE m2_audit;
SET LOCAL m2.tenant = 'company';
SET LOCAL m2.ns = 'demo';
\i migrations/m2/preflight.sql
ROLLBACK;
```

A missing or skipped scope is unverified. Stop on any error, including
23514 for missing or nonconsecutive events, conflicting duties or settlement
legs without matching evidence. Preserve the ledger and investigate.
Upgrade runs as the restricted owner. It cannot enumerate all tenants through
forced RLS and does not run this audit automatically. The audit supplements
the original profile. Its enforce_liability trigger continues to reject
non-settlement postings on operations with a liability. The service checks
that trigger, the new guards, scoped policy expressions and service grants
against the PostgreSQL 16 profile. Recheck catalog output before changing
server versions.

See the [disposable CLI](../../cmd/m2-migrate/README.md) for install, upgrade
and a fenced withdrawal with immediate reapplication. TestProfile builds and
runs this CLI. The old TESSORA_TEST_F7 toggle has no effect. For older
reproduction steps use the scripts from their recorded revision, including
the tests/f7 overlays at 50f353c. Never mix those overlays with revision 001.

## Rollback and reapplication

Keep a dedicated owner session open. From a separate management database
set `ALTER DATABASE isolated ALLOW_CONNECTIONS false` for the target
(example name isolated). Drain all other target sessions and resolve prepared
transactions through normal recovery. Call `m2.Withdraw(ctx, owner, root)`.
It checks the installed revision and refuses an open or occupied database.
Removal is atomic and uses RESTRICT. It leaves the five-file profile intact.
The current service refuses this state. Raw SQL on 060 alone permits
self-acceptance, so **keep the database closed**. Reapply with Upgrade on
the retained session, then restore connections from the management database.
If the session is lost, keep service access fenced during administrator
recovery. On failure inspect the catalog and transaction outcome before
retrying. No data repair or automatic replay occurs.

## Concurrency and evidence

Use a maintenance window. Both migrations lock the liability, event and
posting tables exclusively. Retain operation locks across liability creation
and disposition. Use fresh READ COMMITTED transactions and preserve tenant
and namespace through commit. RLS and invoker checks still require trusted
identity, authority and evidence verification by the service.

Only the reporter may quarantine and that actor has no later duties.
Investigators cannot adjudicate in any round. The acceptor cannot settle.
A different investigator may settle. Existing conflicting histories block
new events and each settlement leg, including ancestor budgets. Ordinary
operations without a liability still pass through the original fences.
Write all legs before SETTLED in the same transaction. Each deferred check
requires matching scoped operation and evidence before COMMIT or an
explicit constraint flush.

## Disposable acceptance

With the authenticated spec directory, cached Go dependencies, OpenSSL,
Docker and the local postgres:16-alpine image, run from the repository root.

```sh
TESSORA_VERIFY_ROOT=/path/to/spec sh tests/m2.sh -run '^TestProfile$'
```

Require a passing TestProfile, including the F7 logs. A skip is inconclusive.
The fresh installation stays guarded. A separate disposable baseline database
loads only the five verified scripts to demonstrate raw self-acceptance and
unbound postings, independent Go rejection and dirty-history upgrade.
Only this control reopens after withdrawal to repeat the counterexamples
before reapplication. The test checks role grants, forced RLS, version drift,
all three legs, cross-round conflicts and changed scope. Missing or mismatched
evidence must fail real COMMIT with 23514 and f7_liability_settlement.
A second transaction must read three committed legs of 70 tokens, 145
microUSD and one call each matching the version-six SETTLED event.
