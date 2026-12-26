# Domain pack management · 0.8.0

## Scope for #14 and #17

The development host loads one trusted pack per process. A Studio administrator
can inspect compatible editions, schedule a change or cancel it. The operator
activates the pending edition by starting a matching host. Code, credentials,
tenant selection and executable paths stay outside the browser. Signed task
packages still use the separate Registry. This feature does not deploy a
workflow or change which release a run references.

| Selector | Reader behavior |
|---|---|
| `maintenance` or `maintenance@1.0.0` | Uses the original defect check. A bare name stays on its explicit default. |
| `maintenance@1.1.0` | Retains the original rule and its lock. The new rule holds an inspection if either defect or overdue is true. |
| `procurement` or `procurement@1.0.0` | One edition. Native service records require the matching application and its fixture provider. |

New editions must come from the [trusted factory catalog](../../examples/packs/packs.go).
Supply a unique selector, stable decision locks and tests for both reader
directions. The manifest hash covers the selector, public declaration and
declared reader pins. Review the executable separately. Changes under the same
version that alter the manifest will be refused. Rebuild the original artifact
or register a new edition. Never substitute a new digest in the database.

## Before enabling a namespace

1. Use disposable development data for the first rehearsal. Back up the
   database and retain the exact prior binary and catalog. Drain all old
   schedulers, consumers and writers before the upgrade. Binaries before
   0.8.0 cannot observe the new reader lock. Do not mix them with managed hosts.
2. Apply [014](../../migrations/014_pack_lifecycle.sql) after 013 **even when
   management is disabled**. New volumes use Compose initialization.
   Existing volumes need the migration job or a scoped operator running
   `psql -X -v ON_ERROR_STOP=1 -f migrations/014_pack_lifecycle.sql` once
   against the intended database. Check owner, forced RLS, scoped policy,
   primary key and SELECT/INSERT-only runtime grants. Do not drop the log on
   rollback. The job's existence probe alone cannot establish those grants.
3. Confirm every active release and every retired release with nonterminal
   runs can be read in a restored copy. Old digest formats, a missing reader,
   or a corrupt graph or lock can prevent **even a same-edition restart**.
   For service releases provide the original fixture directory, object
   storage, matching application adapter and provider. The adapter checks
   graph and lock without contacting the provider. Preserve the effect
   ledger and investigate ambiguous writes without resending.
4. The pilot uses `cmd/server` in `acme/lab`. Set `TESSORA_TENANT=acme`,
   `TESSORA_NAMESPACE=lab`, `TESSORA_DOMAIN_PACK=maintenance@1.0.0` and
   `TESSORA_PACK_MANAGEMENT=1` on every scheduler. Configure an HTTPS OIDC
   issuer, client ID and redirect URL with `TESSORA_OIDC_ISSUER`,
   `TESSORA_OIDC_CLIENT_ID` and `TESSORA_OIDC_REDIRECT_URL`. Keep secrets out
   of Compose and source control. The separate workflow history feature uses
   `TESSORA_WORKFLOW_VERSIONS=1`. The standalone control service uses
   `acme/staging` and has no pack catalog. Keep that service out of the
   managed scope.
5. Start the selected host. First adoption records revision 1. Adoption
   persists even if a later startup step fails. Once enrolled, the namespace
   needs managed hosts. Turning off the flag does not undo adoption. Check
   readiness and the active selector before admitting traffic.

## Schedule, activate and recover

In Studio connect as a member with both draft edit and package management.
Open **Domain packs**, review the active edition and pins, then choose
**Check** on the desired edition. A zero count for damaged and unsupported
releases enables **Schedule**. Refresh the panel after an ambiguous response.
Only one change can be pending. Cancel it before scheduling a different one.
The active edition keeps serving until host activation commits.

Drain old processes, set the exact target selector on the replacement host,
and restart it. Every managed startup checks compatibility under an exclusive
namespace lock. The browser preview and stage may race with a publish. Neither
can override this last check. A failed transaction leaves the previous state
intact. Restart the exact previously active configuration, fix the incompatibility
or cancel the change. On success, verify readiness, the expected active pin,
the next revision and an empty pending field. Start matching peers. A stale
0.8.0 process cannot start another scoped transaction in that namespace.

After committed activation, recover the matching active build and configuration
first. To return to an earlier edition, use the same schedule and restart
procedure in reverse. There is no emergency bypass. A 1.1-only release blocks
downgrade until explicitly retired and its runs terminal. Incident and unknown
states keep their reader. Keep a compatible host available while investigating.
An intact wait with no local reader retains its deadline, defers retries and
queues one `reader_required` notification per visit. Delivery to a human
requires separate operational monitoring.

Drafts and archived snapshots are outside the runtime scan. Use
[version history](workflow-0.7.0.md) to restore a compatible snapshot or copy
the latest applied revision to a disabled draft. Copy retries recheck the source
revision, parent, digest and current access. Keep the original pack available
for drafts that cannot be recompiled. Test this before a downgrade.

## In-flight pure tasks during a switch

