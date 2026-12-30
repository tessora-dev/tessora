# A01 · 0.37.0 internal pilot operator handbook

## Local operator rehearsal

Use an exclusive, clean checkout at the agreed candidate. Run from its root
as a normal user with a trusted local Linux Docker daemon available on
/var/run/docker.sock. No application account, real tenant, secret file or
remote host is required. Record the expected commit independently. Do not
modify the checkout while the test runs.

Prerequisites are Python 3.11+, Git with the full 7cf9a75d153b442e966b1527d56c63ed12d8ea64
object, tar, the Go toolchain specified in go.mod with cached dependencies for
both revisions, native Linux image architecture matching the build host, and
the cached postgres:16-alpine image. A macOS host with a local Linux VM
running Docker and matching CPU architecture is suitable. Allow several
minutes for a cold build. For a manual preflight check the following.

```sh
git rev-parse HEAD
git status --porcelain --untracked-files=all
git cat-file -e '7cf9a75d153b442e966b1527d56c63ed12d8ea64^{commit}'
go version
python3 --version
docker --host=unix:///var/run/docker.sock image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' postgres:16-alpine
```

Match HEAD to the handoff record. Require empty status and successful
commands. The runner checks checkout cleanliness at entry and exit, builds
the engine and reads deployment SQL from Git archives, and uses scripts
and Go fixtures in that checkout. Keep the directory exclusive.

Use the following single command for the second-operator rehearsal.

```sh
python3 -B tests/pilot/run.py
```

Record the candidate, baseline, image IDs, binary hashes, exit status and
number of completed rounds. Expect two fresh cells, each with six PASS
messages for drain, upgrade, Pack rollback and restore. Require exit 0 and
`PASS two clean pilot runs and cleanup`. Any other result stops acceptance.
These six lines must each appear exactly twice.

```text
PASS NOLOGIN alone leaves original session alive, preflight rejects until drain
PASS revoked live writer denied with 42501, terminated login stays blocked
PASS 014-035 migration login, upgrade isolation policies, scoped reads and writes, old workload excluded, app takeover
PASS same image and database, Pack 1.0 to 1.1 to 1.0, stale claims denied
PASS sealed dump, two restores, one witnessed writer, three completions, three outputs
PASS post-handoff source and loser offline, histories unchanged, unique witness
```

Success output contains build identities and status. Treat failures and
companion output as private diagnostics. If capturing output, use umask 077
and a fresh directory from mktemp -d outside the checkout. Redirect stdout
and stderr to a file in that directory and record the exit code immediately.
Preserve only sanitized evidence. Never copy secrets, raw dumps or workflow
payloads to the handoff report.

## Maintainer gate

For the complete gate use the command below. It includes the rehearsal,
seven checkpoint tests, fifteen portability scenarios, ten history tests
and the two-example developer kit lab. Each group uses separate disposable
fixtures at the same candidate. The history checks exercise correctness.
Capacity measurement remains in the 0.35 report.

```sh
sh tests/pilot/accept.sh
```

Also require a matching local default Docker context, cached
chrislusf/seaweedfs:3.96, nats-server, openssl and a working Go race
toolchain. Companion services use ephemeral loopback ports. To test a
delivered developer archive, append `--kit /absolute/path/to/kit.zip`.
This compares it with a fresh export before use. Require the final
`PASS 0.37.0 pilot` line with the agreed commit and exit 0.

## Controlled change sequence

These are the exact responsibilities behind the rehearsal. The runner
provisions only its own disposable cluster. Keep all other clients out
throughout the change window. A database administrator, the migration
owner, the local daemon and the launcher are trusted. Never use these lab
names, cleartext test network or local administrative authentication as
production provisioning.

1. **Inventory and stop intake.** Record the cluster and database identities,
   tenant and namespace, current schema, releases, Pack pins, in-flight
   work, credentials by identity, workers, publishers and schedulers. Prove
   the database is at the approved 013 baseline and save a protected recovery
   point before DDL. This lab recreates 013 from the historical SQL and
   checks the files against the candidate. It has a pure waiting parent
   and a queued child. Do not continue with unexplained writes, unfinished
   external effects or incomplete broker inventory.
2. **Drain.** Shut off old workload scheduling and secret access. The DBA
   disables the retiring login, revokes runtime membership and CONNECT,
   terminates its remaining sessions and verifies zero sessions and prepared
   transactions. The lab proves NOLOGIN alone leaves the same backend able
   to read. In that session a zero-row UPDATE succeeds before revocation
   of runtime membership and must fail with 42501 afterwards. Fresh legacy login must fail with 28000 and the live client
   must observe 57P01. Keep retired names disabled. A stale workload given
   the replacement login can still write.
