# Workflow versions · 0.7.0

## Decision for #13 and #16

Keep one ordered history per native Studio draft. Use the existing PostgreSQL
store and the review and publication boundaries of R01. This pilot adds no
branch merge, automatic deployment, Git synchronization or second database.
It never infers snapshots from older edits or runs.

| Identifier | Meaning | Changes when |
|---|---|---|
| Draft ID and revision | Mutable working copy and optimistic edit token | Applying a patch advances the revision |
| Draft ID and version number | Saved design in this tenant and namespace | Explicit save changes graph, layout or pinned content |
| Graph digest and lock digest | Executable definition and dependencies | The compiler produces different execution content or dependency locks |
| Release ID | Immutable publication selected by the caller at start | A publisher explicitly publishes another definition |

A layout-only save may add a design version with the same execution digest.
The graph's own version field stays intact. Choosing a saved version never
changes the active release. New starts use an explicitly selected release ID.
Existing runs retain their pinned release ID.

## Use Studio

1. Apply the upgrade below. Follow [R01](../r01-studio.md) for OIDC, membership,
   package installation, sign-in and CSRF. Open Studio and click **Connect**.
2. Open or create a native draft. Preview and apply any outstanding changes.
   Select **Version history** and then **Save version**. Save the draft ID.
3. Apply another change and save again. Select a row to compare its graph and
   layout with the saved working copy. Use **Compare versions** for a specific
   second version. Older pages use the last visible number as an exclusive cursor.
4. Select the source and use **Restore v… to new draft**. Cancel leaves the
   current draft untouched. Confirm creates a separate disabled draft at
   revision 1. Record the new ID. The original history, runs and grants remain
   unchanged. The copy starts with no saved versions.
5. Review the new draft independently. Use the existing publisher and verify
   the graph and lock digest before selecting its release for new starts.
   No release, approval, signature or permission is copied by restoration.

If a request is denied, Studio rechecks access to the open draft before keeping
local edits. Loss of access clears the workspace. An interrupted response may
hide a committed mutation. Retry with the same key, body and reader edition. Browser retry
keys are session-local and do not survive reload. Check the existing outcome
before submitting another intent. A pending key can recover the original
receipt after a lost response. Switching pack edition can invalidate that key.

## Contract and failure handling

The opt-in endpoint is POST `/v1/namespaces/{namespace}/drafts/{id}/versions`.
It uses the existing access session, edit permission and CSRF rules. Send
`Idempotency-Key` on each request. [Request schema](../../contracts/workflow-versions.schema.json)
is independent of the frozen legacy OpenAPI profiles. Read operations return
current data. Only mutations record durable receipts.

| JSON request | Result |
|---|---|
| `{"action":"list"}` | Current revision, head (0 when empty), pack, restoreOnly and at most 20 rows in descending order. Add `"before":21` for earlier rows. |
| `{"action":"save","baseRevision":1,"parent":0}` | Version, revision, execution and content digests, and created flag. Supply the actual current revision and head. |
| `{"action":"read","version":1}` | Recompiled snapshot, layout, dependency lock map and digests |
| `{"action":"restore","version":1}` | Disabled draft plus source ID, version and content digest in the receipt |
| `{"action":"copy","baseRevision":3,"parent":2}` | On a pack version change, copy the currently applied revision to a new disabled draft and return its ID and source receipt. |

The transaction authenticates before checking the receipt and locks the draft
before reading the head. Concurrent writers with the same parent cannot create
siblings. A matching retry returns the original result while authorized.
An unchanged head returns `created=false`. Request keys are scoped by tenant,
namespace, actor and draft. Changing arguments under the same mutation key
conflicts. Reopening history after a conflict refreshes the head. Reopen the
draft if its revision changed. Missing or revoked access, imported evidence,
invalid requests and hidden resources fail closed.

The content digest covers the format tag, pack ID and version, graph, layout,
execution digest and lock digest using the existing canonical encoder.
A snapshot records design content. Approval requires a separate review. Version reads and
restores recompile the graph, verify scope, check the lock map and digests,
and enforce current package policy. The runtime can only select and insert
version rows. Retain referenced draft IDs. There is no cascading delete.

After a same-ID pack change, previous history is restore-only.
Trying to append returns 409 with `VERSION_REQUIRES_NEW_DRAFT`.
Choose **Copy current draft** to preserve applied edits made since the last
snapshot. Confirm and save a first version under the new reader. A stale
revision, stale parent or incompatible compilation returns a conflict.
To recover a specific saved snapshot instead, choose **Restore**. A compatible
reader must reproduce the original digest and locks before the user can
create a new draft under the new pack version. If incompatible, retain a
compatible reader in the original environment for review. Do not rewrite an
old lock. A different pack ID cannot open the history. A pack change alone
never upgrades running workflows.

## Upgrade and rollback

Apply [013](../../migrations/013_workflow_versions.sql) after 012 before
enabling the feature. Existing volumes need an explicit upgrade. Compose
initialization runs only on fresh volumes. The control job checks for existing
objects and resumes committed steps. Its staging setup uses
[migration role grants](../../tests/staging/migration-grants.sql) for the
isolated rehearsal. Migration 012 needs ownership of timers. Migration 013
requires references on the three scoped draft key columns. Inspect existing
ownership before any managed deployment. Keep these privileges off runtime roles.

Set `TESSORA_WORKFLOW_VERSIONS=1` on every OIDC-enabled server and restart
consistently. Compose forwards the flag to both server instances but does
not provision OIDC by default. Verify the capabilities response and a scoped
list request. With the flag unset, the route stays unmounted. To roll back,
disable the flag on all instances, restart and check ordinary draft reads.
Retain the additive table, history and receipts. Mixed writers and cross-host
rollouts need separate rehearsal.

## Local reproduction

Use cached dependencies, PostgreSQL 16 Alpine, the fixture object service,
Docker, OpenSSL, nats-server, Node and a local Chrome executable. Never point
the integration harness at an existing database.

```sh
export GOPROXY=off GOTOOLCHAIN=local GOWORK=off GOENV=off
unset GOPRIVATE GONOPROXY
export TESSORA_TEST_CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
docker compose config --quiet
go build ./...
go vet ./...
go test -race -count=1 ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
for suite in tests tests/matrix tests/staging sdk/python
do
  uv run --offline --no-project --with-requirements tests/requirements.txt python -B -m unittest discover -s "$suite"
done
python3 -B tests/parity.py --profile legacy-supported-v2
sh tests/integration.sh -v
sh tests/restore.sh
```

The integration harness runs TestUpgrade, TestVersionWire, TestVersionHistory,
TestVersionAuthority, TestVersionPackUpgrade, TestVersionMaintenance and
TestStudioBrowser. The maintenance example adds a pure task before the old
run finishes, starts a new run on the second release, and completes both.
The browser test uses real Chrome with synthetic identities. The supported
API profile covers its own 43 operations. The separate historical check
`python3 -B tests/parity.py` still returns 1 for the absent resolveIncident.
