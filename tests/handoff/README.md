# Cross-host workflow handoff (Store)

Run from a trusted checkout on two distinct Apple Silicon Macs connected
by Tailscale. A runs Go, OpenSSH and Python 3. B needs Python 3.11+, OpenSSL
3 and the OrbStack Docker context with the PostgreSQL 16 image pinned in
fixture.py already cached. Use a verified SSH known_hosts file for B and
an identity authorized for commands. No SSH forwarding is needed. Permit
A to reach the temporary PostgreSQL TLS endpoint on B's tailnet address.
The script copies a test executable and bootstrap SQL to B. Use only a
disposable test environment. It does not target an existing database.

```sh
GOWORK=off GOPROXY=off GOTOOLCHAIN=local python3 -Bu tests/handoff/run.py \
  --host "$TEST_SSH_TARGET" --identity "$TEST_IDENTITY_FILE" --hosts "$TEST_KNOWN_HOSTS"
```

The driver is built once. Its hash is compared over SSH before the first
phase. The remote helper publishes PostgreSQL on loopback and accepts only
the SSH client's tailnet IP at the temporary listener. Both drivers use
verify-full TLS with a fresh certificate, a fresh SCRAM login without
superuser or RLS bypass, and the same acme/lab scope. Only fixture setup
and independent observations use the container-local administrator. The
helper removes its temporary directory and container on normal exit or
stdin EOF. After an abrupt host loss, check for residual temporary files
and the specific container before repeating.

1. A adopts maintenance 1.0.0, publishes a call followed by an inspection
   decision, starts a parent and stages 1.1.0. The child has a live lease.
2. B activates 1.1.0. A must get reader conflicts for Start, Tick, Expire,
   Apply and CheckPack. Repeat with the child complete and its timer ready.
3. B delivers the result twice with one key. Changing its payload must
   produce KEY_REUSED and a quarantine record. Reusing the attempt with a
   fresh key must return STALE_LEASE. The child succeeds once.
4. B launches two Tick calls, then a fresh process replays the result
   and scans again. Expect one parent timer event, two completed runs, no
   incident and no extra history. Scheduling overlap is not guaranteed.
5. B stages a rollback. A activates 1.0.0. B must now be fenced.
   The parent ID, release ID and compiled digest must match throughout.

The shell exit code and final cleanup line are required. A driver process
is restarted for every phase. This covers database-backed transitions,
including an in-flight handoff under a real lease. Session provisioning
and worker result delivery are synthetic. No cmd/server, actual worker,
JetStream delivery, OIDC, external effects or database failover are exercised.

## Real JetStream and lease expiry

Add `--broker` to run a separate test on a fresh database. Cache the
nats:2.11-alpine digest pinned in fixture.py on B. The same IP restriction
applies to the NATS TLS listener. Budget at least two minutes. This mode
also starts independent Go SDK worker processes. Their stdin carries only
the local HTTP endpoint and session, broker endpoint and scoped echo login.
The fixture uses the same logical worker principal on both Macs. Use
dedicated test hosts. The processes run under the test operator's account
and are not an OS security boundary.

1. A exits with 73 after WORK PubAck and before marking the outbox.
   Its replacement matches WORK sequence 1 against the still-owned,
   unmarked SQL outbox row before it retries the same dispatch after the publisher lease.
   The first echo worker claims via HTTP and publishes a real result.
   The scheduler exits with 74 before taking that result.
2. B activates the staged reader and waits for the actual 60-second
   database lease to expire. The driver never edits deadlines. B requeues
   the same task under a new dispatch. On A a fenced reader cannot fetch
   RESULTS. A worker observes two readiness denials and leaves WORK pending.
   Then route one readiness check to the compatible reader on A and the
   claim to the retired one. Require 503 with Retry-After, no new attempt,
   and a pending ACK. B must receive the same WORK sequence 2 as the third
   delivery within the 25-second driver timeout, well before the ordinary
   90-second ACK deadline. This forces a routing change at the HTTP boundary.
3. B claims epoch 2 through the SDK. Its result is on the stream but not
   yet applied. Renewing epoch 1 must fail and its original result must
   receive a stale inbox disposition while epoch 2 is RUNNING.
4. B processes stream sequence 2 and exits with 75 at DoubleAck after the
   durable commit. Only the test RESULTS AckWait is shortened to 3 seconds.
   A restarts with the compatible reader, receives sequence 2 delivery 2
   and acknowledges it. Require a settled ACK floor, no pending messages,
   one winning output at epoch 2, one successful task and unchanged history.
5. B resumes the parent, stages a rollback and A switches back. Require
   one fired timer, two completed runs and no incidents.