Use the [two-host broker drill](../../tests/handoff/README.md#real-jetstream-and-lease-expiry)
before switching a managed namespace. Upgrade the control endpoints and
workers together. Drain older builds first. A pre-fix worker may ACK a
dispatch on any HTTP 409, and a pre-fix consumer can pull from RESULTS
while its reader is fenced.

The lab server configures streams and consumers, adopts the approved
reader, then rebuilds outstanding work under that reader. A failed rebuild
after adoption does not undo a committed pack change. Restart the active
edition. A deleted results consumer makes readiness fail. Restore the
reviewed durable configuration before resuming consumption. Staging
uses separately provisioned streams and does not adopt packs automatically.

Both worker entry points check their API's readiness before each pull.
The worker claim and renewal routes return HTTP 503 on a local reader
conflict. STALE_LEASE and KEY_REUSED remain 409. The scheduler checks
reader compatibility before pulling one result and checks again under
lock when applying it. A switch between checks may cause redelivery.
When a pure task's lease expires, preserve the logical task, issue a fresh
dispatch and reject old results even during the new attempt. On a lost
acknowledgement, expect the same result ID, one inbox disposition and one
output. Never delete the durable to force another try.

Readiness is advisory. Monitor unclaimed work and max-delivery advisories,
especially if every eligible host is offline. Separate delivery limits
from the three-attempt application budget. This procedure grants no
authority to retry external writes or promote a second database.

## Scheduler and storage cutover

Run the [two-scheduler drill](../../tests/handoff/README.md#concurrent-schedulers-with-database-and-broker-failover)
before changing a managed cell. Both schedulers must be compatible with
the active reader. A valid worker lease belongs to its attempt, principal
and epoch, and can be renewed under the new compatible reader. Reuse the
same renewal key only for the same request. A duplicate delivery can wait
behind the original inbox reservation. Require one durable disposition
before treating the result as handled.

The lab server accepts TESSORA_JETSTREAM_REPLICAS=1 (default) or 3.
Supply a real three-node cluster for 3. The staging control process still
uses provisioned R3 streams. Stream creation on an existing name requires
compatible configuration. Retry of a three-replica placement refusal
(10005) is bounded to eight seconds per stream and covers creation only.

Before upgrading an existing volume, compare the stream configuration
against Broker.setup. Old WORK installations from before bd0217a may lack
the per-subject cap. Drain publishers and claims, reconcile outstanding
messages with their database rows, export the configuration and take a
verified stream snapshot. Have the broker administrator apply the reviewed
changes in place. For WORK these include MaxMsgsPerSubject 32, DiscardNew
and DiscardNewPerSubject enabled. Preserve existing subjects, messages,
durables and their ACK positions. Verify quorum, configuration and counts
before resuming. If safe in-place migration cannot be verified, keep the
previous deployment paused and restore the prior reviewed configuration.
Startup does not resize or delete an incompatible stream.

Server and control database connections require a writable target.
Readiness and the result pull guard recheck this in a scoped transaction.
They cannot establish that a writable node is the unique primary. Use
an independently fenced writer endpoint. Follow [R03](../r03-operations.md)
for placement, controlled promotion, replication lag and reconciliation.
Never use the disposable fixture as a production failover controller.

## API and evidence

The opt-in extension is `POST /v1/namespaces/{namespace}/registry/packs`.
Use an authenticated session, CSRF protection for cookie requests and a fresh
`Idempotency-Key` per command. Repeat the same payload and key for a retry.
The [request contract](../../contracts/pack-lifecycle.schema.json) rejects
extra fields. Read actions do not create mutation receipts.

| Action | Additional fields | Result |
|---|---|---|
| `status` | None | Latest scoped event and matching editions |
| `preview` | `target`, `pin`, `revision` | Checked, unsupported and broken counts |
| `stage` | Same fields as preview | Next revision and action |
| `cancel` | `revision` | Next revision and action |

Read the latest state after a mutation. A replay returns the original receipt.
A 409 requires checking the current revision, pin, compatibility and key usage.
A 403 requires current access. A 404 can indicate a disabled feature or hidden
target. The append-only event records the scope, active and pending selectors
and digests, revision, actor, action and time. No result here certifies a release.

## Reproduce

Run from the repository root with the existing offline Go dependencies, Docker,
OpenSSL, nats-server, Node and local Chrome. The harness owns the disposable
services. Use only synthetic sessions and the fixture provider.

```sh
export GOPROXY=off GOTOOLCHAIN=local GOWORK=off GOENV=off
export TESSORA_TEST_CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
docker compose config --quiet
TESSORA_DOMAIN_PACK=maintenance@1.1.0 go run ./cmd/tessora validate examples/maintenance/pack/inspection-v11.yaml
go build ./...
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
for suite in tests tests/matrix tests/staging sdk/python
do
  uv run --offline --no-project --with-requirements tests/requirements.txt python -B -m unittest discover -s "$suite"
done
python3 -B tests/parity.py --profile legacy-supported-v2
sh tests/integration.sh -timeout 3m -v
sh tests/restore.sh
```

Run `python3 -B tests/parity.py` separately for the historical strict
comparison. It still exits 1 on `resolveIncident`. The known-exception mode
prints the same failure with exit 0. For the default, unmanaged process restart
exercise, clear optional host configuration and run `sh tests/m1.sh`.

For manual accessibility review, navigate from Connect using Tab, activate
Check with Enter, confirm the result is announced, then use Escape and verify
focus returns to Domain packs. Repeat with an unauthorized designer, at 320
CSS pixels and with a screen reader. The automated test uses a private
same-origin fixture frame for exact width and programmatic browser actions.
Production still forbids framing.
