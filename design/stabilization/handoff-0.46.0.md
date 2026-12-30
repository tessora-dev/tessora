# 0.46.0 · Workflow recovery and operator handoff

Use this procedure to rehearse worker loss, uncertain external writes and
a planned database handoff. Each phase uses fresh local resources.
Only the mixed workflow phase runs both tenants together. No production
configuration, schema, API or automatic failover policy changes.

## Outgoing operator

Start in a clean, exclusive checkout of the agreed revision with its
complete Git history. Meet the [database pilot prerequisites](pilot-0.37.0.md)
and the [two-tenant prerequisites](pilot-0.44.0.md). Use a disposable local
Docker daemon on `/var/run/docker.sock`, with both images already present,
and a native nats-server on PATH. The runner sets private file permissions,
clears inherited test variables and disables Go dependency downloads.
Keep live credentials outside the lab.

```sh
git rev-parse HEAD
git status --porcelain --untracked-files=all
python3 -B -m unittest discover -s tests/recovery046 -v
python3 -B tests/recovery046/handoff.py run
```

Require an empty status, passing tests, exit zero and a final
`PASS recovery046`. Keep the printed **Evidence** directory intact.
Send only that directory to the receiving operator. Record the full
commit and manifest SHA-256 through a separate trusted change record.
Retain the parent directory privately for diagnostics. Never transfer
credentials, database dumps, raw service logs or application payloads.

## Receiving operator

Use the verifier from the trusted checkout and supply the independently
recorded revision and digest. Verification is offline and does not need
the services. Run it on a stationary local copy owned by your account.

```sh
python3 -B tests/recovery046/handoff.py verify "$EVIDENCE" "$REVISION" "$MANIFEST_SHA256"
```

A pass requires an exact inventory and file digests, complete fault checks,
two full restore rounds and equality between the claimed totals and a
fresh calculation from the client and both scoped SQL exports. Expect
27 completed roots, 27 receipts, 71 attempts and 71 outputs per tenant,
with no incident, in-flight or unmatched row. Require zero exit status.
Repeat the outgoing rehearsal on a fresh cell before recording an
independent operator sign-off. Record the two receipts separately.
Timings, random identifiers and migration counts may differ.

The hash detects changes relative to the trusted handoff. It cannot
authenticate the producer or prove that a person performed these steps.
Keep the trust record separate. Never execute scripts supplied inside
an untrusted report. An incomplete run has no usable handoff. Do not
edit a failed report to make it pass. Preserve it, investigate, and
run the disposable drill again in a fresh directory.

## What must survive

| Boundary | Required observation | If the check fails |
| --- | --- | --- |
| Worker exits after a committed HTTP claim | acme has unacknowledged WORK and queued work. beta commits a result before acme restarts. The same worker session recovers the original live attempt on the second delivery. | Stop dispatch expansion. Inspect the original dispatch, lease, epoch and outbox before changing any worker session. |
| Result commit precedes its acknowledgement | The identical RESULTS sequence returns on delivery two. The tenant history, task, timer, inbox and outbox counts remain stable. Each durable advances its ACK floor. | Preserve the original inbox and delivery identity. Investigate the database transaction before acknowledging or republishing anything. |
| Provider accepts a write but its reply is lost | Reopening the fixture and rebuilding state leaves the operation unknown. Advancing it is refused. Only lookup and authorized reconciliation settle it. No second submit of the first operation occurs. | Freeze progression and retain the operation key. Follow the [effect review contract](effects-0.14.0.md). An absent response supplies no evidence of non-execution. |
| Escalation or reconciliation reply is lost | The same actor and key with the original command return the committed receipt. Changed commands, wrong evidence and removed operators fail. | Check current authorization, registered evidence and the original receipt. Do not issue a new write to recover a response. |
| Old database writer survives login disablement | The same session can still read. The same zero-row write probe succeeds before membership revocation and returns 42501 afterwards. Termination is observed and new login is denied. | Keep issuance paused. Verify membership, live sessions, prepared transactions and access to replacement credentials before proceeding. |
| Two restores compete | Only one activation exists for the sealed digest. After the winner finishes, the source and loser still deny both logins and retain their original history. | Keep all writers fenced and inspect the independent witness. Never select a winner by reachability or reset the witness. |

## Scope of the results

The two-tenant pilot uses the [0.45 dispatch budget](fairness-0.45.0.md)
with four Map starts per round and five rounds. The induced worker exit
occurs on a seed task with backlog, before the concurrent portion. It
uses a pure echo task and the original unexpired epoch. The two durable
ACK waits are shortened to two seconds for that injection and restored
before normal traffic. The database lease remains unchanged. The result
ACK loss uses a test wrapper. A separate process also exits at the real
consumer commit boundary in TestReliabilityReplay.

The external provider is a local fixture. A test observer retains the
original response while the retrying caller has only its prior command.
The provider reopens its durable directory. This does not exercise a
production settlement network. Human decisions use scripted identities.

Both database cells use the [planned recovery procedure](recovery-0.22.0.md).
The witness is a separate database in one PostgreSQL cluster. Each cell
restores two copies of the same dump. The exercise excludes cluster-wide
rollback, physical host failure, network partitions, cross-site disaster
recovery, multi-replica rate enforcement and independent human acceptance.