This scenario uses production Store, broker, worker SDK and HTTP lease
handlers in a test harness. It simulates scheduler process loss, not power
loss. Neither PostgreSQL nor NATS is failed over. No external writes, real
OIDC credentials or payment providers are involved. An entire stale fleet
or sustained infrastructure outage can still exhaust the configured
delivery budget. Monitor the advisory and reconcile under the recovery
procedure in chapter 25. Never replay an ambiguous external effect.

## Concurrent schedulers with database and broker failover

Use the same two-host prerequisites as --broker, including the two cached
image digests. This is a separate run with a fresh environment.

```sh
GOWORK=off GOPROXY=off GOTOOLCHAIN=local python3 -Bu tests/handoff/run.py \
  --ha --host "$TEST_SSH_TARGET" --identity "$TEST_IDENTITY_FILE" --hosts "$TEST_KNOWN_HOSTS"
```

A runs one scheduler and a separate echo SDK process. B runs another
scheduler, a PostgreSQL primary and physical standby, and three clustered
NATS servers. A reaches only B's temporary TLS listeners. B uses a fresh
Docker network and per-run credentials. All five data processes are
containers on B with temporary storage. Only these containers are targeted
by the failure injector. The controller owns the container IDs and confirms
the old primary has stopped before promoting its only eligible standby.

1. Require synchronous streaming replication with remote_apply, full
   RESULTS and consumer replication, and refusal to downgrade R3 to R1.
   A publishes under maintenance 1.0.0. A real SDK worker claims epoch 1
   and publishes a pending result. An intentionally read-only scheduler
   must fail both readiness and pre-pull admission on the standby and
   in a read-only session on the primary.
2. B activates 1.1.0. Check unchanged run, release, graph, child, task,
   dispatch and attempt. Capture a WAL flush position and require replay
   on the standby both before and after killing the primary. Promote and
   require writable state. Kill the measured RESULTS leader. Wait for a
   different leader, a current follower and a consumer quorum. Report
   elapsed time from the WAL check through this combined recovery check,
   including a Store renewal of the original worker lease under 1.1.0.
   Retry the renewal with the same key and require the same deadline.
   The result must still commit before the original deadline.
3. A test-only SQL row lock holds the child. B reserves the incoming
   result and blocks on this row. A must receive delivery 2 of the same
   stream sequence after the four-second test ACK deadline. Require
   pg_blocking_pids to prove A waits on B's inbox insert while B waits
   on the test lock. Only then release the lock. Both deliveries must
   complete the ACK path. The worker lease keeps its normal 60 seconds.
4. Require ACK floor 1, no pending results, one successful receipt for the
   original attempt, one output at epoch 1, one task success, one timer,
   two completed runs and zero incidents. Check 6, 8 and 12 history rows.

Normal B connections select a writable endpoint from the same pair of
addresses before and after promotion. The harness redirects A's listeners
and chooses a surviving NATS endpoint. Drivers start afresh at phase
boundaries. This measures database promotion and a real JetStream election
during a workflow, without testing long-lived client reconnection, losing
B, a network partition, or production orchestration. The disposable
controller must never promote an external database. After abnormal
termination inspect containers labelled tessora.drill, the matching
tessora-ha-* network and owned test directories before retrying.

## Split data hosts and persistent clients

From the same trusted checkout, use the --ha prerequisites above. A also
needs the PostgreSQL image cached in its OrbStack context, OpenSSL 3 or
later and a native nats-server on PATH. The run records its version.
B uses the pinned NATS image in ha_fixture.py. Both systems require
temporary disk space and synchronized clocks. Allow TLS connections from
A to the three random tailnet ports on B for replication, NATS clients
and cluster routes. The peers exchange public certificates and fresh
fixture credentials over strict SSH. Do not capture the private pipe.

```sh
python3 -B tests/handoff/test_hosts.py
GOWORK=off GOPROXY=off GOTOOLCHAIN=local python3 -Bu tests/handoff/hosts.py \
  --host "$TEST_SSH_TARGET" --identity "$TEST_IDENTITY_FILE" --hosts "$TEST_KNOWN_HOSTS"
```

A runs js1 and js2 on loopback, a PostgreSQL physical standby, the
controller, a scheduler and a separate SDK worker. B runs js3 and the
original primary. The application uses a single pgx pool with two
verify-full targets and a read-write requirement. Scheduler and worker
start on js3 with fixed NATS seed lists. No endpoint edits are allowed
after startup. The worker receives only its API session and broker login.
A disposable HOSTCHECK stream tests R3 placement and publish behaviour.

1. Require synchronous remote_apply. Place the empty RESULTS stream
   leader on B by requesting stepdown when necessary. Verify that the
   first result is replicated, the original child is leased and the
   parent is waiting. Keep the scheduler, worker and result consumer alive.