3. **Isolate and migrate.** On the dedicated offline lab database the DBA
   creates a fresh LOGIN role named migration with NOSUPERUSER,
   NOBYPASSRLS, NOCREATEDB, NOCREATEROLE, NOREPLICATION and no memberships.
   Assign it ownership of wf and every wf table, grant CREATE on the
   database, revoke CONNECT from PUBLIC and every other ordinary login
   and grant CONNECT to migration alone. Check inherited access too.
   The DBA sequence is executable in `tests/pilot/run.py` in rollout and
   drain. The migration owner can change policies and register bindings.
   Protect its access as administrative authority.

   From the repository root with a separately protected migration connection
   to the verified offline 013 database, the psql entrypoint is

   ```sh
   psql -X -U migration -d pilot -v owner=migration -v retiring=oldreader -v replacement=newreader -f deploy/pilot-upgrade.psql
   ```

   Read-only checks alone use `deploy/pilot-preflight.sql` with the same
   arguments. The entrypoint holds a cooperative session advisory lock and
   checks scope before and after 014–035 and tenant isolation. The two
   baseline sentinel tables cannot detect arbitrary schema drift. Each
   migration commits separately. On a partial failure stay offline, preserve
   diagnostics and rebuild from a verified clean baseline. Never guess a
   resume point, rerun blindly or start an older scheduler.
4. **Admit the new application.** Verify the unbound migration owner cannot
   read or insert application rows. Create separate fresh runtime and recovery
   logins with runtime membership. Register each name and role OID in
   wf_security.binding for exactly acme/lab. Disable migration login and
   check effective CONNECT grants and sessions. Verify both visible and
   hidden controls and denied writes on a disposable copy. The launcher
   in `deploy/pilot_client.py` checks the created container against the
   approved role-specific image ID and launch restrictions before resolving
   the credential. The same arguments with the old image must fail. Deliver
   secrets only on stdin. This depends on the trusted launcher creating the
   container. It offers no protection against daemon control, arbitrary
   containers or independent access to credentials.
5. **Separate application and Pack changes.** The current engine indexes
   chains and adopts the compatible maintenance 1.0.0 Pack on the same
   database. Refuse an unrelated reader. Finish the pre-upgrade task once.
   Stage 1.1.0, reject stale claims and ticks, finish the second case and
   stage back to 1.0.0 on the same application image. Check the five Pack
   events and unchanged release. Start a third waiting case. No reverse SQL
   migration or legacy binary rollback is allowed.
6. **Restore and elect.** Use the [planned handoff contract](recovery-0.22.0.md)
   with one writable PostgreSQL cluster and a separate durable witness
   database outside every workflow dump. Seal the source twice to the same
   digest. Restore two isolated copies from a custom-format dump. Check
   history and release hashes, attempt and output counts, and refusal of
   readiness and Start on both copies. Race two activations with the same
   seal. Require one winner matching custody.activation and an already-active
   receipt on retry. If ambiguous, stop intake, keep all copies fenced and
   inspect the witness. Never recreate the witness or choose a writer by
   timeout. Confirm source and loser reject readiness and Start. Revoke
   CONNECT on both, check zero sessions and actual 42501 denials for both
   logins. Allow only the runtime login on the winner. Finish the third
   case there and verify exactly three successes, three attempts and three
   outputs with no forbidden run. Recheck the unique activation, denied
   logins and unchanged histories of source and loser after completion.
   After activation use a new authorized
   handoff for any future move. Never unseal the old source.

## Failure and sign-off

On an interrupted lab run, identify the exact resources on the local daemon
from this run's image IDs, pilot network and container membership. Remove
only verified disposable resources after checking for active clients. For
example, with the exact network ID in NET, inspect membership before any
cleanup. Image tags can be shared across rounds. Do not infer ownership
from a prefix alone.

```sh
docker --host=unix:///var/run/docker.sock network ls --filter name=pilot-
docker --host=unix:///var/run/docker.sock network inspect --format '{{json .Containers}}' "${NET:?verify network ID first}"
docker --host=unix:///var/run/docker.sock ps -a --no-trunc --filter "network=$NET" --format '{{.ID}} {{.Image}} {{.Status}}'
docker --host=unix:///var/run/docker.sock image ls --no-trunc --filter 'reference=tessora-pilot-*'
```

Never
use a global prune. Normal exit unwinds the containers, network and image
tags. A hard kill can interrupt cleanup. Rehearse again from a fresh cell.

Record operator identity and whether the operator was a person or an agent,
commit, environment, timestamps, results, exceptions and disposition.
Second-person acceptance requires an independent human sign-off. The
test clients use the actual engine Store and fixture identities. They do
not deploy cmd/server, exercise production identity or secret distribution,
prove malicious administrator isolation, recover from a partially applied
migration, test an actual machine outage or network partition, or allow
cluster-wide rollback of the witness. Public release and historical
certification have separate decisions.