2. B records a flush LSN, waits for synchronous replay, kills its two
   containers, checks their state, closes listeners and reports the run
   nonce, container IDs, database system ID and LSN. Require the matching
   receipt, cleanup and successful SSH exit. A must see a read-only
   connection rejection in the same pool. Unreachability or timeout alone
   cannot pass. Confirm replay and the 20-field snapshot before promotion.
3. Promote only the temporary A standby. The unchanged scheduler and worker
   must reconnect and RESULTS must elect a different leader. Complete the
   first task and a second workflow with two outputs, two timer events, no
   incident, 24 history rows, ACK floor 2 and no pending results. The timer
   measures the fence request through both completions and the positive
   canary publish. It includes witness checks, cleanup and polling.
4. Stop js2 as well. While connected to js1 alone, require failed readiness
   and no acknowledgement for a bounded canary publish. Do not infer that
   an unacknowledged operation can safely be repeated.

This runs application components in a test driver. Only RESULTS leadership
is forced to change. It exercises controlled service loss on B, with B
still able to issue a stop receipt. An unresponsive host cannot issue
that receipt. A partition, arbitrary host loss and host power fencing need
independent infrastructure. Two voters on A mean losing A loses quorum.
After promotion PostgreSQL is running without a synchronous replica.
Restore redundancy before another switchover. A prior primary must remain
fenced until rebuilt. Never operate this controller on deployed data.
After a forced kill, inspect only this run's tessora.drill containers,
tessora-ha-* networks, locally launched NATS processes and tessora-split-*
and tessora-code-* directories. Do not prune shared Docker resources.

## Fenced partition and automatic standby rebuild

Run from the repository root with the preceding SSH and PostgreSQL
prerequisites. This controller is for disposable fixtures only. Both
Macs need the two images pinned by digest in fixture.py and ha_fixture.py
in OrbStack. The runner never pulls images. No native NATS daemon is
needed with --partition. Use Python 3.11+ and OpenSSL 3. Keep clocks
synchronized. Allow direct tailnet connections on temporary TCP ports
A to B, B to A (rebuild), A to js2 and js2 to B. Keep the management
SSH sessions available. The peers restrict each TLS relay to its
designated source. Keep script stdin and peer stdout private.

```sh
python3 -B tests/handoff/test_partition.py
GOWORK=off GOPROXY=off GOTOOLCHAIN=local python3 -Bu tests/handoff/hosts.py \
  --partition --host "$TEST_SSH_TARGET" \
  --identity "$TEST_IDENTITY_FILE" --hosts "$TEST_KNOWN_HOSTS"
```

The default places js1 and js2 on A and js3 on B. Each runs in its own
Linux container, network and tmpfs. To place js2 on an independent
Linux machine C, append `--voter-host "$TEST_VOTER_TARGET"`. Provision C
with Python 3.11+, OpenSSL 3, Docker's default local context with the
same pinned NATS image cached, a temporary directory accessible to
Docker, and a distinct tailnet IPv4 address. Pin C in the same dedicated
known-hosts file and authorize the same identity before running. C gets
the ephemeral broker credentials, public certificates and a route, no
database credentials. A failed C setup aborts, with no local fallback.
Different addresses alone cannot prove independent power or placement.

1. Admit a workflow with RESULTS led by js3. Capture the primary flush
   position, require synchronous replay through it and compare the
   workflow snapshot before promotion. Drop B-to-A PostgreSQL bytes in
   the relay while A still sends replication heartbeats. Require three
   test commits waiting in SyncRep, advancing sender position and lagging
   replay. Require two increasing reply times on the same WAL sender. The
   insert probes use a local administrative login with SET ROLE runner.
   The workflow connections authenticate directly as runner. Then close all ordinary B data relays. The minority client must
   still get a PONG but no successful publish. Require a majority write.
2. Open a separate management SSH session. Match the run nonce, container
   ID, network label, tmpfs, restart policy and blocked writers. Kill
   and remove only that primary. Require exit 137, no PID, no container
   and a positive read-only rejection at A. Missing evidence stops the
   run. A timeout alone can never trigger promotion.
3. Require the replay point to be at least the baseline and below the
   divergent flush. Check the new timeline's parent and exact fork.
   Keep remote_apply and a named synchronous standby required. The
   controller automatically starts a fresh base backup to B, checks
   system ID, timeline, streaming and sync state, and exposes B on its
   old port. Require a read-write connection to B alone to be rejected.
4. Finish the in-flight and new workflows with the original clients.
   Pause B replay. Require another commit to wait until resume, then
   compare snapshots and history/output hashes. Check canary count,
   both durable ACK floors and current membership on all three voters.

This tests data-plane faults with working management. The controller
drives the fault and recovery sequence, with no unattended production
failure detector. It never powers down a host or alters a firewall.
It discards an isolated test database and seeds an empty one. No old
disk is reused. No unknown external write is retried. If interrupted,
inspect only this run's labelled containers and networks on each host
and its temporary split, code and tessora-voter-* directories. Never
restart the old primary to repair a failed rebuild.

## Three Linux guests on two Macs (R03)

Run only on the two authorized Apple Silicon test hosts. The driver and
controller run on the first Mac. OrbStack there runs A. A second Mac
runs B and C. Each outer container runs one QEMU ARM64 machine with its
own kernel, boot ID, 1 GiB RAM and a temporary ext4 broker disk. Budget
at least 1.6 GiB per container plus room for the build. No privileged
container, host reboot, host firewall change or production data is
required. Use the SSH, private tailnet, Python 3.11+, OpenSSL 3 and Go
prerequisites above. Both Macs need their local orbstack context and
must be able to reach each other's temporary TLS relay ports and their
own tailnet addresses. Do not forward SSH agents.

Build once at the repository root. The build needs the pinned base
images and Alpine package repository. Packages are installed at build
time, so transfer the **same image**. The test resolves the local tag
once and runs that immutable image ID on both sides without pulling.
Use fresh test hosts or check that the fixture tag is available first.

```sh
set -eo pipefail
image=tessora-r03-vm:w39
docker --context orbstack build -t "$image" -f tests/handoff/guests/Containerfile tests/handoff/guests
docker --context orbstack image save "$image" | gzip -1 |
  ssh -4 -T -F /dev/null -i "$TEST_IDENTITY_FILE" -o IdentitiesOnly=yes \
    -o ForwardAgent=no -o BatchMode=yes -o StrictHostKeyChecking=yes \
    -o GlobalKnownHostsFile=/dev/null -o "UserKnownHostsFile=\"$TEST_KNOWN_HOSTS\"" \
    -- "$TEST_SSH_TARGET" 'export PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin; docker --context orbstack image load -q'
python3 -B tests/handoff/test_matrix.py
GOWORK=off GOPROXY=off GOTOOLCHAIN=local python3 -Bu tests/handoff/matrix.py \
  --host "$TEST_SSH_TARGET" --identity "$TEST_IDENTITY_FILE" --hosts "$TEST_KNOWN_HOSTS"
```

Each case starts a fresh cluster. A single `--case` is diagnostic.
Only the full command checks coverage across all five cases.

| Case | Initial writer / synchronous peer | Guest stopped | Writer / synchronous peer after recovery |
|---|---|---|---|
| A | A / B | A | B / C |
| B | B / C | B | C / A |
| C | C / A | C | A / B |
| standby | A / B | B | A / C |
| reserve | A / B | C | A / B |

The controller assigns js3 and moves the empty RESULTS stream's
leadership to the guest to be stopped. It records WORK and durable
placements. Metadata observations come from each server's last matching
log line. They may be stale or absent and are diagnostic only.

1. Record three boot IDs and match each to its supervisor, nonce,
   container and QEMU PID. Confirm the writer and standby roles,
   synchronous replay through the flush position, a waiting workflow,
   and the first worker result in JetStream before it is applied.
2. Kill the selected QEMU process only. Its supervisor must observe
   exit 137 and that the process is gone before any promotion. Require
   a majority write. On primary loss require a positive read-only
   refusal through the original pool, no live WAL receiver, and replay
   through the baseline before promotion. Check the timeline fork.
   On other losses require the original writer.
3. On database node loss the controller enables a fresh base backup on
   the surviving reserve. Require the expected system ID, timeline,
   streaming, named synchronous peer and remote_apply. On reserve loss
   the original pair stays in place.
4. Before the failed guest returns, finish both the existing workflow
   and a new one. Check client reconnection, first deliveries, ACKs,
   history and outputs on both databases. Pause replay and require a
   real commit to block in SyncRep until resume. Boot the failed slot
   with a new kernel and its retained broker disk, running NATS only.
   Require the two surviving boot identities to be unchanged, three
   current replicas, three canaries and both durable ACK floors at two.

Durations start just before requesting the guest kill. The first sample
ends after synchronous checks. The second includes workflow and replica
checks, before the pause probe and broker rejoin. These are elapsed
observations on emulated ARM guests, not production recovery objectives.

The guest supervisor, management links and controller must survive.
Loss of the second physical Mac would take two voters down together.
This exercises controlled guest failure and scripted recovery. It does
not cover physical power fencing, production failure detection, network
partitions, recovery from a stale PostgreSQL disk, or the deployed
server. The old database lives in guest RAM. Rejoining as a broker
does not restore a spare database. Normal exit and stdin EOF remove
the run containers. After an interrupted supervisor check both hosts
for containers with label tessora.vm and private temporary directories
with prefix tessora-vm- or tessora-matrix-. Identify the exact run
before removing anything. Keep the guest image for repeat runs.
