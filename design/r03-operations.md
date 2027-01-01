# R03 staging and recovery

## Reproduce locally

Run from the repository root. Use Docker with free space for the build cache, database and WAL, Go 1.24-compatible tooling, nats-server, openssl, Chrome, kubectl with Kustomize and the Python requirements in tests. Use the disposable projects sequentially. Keep unrelated builds off the measurement host.

```sh
go vet ./...
go test -race ./...
python tests/verify.py
python tests/kubernetes.py
TESSORA_TEST_CHROME='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' tests/integration.sh -v
TESSORA_T34=1 tests/m1.sh
tests/load.sh smoke
tests/load.sh full
```

The integration script starts a fresh PostgreSQL 16 cluster, applies the baseline and migrations and uses a separate scheduler login without RLS bypass. It starts SeaweedFS and uses private JetStream processes. The Chrome path is host-specific. To isolate upgrade, recovery and scheduling, run `tests/integration.sh -v -run '^Test(Upgrade|T36|T37|T38)$'`. The process-only tests run inside their parent tests. The separate load harness is opt-in and runs without race instrumentation.

### Measurement contract

T35 uses one hundred closed-loop execution slots. Each synthetic child workflow has one pure echo task. Two Go SDK workers pull from JetStream, claim via loopback HTTP and publish results. One result consumer commits to PostgreSQL. A replacement starts after the previous execution in that slot completes. Two dispatchers have separate database pools, JetStream connections and ring state. They offer staggered turns every 25 ms each, independently of replacement starts, with up to six catch-up turns per publisher. Each checks outstanding messages and the work stream refuses additional messages at 32 per subject. There are no deliberate quota waits. Setup and drain are outside the timed throughput window.

The 30 minute check requires at least 50 completions/s over the window, p95 below 2000 ms, no failed runs, no duplicate accepted task IDs and an empty outbox after drain. Inspect all one-minute samples as well as the aggregate. The latency distribution uses **all** prefilled and replacement tasks including drain, from SQL due time through the SQL transaction marking the broker acknowledgement. Both timestamps use the PostgreSQL clock. First completion includes dispatch and network work with processes already bootstrapped. Cold pod launch and model load are separate cluster measurements. Task acceptance uses unique TASK_SUCCEEDED events. Financial duplicate checks belong to T36. Archive the JSON report and hardware metadata with the exact build. Smoke uses the same checks over 20 seconds.

The first measured implementation at `5dbfed7` used a 16 ms ticker shared with synchronous starts. Its recorded results are retained separately. The second run used a single staging dispatcher at 12 ms. The paired run uses the same dispatch implementation and omits the unused SeaweedFS container for the pure-task test. It reports the actual test executable digest, PostgreSQL durability settings, a sample event, minute counts, error and duplicate counters, latency quantiles and residual work. Keep fsync and synchronous_commit enabled. The disposable cluster sets max_wal_size to 192 MB and compresses full page images to limit local storage pressure. The limit is a checkpoint target. Reserve additional headroom.

### The rate since the worker Runtime

Recorded 2027-01-01 for work item 24. Since phase 2 the two workers claim through the Controller over NATS ([runtime-contract.md](runtime-contract.md)), not over loopback HTTP. The 30 minute run gave 78.9 tasks/s at the end of phase 0 and 80.0 at the end of phase 1, with every minute at about 4800, which is what the two dispatchers offer. At the end of phase 2 it gave 70.1, falling from 4702 in the second minute to 3168 in the last. On the phase 3 branch, in a container with 4 CPUs, it gave 75.8: 4014 in the first minute and then 4259 to 4800.

The cause is the test's two workers, which have one slot each. A task counts against a session's slots until the kernel has taken its result. A one-slot worker that finishes a task asks for the next one at once, is refused as full, waits 2 ms and asks again. Each refusal is a transaction at the Controller. In four 20 second runs the Controller refused 0.4 to 1.1 claims for every claim it granted. Each worker therefore takes one task per claim commit plus result commit, about 25 ms on this machine, and the two together reach 75 to 78 tasks/s. Before phase 2 the same two workers had room to spare and the rate was the offered rate.

The check: with two slots for each worker, set through the pool limits of work item 12 in a change that was not kept, the 30 minute run gave 79.6 tasks/s, 4418 in the first minute and 4711 to 4821 in every later one, and the Controller refused 1025 claims while it granted 143,418. The 20 second run gave 78.8 with two slots and 78.9 with four one-slot workers.

With no room to spare, the rate follows the database, in two ways.

- The first minute. A new database has no planner statistics until its first automatic ANALYZE, about a minute in. PostgreSQL then assumes many tenants and namespaces, and for several statements it picks an index that it reads for the whole namespace. In the first minute an index scan read 1376 rows of `runtime_hold` on average, 385 of `tasks` by `tasks_due` and 460 of `outbox`. After the first ANALYZE it read under 12. The statements are the dispatcher's selection, the slot count of a claim, and the reads and updates of one task by its id. The append check of work item 19 was one of them and read every event of the namespace. It now asks for the run's last event in order, which reads a few pages with or without statistics. The others are as they were.
- The later minutes. The write-ahead log grew from 1.7 MB/s in the first minutes to 9.1 MB/s in the last at the same task rate, and the forced checkpoints went from one every 75 s to one every 12 s, 111 in the run. The ids are random, so most changes touch a page for the first time since the last checkpoint and are logged as a full page, and the 192 MB limit above brings the next checkpoint sooner as the tables grow. This was observed beside the run. No run of its own isolated it.

The test is unchanged. It still measures two one-slot workers, and the objective of 50 tasks/s holds for them. The 20 second run now fails under 40 tasks/s, half of what is offered. Runs on hosted runners and in containers gave 43 to 80. The runs for PR 46 and PR 49, while phase 2 was built, gave 26 and would have failed.

## Staging deployment

The [Kustomize resources](../deploy/kubernetes/kustomization.yaml) target a dedicated **acme/staging** synthetic M1 cell. There is no external ERP, supplier, model endpoint, development session or human issuer in this cell. The Compose lab stays on loopback. Provision managed data services outside this bundle. A render does not provision any dependencies.

1. Create a restricted `tessora` namespace with NetworkPolicy enforcement, two schedulable zones, KEDA, kube-state-metrics and an issuer for short-lived workload certificates. Verify DNS and the pod selectors in [network.yaml](../deploy/kubernetes/network.yaml). Do not share this namespace with untrusted workloads. Default-deny egress excludes object and provider networks because the canary only executes pure text tasks. Require separately approved bindings, durable versioned object storage and explicit egress before enabling document or provider workloads.
2. Provision replicated PostgreSQL 16 at `postgres.data.svc:5432`, database `tessora`. Test failover and point-in-time restore. Map verified client certificates to the service logins. Only migration owns schema objects. Grant api, scheduler and dispatcher membership in tessora_runtime with NOSUPERUSER NOBYPASSRLS. Workers and canary have no database login. Budget eight connections per control pod, 48 steady and up to 72 with one surge per role, plus migration and maintenance headroom.
3. Start from R02 through migration 009. On a clean cluster apply design/kernel.sql followed by 002 through 009 as owner. The migration Job serializes 010 and 011 with an advisory lock and rechecks committed DDL on restart. They add trace context, immutable namespace recovery fences and retirement records under forced RLS. Existing history and outbox entries default to empty trace metadata. Preserve all older columns and readers. Wait for migration success and verify privileges before admitting traffic.
4. Configure three persistent JetStream replicas in separate failure domains at `nats.data.svc:4222` with TLS and client certificate mapping. Use an isolated account for the cell. Provision WORK and RESULTS using the subjects, retention, ack deadlines, max deliveries and durable names in [Broker.Setup](../internal/transport/broker.go), with file storage and **three** replicas. Require WORK discard-new per subject and a limit of 32. Never run the lab stream provisioner against this account. Allow stream and result consumer info for control readiness. Only scheduler may consume and ack results. Only dispatcher may publish work. Each worker may pull, ack and inspect its own durable, publish its own result subject and receive private replies. Give no worker stream administration rights.
5. Bind each service account to a separate secret named after the account with suffix `-identity`. Supply ca.crt, tls.crt and tls.key via workload exchange. The leaf must contain exactly one URI SAN of the form `spiffe://tessora.internal/acme/staging/<account>` and last at most 24 hours. Require TLS 1.3. Provide appropriate server DNS SANs including api.tessora.svc and per-pod metrics names. Roll pods before expiration to reload keys and roots. Rotate via overlapping trust bundles. Verify old certificates fail after retirement. Keep keys, bearer sessions and provider credentials out of manifests, images and logs.
6. Scrape port 9443 over mTLS with the metrics identity. Label scrape targets by namespace. Configure the separate scale-identity for KEDA. Each pool stays warm at one replica and scales to at most two using queued tasks, including eligible SQL work before publication. The metric counts each queued task once. Aggregate replicas with max. Each worker reserves one slot and drains for up to 45 seconds on termination. The pod grace period is 60 seconds. Readiness uses private exec probes for broker state, schema and worker API connectivity. Liveness checks the local listener. Downstream service failures should remove readiness without killing an otherwise responsive pod.
7. Use a bounded OTLP collector and configure the external telemetry clients in [collector.yaml](../deploy/observability/collector.yaml). Forward redacted structured control logs through a cluster log agent to the collector and Loki. Export traces to Tempo. Load [alerts.yaml](../deploy/observability/alerts.yaml) into Prometheus. Page separately from durable incidents for unknown payments, data loss and verified tenant violations. Check redelivery growth on the broker exporter. Inspect history by execution ID if traces drop. The local collector prints only basic counts. Span loss accounting includes exporter failures and queue overflow at the process boundary. It cannot detect a collector dropping data after a successful response.

### Build and promote

Build control and worker images once per revision. Verify image provenance and signatures with the deployment admission policy. Keep the release under immutable registry digests. The unbound Kustomize base uses registry.invalid intentionally. Supply the two digest references from the approved build to render an installable file.

```sh
docker build --target control -t tessora-control:staging .
docker build --target worker -t tessora-worker:staging .
python tests/kubernetes.py "$CONTROL_IMAGE" "$WORKER_IMAGE" > release.yaml
```

The renderer checks the deployment structure and reference format. It does not sign or push images. In an authorized staging environment validate against the cluster API, then apply network policies, accounts and the migration Job before the deployments. Wait for all control and worker probes. Unsuspend the canary Job only after rollout. Its certificate authorizes a synthetic fork through the same API as the workers. Require two distinct worker IDs, two successful outputs, one join and one completion. Compare denial rate, queue age, receipts and redeliveries with the prior revision. Retain release digests, evidence and reviewer approval before promotion.

A release-admin service can call Store.Retire with a scoped principal, release ID and command key. New starts conflict. Existing runs load the original graph and check its digest, including pinned child dependencies. Keep old decoders and packages installed. Roll back by routing fresh starts to an active known-good release. Never delete retirement or recovery records to resume traffic. For an incompatible migration require a separately reviewed dry run mapping tokens, scopes, timers, grants and locks, with an audit record and recovery point.

## Recovery procedure

1. Block egress to every write provider and isolate the old writer at the infrastructure boundary, including any older binaries. Record the last confirmed transaction, backup point and restore epoch. Call Store.Fence for **each** affected scope as the recovery service. It serializes against admitted transactions and revokes sessions, grants and active attempts. Keep both regions isolated until containment is verified.
2. Restore into a new isolated database. Restore matching artifact versions, keys, manifests, policy dependencies and old decoders. Call Store.Fence again in the restored scope before starting any service. Apply Store.Quarantine. It treats even PREPARED sends as uncertain and opens an incident. Check Store.VerifyArtifacts, verify package locks and rotate all external worker credentials. Fail closed on a mismatch.
3. Enable only authenticated reads and independent resolution. Fresh authorized reviewers can resolve an unknown operation through the purchase command. The fixture looks up the exact provider key and intent. A missing receipt keeps the incident open. Restored grants, claims, automatic submission and reissue stay blocked. Store.VerifyLedger requires a dedicated offline fixture directory for this scope. It compares both directions, including records created after backup without a local intent. Investigate extra records separately. Never insert synthetic evidence or infer non-execution.
4. Keep financial writes paused. The fence is one-way in this release. Reopening requires a separately reviewed recovery cutover, a verified safe dispatch inventory, deduplicated supplier events and synthetic fork, approval and receipt checks. Schedule quarterly exercises and retain the measured backup age and authenticated read time. T36 uses a logical backup, retained object store and independent fixture ledger. Multi-region failover, reconstruction of lost object storage and production cutover require additional evidence.

## Disposable single-node Kubernetes drill

Use an idle local OrbStack cluster with its default dynamic storage class and enough free disk for two builds, the database and broker images and five 512 MiB claims. Require a Ready node with DiskPressure=False. Use Docker and kubectl contexts named orbstack. Reserve the entire data and tessora namespaces for the drill. The runner creates them exclusively, checks their UIDs before cleanup and deletes them with their contents on exit. After an interrupted run inspect namespace UIDs, remaining pods and PVs before any manual cleanup. Never point this at shared or production infrastructure.

Install the NATS CLI (tested with 0.3.1), OpenSSL with x509 -copy_extensions, kubectl, Docker and the Python test requirements. Run from the root with cached dependencies. Image pulls and builds require registry access on a cold machine.

```sh
kubectl --context orbstack get nodes
kubectl --context orbstack wait --for=condition=DiskPressure=False node/orbstack --timeout=60s
docker --context orbstack pull postgres:16-alpine
docker --context orbstack pull nats:2.11-alpine
docker --context orbstack build --target control -t tessora-staging-control:drill .
docker --context orbstack build --target worker -t tessora-staging-worker:drill .
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/drill.py
kubectl --context orbstack get ns,pv
```

Save the printed image IDs, execution and history IDs, and timings. The runner uses temporary one-day client certificates and loopback-only admin port forwarding. It seeds the R02 schema, starts physical WAL streaming, configures file-backed R3 streams and durable consumers, then runs the R03 migration and workloads. It renders the existing Kustomize base with local images, omitting zone spread and KEDA for this one node. This does not test zone failure, network policy enforcement, scaling, external telemetry or production identities.

1. Complete a synthetic fork and check the exact output and history.
2. Pause both worker pools. Wait for two published dispatches and delete the WORK leader pod. Require a different leader with both messages and two current followers. Replace one scheduler and resume the workers.
3. Pause both dispatchers. Wait for two unpublished rows and standby replay through the captured flush LSN. Scale the primary to zero and verify its pod is gone before promoting the standby and switching the Service. Resume dispatchers. This is a controlled switchover on a healthy node. Pod deletion cannot establish fencing on a partitioned host.
4. Run a final fork. Require four distinct completions with two distinct successful tasks and one join each, eight output rows and zero unpublished outbox rows. Any failed canary stops the drill. Investigate history before starting a new run. Only transient staging reads retry. No failed mutation is replayed by the harness.

### Isolated replica tests

Use the same Python environment and CLI, a local nats-server and Docker with PostgreSQL 16 Alpine. No Kubernetes API or application deployment is involved.

```sh
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/replicas.py
```

The first test kills the elected WORK leader among three loopback TLS servers. It checks a synthetic marker through a durable pull consumer, acknowledges it, restarts the killed process and waits for two current followers and an empty stream. Election time includes polling. The second test uses two separate database directories in containers sharing an isolated loopback network. It waits for a synthetic outbox row to replay, stops the primary, promotes the standby and verifies the same unpublished row can be claimed. The elapsed time includes stopping the primary and checking the write. Neither duration measures application recovery or a service-level objective.

## Three-node zone simulation

Use the same staging image builds and CLI prerequisites as the single-node drill. Use a dedicated local OrbStack Docker environment with room for three privileged K3s containers, their temporary containerd stores and the application pods. The K3s image is pinned by digest in tests/staging/zones.py. Registry access is needed for K3s and its system images. The runner generates a random network and node names, a fresh cluster token and a temporary kubeconfig pointing at a loopback port. It does not join an existing cluster. On exit it removes its three Docker containers, their anonymous volumes and their network. After abrupt interruption, inspect the printed cluster prefix and container IDs before cleaning up only that run.

```sh
docker context show
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/zones.py
```

The runner preserves the deployment topology spread constraints. Additional affinity fixes the failure scenario. Zone A holds the database primary, an API replica, a scheduler and a broker. Zone B holds the standby, the other API and scheduler, a dispatcher and a broker. Zone C hosts the control plane, DNS, provisioning, jobs, the second dispatcher and the third broker. Worker pools use B and C. PVCs are local to their nodes. KEDA is omitted.

First test leader replacement with published work and replace a scheduler. Then pause dispatchers, verify standby replay of two unpublished commands and kill the entire zone A agent container. Require Docker to report an exited process with PID zero before removing the Node object and promoting the standby. The runner models an operator removing the failed node and changing database routing. It measures that interval separately from application and endpoint recovery. After both subsequent workflows finish, require ready API and database endpoints on B, broker endpoints on B and C, a surviving leader and current follower for both streams and zero pending WORK messages.

This exercises a real node process failure with Kubernetes routing on one physical host. Do not use node deletion as proof of fencing on a partitioned cluster. Independent availability-zone qualification still requires three separately placed brokers, independent storage and networking, a verified infrastructure fence, a replicated cluster control plane and a drill restoring redundancy after loss. Keep external writes disabled throughout.

## Two physical hosts with separate Kubernetes clusters

Run tests/staging/hosts.py from the Mac with the same four local images, tools and exclusive local namespaces as the single-node drill. The SSH alias friday must resolve to the authorized second host. It needs noninteractive SSH with loopback forwarding to its own pod addresses, kubectl context default with node friday, dynamic PVC provisioning and permission to create and remove one disposable namespace. Require Ready and DiskPressure=False on both hosts. The remote node pulls PostgreSQL and NATS for its architecture. OrbStack pods must resolve host.docker.internal to the Mac's loopback gateway.

```sh
ssh -o BatchMode=yes friday kubectl get nodes
kubectl --context orbstack get nodes
docker --context orbstack pull alpine/socat@sha256:2443f596b9f49110a2c7de7d55cf64f5398caa1943b9552ff11469afab3137ed
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/hosts.py
```

The runner creates a unique tessora-drill namespace on friday, denies ingress and egress there and forwards two TCP ports over SSH from Mac loopback to the remote test pods. The local relay passes through mutual TLS. Only the remote PostgreSQL server and broker certificates and their public CA are provisioned remotely. Temporary application and replication credentials stay on OrbStack. The same synthetic fork is used throughout. No worker gets database credentials.

1. Complete a baseline workflow against the remote primary. Stop both worker pools and publish two commands. Require both streams to have a leader and two current followers across js-0, js-1 and west-0.
2. Stop dispatchers and issue a second concurrent workflow, leaving two more commands unpublished. Check that OrbStack is in recovery and has replayed through the captured remote flush LSN.
3. Scale only the two remote test StatefulSets to zero on a healthy node. Require their pods to disappear, verify the node remains healthy and close both tunnels. Stop on ambiguous state. Promote the local standby and switch the database Service. The measured interval ends at the Service patch.
4. Verify quorum on both surviving local brokers and two messages in WORK. Resume workers to finish the published workflow, then dispatchers to drain the unpublished workflow. Run a final fork. Require four distinct completion histories, eight outputs and zero unpublished rows.
5. Verify cleanup with the following commands. After interruption inspect the printed namespace UID and the remaining volumes before removing any owned resources. Never restart a former primary against a promoted database.

```sh
kubectl --context orbstack get namespaces,pv
ssh friday kubectl get namespaces,pv
ssh friday kubectl get node friday -o wide
```

This controlled switchover tests loss of the minority broker host and the database primary after known replay. The remote machine stays online. There is no automatic failover, arbitrary partition test, reverse cutover or independent third voter. Loss of OrbStack would remove two voters and the application tier. Rehearse a separate recovery plan before enabling any external effect.

## Abrupt guest loss and reverse failover

Use the two-host prerequisites above. This variant runs a disposable Linux VM on friday through rootless Podman and KVM. It requires /dev/kvm access, Python 3, tar, SSH port forwarding in both directions, about 1 GiB guest RAM and space for disposable ext4 images. Use an isolated staging account. The guest image build downloads the kernel, PostgreSQL, JetStream and QEMU. The running VM uses host loopback forwards, a fresh private directory, one-day test certificates and no physical disk devices. Only the VM is hard-stopped. Keep both physical machines online.

```sh
tar -C tests/staging/guest -cf - Containerfile init boot | ssh -oBatchMode=yes friday 'podman build -t localhost/tessora-drill-vm:local -'
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/power.py
ssh friday 'podman ps -a --filter name=tessora-drill'
kubectl --context orbstack get namespaces,pv
```

1. Boot the guest with PostgreSQL on a new disk and west-0 on a separate disk. Seed OrbStack's physical standby and require three current replicas for each stream. Complete the baseline fork, hold two published tasks and two more unpublished tasks, then verify WAL replay.
2. Verify PID 1 in the newly created container is QEMU. Send SIGKILL by the captured container ID. Require exit 137, no live PID and no running container before promotion. Refuse ambiguous state. Switch the PostgreSQL Service to OrbStack, verify surviving stream quorum and both pending commands, finish both interrupted runs and execute a new fork.
3. Start a replacement VM with the broker disk and a **fresh PostgreSQL disk**. Never boot the old primary data directory. Seed from OrbStack using pg_basebackup with WAL fetch and a reverse loopback SSH tunnel. A base-backup disconnect can terminate kubectl port-forward. The drill can restore the listener up to three times during startup. PostgreSQL reconnects its WAL receiver. Require streaming replication, current replicas on all three brokers and an empty WORK stream.
4. Pause dispatchers for another fork, verify two outstanding publications and quiesce schedulers and APIs. Confirm the new standby has replayed the final flush LSN and sees both rows. Stop the OrbStack writer, check pod removal and node health, then promote the guest and switch the Service. Resume applications, finish the interrupted fork and submit a fresh one. On the guest require all six histories with one completion, one join and two distinct successful tasks each, twelve outputs, zero unpublished rows and restored stream replication.
5. Capture image IDs, event IDs, LSNs and times. Each database interval ends at the Service patch. It excludes workload restart, client recovery and any later quorum checks. The test removes the two containers, disk images, credentials, tunnels and test namespaces. If interrupted, inspect container mounts and the recorded guest IDs before removing only that run's resources. The built Podman image remains available for repeat tests.

This drill exercises abrupt guest loss after confirmed replay and a controlled return. The broker majority, API and worker pools stay on OrbStack. A loss of that physical machine, an unfenced network partition and arbitrary replication lag require separate tests. No live provider, human approval or financial write is involved.

## Data-plane partition and majority guest loss

Use the abrupt guest prerequisites above, including the base guest image on friday. Run from the repository root with Go and a populated module cache on an ARM64 OrbStack node. Keep the two physical hosts online and reserve the local data and tessora namespaces for this drill. On friday the existing rootless KVM image gets one additional loopback port for an independent broker probe. The local Kubernetes cluster runs a disposable ARM Linux VM under QEMU software emulation. Both local voters use separate directories on a single guest disk backed by a temporary PVC. This deliberate concentration tests what happens when two of three voters fail together.

```sh
docker --context orbstack build -t tessora-majority:drill -f tests/staging/majority/Containerfile tests/staging/majority
ssh -oBatchMode=yes friday 'podman build --pull=never -t localhost/tessora-minority:local -' < tests/staging/majority/remote.Containerfile
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/partition.py
ssh friday 'podman ps -a --filter name=tessora-drill'
kubectl --context orbstack get namespaces,pv
```

The remote PostgreSQL primary and west-0 run together. OrbStack hosts the read-only standby and application pods outside the local broker guest. Inside that guest js-0 and js-1 communicate over loopback. Only the test SSH forwards for database and broker routing are interrupted. Both machines retain management access. The test never alters host routes, host firewalls or physical power.

Use CHECK, a dedicated file-backed stream with three replicas, for synthetic acknowledgement probes. Verify client connectivity before and after each probe. A timeout is an unknown outcome. Do not infer that a record was never stored or retry a business mutation on this basis.

1. Complete a fork and confirm a CHECK acknowledgement through west-0. Wait for the standby to replay the primary flush position. Cut both SSH forwards and verify the standby has no WAL receiver.
2. From the independent management path disable connections to the staging database on friday and terminate its sessions. Check the catalog, a refused connection, primary status and read-only recovery on OrbStack. Never promote on a lost connection. If the writer cannot be fenced, halt recovery until independent fencing is confirmed.
3. Require no acknowledgement on west-0 and a successful publish on the two-voter side. Restore the routes and wait for streaming, WAL replay of the fence and current stream replicas before reopening the original database. Verify another publish via friday and a new workflow.
4. Stop both worker pools and require two published commands on WORK. Verify the QEMU process inside the local test pod, kill only that process and require exit 137 and a NotReady pod. While the two voters are down, check that west-0 remains reachable without acknowledging a write and that both tasks remain queued.
5. Restart the guest from the same disk. Require all three voters current and both WORK messages present before restarting workers. Finish the interrupted workflow and a fresh workflow, then verify four distinct histories, eight outputs, empty WORK and no pending publications. Check that the recovered CHECK stream contains exactly the four acknowledged markers by count, with all replicas current.

This is operator-directed database fencing with a surviving management path. The PostgreSQL standby, Kubernetes control plane and application tier remain online during broker loss. Recovery depends on the original majority disk. A partition with no management access, disk destruction or loss of an entire physical site needs separate qualification.

## Automatic database fencing without guest management access

Follow the preceding two-guest build steps, including both the base and minority images on friday. Run from the repository root on the OrbStack machine. The injector and watchdog belong only in the disposable guest initramfs. Never run them directly on a host.

```sh
tar --no-xattrs -C tests/staging -cf - guest/init autofence | ssh -oBatchMode=yes friday 'podman build --pull=never -f autofence/Containerfile -t localhost/tessora-autofence:local -'
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/automatic.py
ssh friday 'podman ps -a --filter name=tessora-drill'
kubectl --context orbstack get namespaces,pv
```

1. The test primary starts with a 12-second WAL sender timeout. The standby sends status every second and uses a 10-second receiver timeout. The guest supervisor arms after seeing one authenticated streaming replica. Require an armed watchdog, a completed synthetic fork, replay through the captured LSN and a working PostgreSQL management probe before injecting loss.
2. A separate injector opens a local sleeping session and disables the guest's only external interface for 36 seconds. This cuts replication, application access, broker routes and database administration together. The physical hosts keep their network and power. No SSH administration or hypervisor intervention is needed to fence or restore the guest link. A PostgreSQL SSLRequest distinguishes guest responses from an open forwarding socket.
3. The watchdog polls the local replication view once per second. After arming, loss of the expected streaming sender or a failed health query triggers a local admission block on tessora and termination of existing sessions. Check zero sessions and a refused new connection. If local enforcement fails, PID 1 exits and the test guest is configured with no reboot. Never promote a standby on timeout or assume an unreachable primary has stopped writing.
4. Require the OrbStack standby to remain read-only with its WAL receiver disconnected. Confirm a majority CHECK acknowledgement while management remains unavailable. After reconnection, use the guest's monotonic event times to verify eviction and fencing before link restoration. The network timer cannot reopen the database.
5. Verify the primary still rejects connections. Require streaming, replay of the admission block on the standby, and three current replicas each for WORK, RESULTS and CHECK. Only then may the harness reopen the original primary. Verify replay, a probe through west-0, a fresh workflow, watchdog rearming, both histories and no unpublished rows.

This staging policy trades availability for safety on any loss of the single standby. The guest can still process local work during failure detection. It supplies no externally verifiable lease or independent power fence. It cannot protect against a paused or faulty guest kernel. Keep production promotion disabled without independent proof of exclusion and a reviewed recovery point.

## Independent fencing of a frozen primary

Build the images for the automatic fencing drill above. Keep both physical machines online. The friday account needs rootless Podman, access to its own QEMU process under /proc, and Python 3 with os.pidfd_open and signal.pidfd_send_signal. The OrbStack runner needs SSH to friday's host throughout the drill. The controller receives no database credentials.

```sh
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/frozen.py
ssh friday 'podman ps -a --filter name=tessora-drill'
kubectl --context orbstack get namespaces,pv
```

1. Require an armed guest watchdog, three current voters, a baseline fork and standby replay through the captured primary flush LSN. With workers stopped, hold two published commands. Stop dispatchers and hold two additional unpublished commands.
2. Start a separate Python process over SSH on friday before injecting the fault. It checks the exact disposable container ID and name, QEMU identity, restart count and disabled restart policy. It opens a Linux process descriptor and rechecks the binding. Require a PostgreSQL protocol response before arming.
3. Send STOP only to that guest container. Both the database and its in-guest watchdog freeze. Require the management probe to fail and the WAL receiver to disconnect. Verify that the still-live guest fails the exclusion check and the standby remains read-only.
4. The host controller requires a stopped process and repeated failed PostgreSQL probes over at least 16 seconds. It rechecks the binding and sends KILL through the pinned descriptor. Require kernel exit notification, Podman exit 137 with PID zero, no guest watchdog intervention, current surviving stream replicas and both queued messages. Check exclusion again before promoting and switching the Service. Missing or ambiguous evidence aborts the drill.
5. Resume workers and dispatchers, verify both interrupted workflows and run a fresh fork. Restore west-0 from its original broker disk and seed a new read-only guest from OrbStack onto a fresh PostgreSQL disk. Verify all three voters, empty WORK, four histories, eight outputs and zero unpublished rows on both databases.

This exercises a stopped QEMU process with a functioning independent host control path. A slow database or a failed probe alone cannot trigger the kill. The measured promotion interval includes setup of the host controller and ends at the Service patch. It excludes client recovery and reseeding. Do not use this result to infer safety under arbitrary replication lag, physical host loss or a simultaneous loss of the host control path.

## Simultaneous guest freeze and loss of host management

Use the frozen primary prerequisites above. The staging runner requires OpenSSH multiplexing. Invoke from the repository root.

```sh
uv run --offline --no-project --with-requirements tests/requirements.txt python -B -m unittest discover -s tests/staging -p test_blackout.py -v
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/blackout.py
ssh friday 'podman ps -a --filter name=tessora-drill'
kubectl --context orbstack get namespaces,pv
```

1. Use one private SSH master for database and broker forwarding, guest management probes and host fence commands. Multiplexed clients cannot reconnect directly. Provisioning and teardown use normal SSH outside the outage. Keep physical hosts, firewalls and unrelated sessions untouched.
2. Arm the independent host controller with a fresh nonce. It detaches from SSH, pins the disposable QEMU process and monitors it locally. Require known WAL replay and the same four-command inventory as the frozen primary drill. Freeze the guest and immediately close the master.
3. Require the management socket to disappear, the guest probe to fail and the WAL receiver to disconnect. Both before and after the expected fence, require a transport error querying the host, a read-only standby and unchanged Service selector. Require both surviving JetStream voters and two WORK messages. Keep the connection closed at least 23 seconds. Elapsed time never authorizes promotion.
4. The detached controller writes a per-run receipt by atomic rename after kernel exit notification. Reconnect explicitly and check the nonce, full container ID, original host PID, probe count and timing. The cut must finish before the minimum 16-second observation period. The total duration from arming through exit must be shorter than the outage. This bounds exit inside the outage using durations on each machine, without assuming synchronized clocks.
5. Independently check stopped container state, PID zero, exit 137, no intervention by the guest watchdog, intact quorum and recovery mode before promotion. Any missing proof stops the drill. Restore workloads, seed a fresh standby and compare both databases as in the frozen primary drill.

The receipt is local evidence retrieved through authenticated SSH from a trusted host. This test removes the drill's communication path while the physical host can still execute its controller. A dead host, untrusted host or permanent loss of that path requires independent exclusion evidence before promotion.

## Storage fencing without host evidence

Use the two-guest staging prerequisites and OrbStack majority image above. Build the base and minority images on friday. This variant runs **no host or guest watchdog**. PostgreSQL on friday uses an exclusive, synthetic Network Block Device (NBD) export on OrbStack for its entire data directory including WAL. The broker retains its own local disk. The standby uses a separate PVC. Allow space for a 512 MiB disposable disk plus the other drill resources. Run from the repository root.

```sh
docker --context orbstack build -t tessora-disk:drill -f tests/staging/storage/Containerfile tests/staging/storage
tar --no-xattrs -C tests/staging -cf - guest/init storage | ssh -oBatchMode=yes friday 'podman build --pull=never -f storage/remote.Containerfile -t localhost/tessora-disk:local -'
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/disk.py
docker --context orbstack ps -a --filter name=tessora-drill
ssh friday 'podman ps -a --filter name=tessora-drill'
kubectl --context orbstack get namespaces,pv
```

1. Create a new Docker volume and single-client NBD server with disabled restart, a fresh export name and a loopback port. A separate SSH reverse forward transports disk traffic only. Check the live QEMU disk argument, uncached guest block device, PostgreSQL fsync and synchronous commit. Keep all external effects disabled.
2. Complete one fork. Hold two published commands and two unpublished commands. Commit a marker in the administrative database. A local guest client begins a delayed second insert. Confirm the sleeping client and standby replay through the latest flush LSN including the first marker.
3. Freeze only the disposable QEMU process and disconnect the management, application, broker and replication paths together. Confirm host inspection fails, routing is unchanged and the standby is read-only. The disk server must still be running. A lost connection is insufficient evidence.
4. At the OrbStack storage authority verify the exact container ID, export, volume and restart policy. Terminate the export, require exit 137 with PID zero, remove its container and check that no container retains the volume or serves that export. Hash the detached disk through a read-only, network-isolated mount. Close the disk transport. Require surviving broker quorum and two queued messages, repeat the failed host check and verify the disk hash again before promotion.
5. Promote and run all recovery workflows while management remains down. Only after checking the four histories, reconnect for the stale-writer challenge. Resume the old VM with its disk detached and all application paths still closed. Require the local client to fail, guest I/O errors, an unchanged disk checksum and only the original marker on OrbStack. Retire the old guest before restoring the routes. Seed a new read-only guest on a fresh disk and check both databases and the three-voter streams.

Keep the detached disk isolated until cleanup. Never attach it to the stale guest. If interrupted, match the logged volume and container IDs to this run before cleanup. The authority in this drill is the surviving OrbStack Docker daemon. It must control every write path to the old database and remain trusted. This tests durable PostgreSQL write exclusion for a known replay point. It cannot fence cached reads, external side effects, a malicious hypervisor or loss of OrbStack itself. Production needs equivalent independently enforced storage ownership, write controls and recovery review.

## Three disposable VM domains on two physical hosts

Use the cross-host staging prerequisites, ARM64 OrbStack, friday KVM, base guest and minority image above. This drill uses three separate Linux guests, each with a PostgreSQL disk and a file-backed JetStream disk. The local guests need 1 GiB of RAM each plus QEMU overhead. They run with PostgreSQL JIT disabled to keep the boot filesystem small. Each uses a separate pair of local-path volumes. Reserve the data and tessora namespaces and use only the synthetic staging identities and pure workers.

| Guest | Physical placement | Initial PostgreSQL role | Storage |
|---|---|---|---|
| west-0 | friday | Primary | Separate temporary ext4 images for PostgreSQL and JetStream |
| js-0 | OrbStack | Streaming standby and promotion target | database-js-0 and store-js-0 |
| js-1 | OrbStack | Streaming standby | database-js-1 and store-js-1 |

```sh
docker --context orbstack build -t tessora-domain:drill -f tests/staging/domains/Containerfile tests/staging/domains
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/domains.py
ssh friday 'podman ps -a --filter name=tessora-drill'
kubectl --context orbstack get namespaces,pv
```

1. Check four distinct bound PVs, named streaming sessions for both standbys, replay through the primary flush position and all three voters current for WORK and RESULTS. PostgreSQL and NATS traffic use the staging certificates. The local brokers have a direct route to each other and separate routes to west-0.
2. Verify the QEMU process in js-0 before sending SIGKILL. Require exit 137, NotReady, a single remaining standby and quorum on the two surviving voters. Submit a fork while the guest is down and verify its completion on the surviving standby. Restart from the same disks and require both standbys and all voters current. Repeat for js-1.
3. Run the baseline fork and hold two published commands and two unpublished commands. Verify both standbys have replayed the same flush position. Hard-stop the disposable friday VM, verify exit 137 and PID zero, and require both local brokers current with the published commands intact. Promote js-0 and point the PostgreSQL Service to a dedicated TCP relay targeting only js-0. The relay keeps the original database egress policy and forwards TLS unchanged. Let js-1 follow the new timeline.
4. Finish the interrupted forks and run a new one. Reseed friday from js-0 using a fresh database disk and the original broker disk. Require two streaming standbys, replay through a common WAL position, current stream replicas, an empty WORK stream and the original four PV bindings. Check all six histories, twelve outputs and zero outstanding publications on each database.

The failure boundary is one VM at a time. The two local VMs share the OrbStack machine, storage hardware, networking and Kubernetes control plane. Losing OrbStack would remove two voters. Physical three-domain qualification requires a third independent host and independent storage and network paths.

## Sustained starts with PostgreSQL replay lag

Use the three-guest prerequisites above. Build the load client in an empty temporary context on the ARM64 OrbStack machine. Run from the repository root, with the two staging namespaces free.

```sh
(
  set -eu
  docker --context orbstack build --target control -t tessora-staging-control:drill .
  out=$(mktemp -d)
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o "$out/load" ./tests/staging/load
  printf 'FROM scratch\nCOPY load /load\nUSER 65532\n' | docker --context orbstack build -t tessora-load:drill -f - "$out"
  unlink "$out/load"
  rmdir "$out"
)
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/lag.py
```

1. Require both streaming standbys to participate in synchronous commit on west-0. Use the staging canary to release and complete the pure fork. The load Job reuses its mTLS identity and release. Submit one unique start per second for 90 seconds with a three-second client deadline. Keep workers and publishers running. Never retry uncertain requests.
2. Pause replay on js-0 while continuing WAL receipt and flush. Require at least twenty additional starts visible on js-1 while the js-0 run count stays fixed. Record a primary flush position and prove receipt and failed promotion eligibility.
3. Kill only the verified friday QEMU guest. Require exit 137, PID zero, WAL receiver disconnection, positive replay lag and a second failed eligibility check. Check both surviving JetStream voters. Resume replay and require the candidate to be in recovery, unpaused and caught up through both the sampled primary position and the final received WAL position before promotion. Switch the PostgreSQL Service to js-0.
4. Measure elapsed time from entering the fence routine through the Service patch and through observing a further acknowledgment in Job logs. These timings include polling. Require successful sustained starts after recovery. Match acknowledged IDs to business keys and separately count unconfirmed starts present and absent. Require one correct completion, one join, two distinct successful tasks and zero incidents per execution, two outputs per run in aggregate, no pending publications and an empty WORK stream.
5. Reseed west-0. Verify both standbys have replayed through a common position, compare complete history digests across all three databases and verify the original OrbStack PV bindings and three broker replicas.

This staging guard covers delayed apply with synchronous receipt on both followers before the fault. It does not establish safety for missing WAL, asynchronous replication or a second failure during recovery. The promoted database uses its original local commit settings. Keep the same physical failure limits as the three-guest drill.

If the SQL connection drops after a JetStream PubAck, the live dispatcher retries the scoped publication mark for up to 15 seconds using the original owner. Stale ownership and access denial stop the retry. A claimed task cannot be picked up by the relay again. Losing the dispatcher itself or exhausting that window can still leave a missing mark. Inspect the outbox ID against the task dispatch ID and TASK_CLAIMED history before recovery. Never infer a PubAck from task completion. Keep the drain check failed if any mark is missing. Reproduce the brief connection outage separately with `tests/integration.sh -v -run '^TestClaimDuringPubAckMarkOutage$'`.

## Interrupted WAL receipt and promotion refusal

Use the three disposable VM prerequisites above. This drill needs the domain, control and worker images. It uses the normal canary Job and requires exclusive use of the two temporary namespaces.

```sh
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/receipt.py
uv run --offline --no-project --with-requirements tests/requirements.txt python -B -m unittest discover -s tests/staging -v
```

1. Require synchronous commit to js-0, complete a baseline fork on west-0 and verify it on js-1. Clear only js-1's PostgreSQL upstream setting and reload. Require the receiver to disappear while replay catches up to the last received position. Leave both brokers and the standby server running.
2. Complete two additional canaries through the API. Verify the primary histories and outbox drain. Stop the API, schedulers and dispatchers in the test namespace. Outside the guests retain the primary system identifier, checkpoint timeline, flushed WAL position and ordered per-run history digests. Verify js-0 has replayed through this point.
3. Verify three current voters, hard-stop only the friday test guest and require exit 137 with PID zero. Require both surviving voters and an empty WORK stream. Confirm js-1 still holds only the baseline and its receive position has not advanced.
4. Try js-1 first. The harness must refuse it for missing WAL before issuing a promotion command. Check that both standbys remain in recovery and read-only and the Service selector remains on the fenced primary. Use the same guard on js-0. Require a disconnected, unpaused standby with matching lineage, WAL receipt through the required position, replay through all received WAL and matching history. Stop on any disagreement. Only switch the Service after js-0 leaves recovery.
5. Restore js-1's original replication setting and verify that it catches up to the new primary before reopening the application. Complete another fork, reseed west-0 and compare all four histories on three databases. Check outputs, publications, broker replicas and original PV bindings.

The operator harness enforces the refusal. Direct administrative PostgreSQL promotion can bypass it. The comparison relies on a trusted pre-failure sample after quiescing application writes, a single original timeline and a surviving synchronous copy. If that evidence or an eligible copy is unavailable, keep writes closed. This drill does not establish a safe recovery point for an unobserved tail of concurrent writes.

## No eligible survivor after losing the only current standby

Use the three-guest prerequisites and the same images as the interrupted WAL receipt drill. Reserve both temporary namespaces. Run from the repository root.

```sh
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/no_candidate.py
uv run --offline --no-project --with-requirements tests/requirements.txt python -B -m unittest discover -s tests/staging -v
```

1. Interrupt js-1 WAL receipt after the baseline. Complete two more synthetic forks with js-0 synchronous. Establish a three-replica CHECK stream and publish a control marker. Keep both API pods running, pause schedulers and dispatchers and keep the harness as the sole API client. Capture the flushed position and history after drain. Fence only the disposable friday QEMU guest and confirm js-1 lacks acknowledged WAL.
2. While the two surviving brokers have quorum, record the disconnected js-0 receive position and confirm matching histories. Verify the js-0 guest process, hard-stop it and require exit 137 and failed readiness. Keep the same database and broker disks. The remaining js-1 guest lacks both the required WAL and broker quorum.
3. Repeat the admission checks three times with five seconds between rounds. Require promotion refusal, unchanged PostgreSQL routing, recovery mode and SQLSTATE 25006 on a zero-row UPDATE inside a rollback transaction. Port-forward to each API pod on loopback so removal from ready endpoints cannot masquerade as refusal. Use the canary mTLS identity, a real release and a distinct business and idempotency key for each start. Require HTTP 503 with UNAVAILABLE and no execution ID. A transport failure, authentication error or timeout fails the API check. Do not retry any write. Keep raw publishers idle during election. Starting at least 20 seconds after guest loss, require three explicit NATS no-responder replies on the surviving voter with working connectivity. The delay alone proves nothing. A timeout fails this check.
4. Restart js-0 from the original PVs. Require a new guest PID, unchanged volume bindings, both brokers current and only the original CHECK marker. Challenge both API pods again before promotion. On cold restart PostgreSQL may have no live receiver position. Require replay through the saved receipt on that disk and any newer receipt, matching database identity, timeline and complete histories. Keep the Service on the fenced primary until the guard succeeds and promotion completes.
5. Reconnect js-1, restore background services and check all declined keys are absent. Publish a recovery marker and complete a new fork. Reseed friday. Verify all histories, outputs, publications and three current broker replicas. CHECK must contain exactly two markers and WORK must be empty.

**Separate election-window challenge.** Run the same command with `--immediate` to send a raw CHECK publish alongside each pair of API probes, including during the leadership transition. Require no immediate acknowledgment and check the marker count again after quorum returns. A timeout leaves the outcome unknown. The former leader may have accepted a proposal that later commits. Unexpected markers block promotion and fail the drill. Preserve this result separately from the run with publishers held idle. The synthetic bootstrap identity bypasses Tessora's API and outbox. Never infer permission to replay a business write from a missing acknowledgment.

The harness tests loss of access to the two current guests with one recoverable disk. If that disk cannot be verified, keep writes closed. The guard is scoped to this controlled drill. It cannot prevent direct administrative promotion or reconstruct acknowledged work from a stale survivor.

## Fencing late JetStream commits during election

Use the three disposable guests and the double-loss prerequisites. Run from the repository root. This is an isolated synthetic recovery test. Never seal WORK or RESULTS. Sealing a stream is irreversible.

```sh
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/election.py
go test -race ./tests/staging/probe
uv run --offline --no-project --with-requirements tests/requirements.txt python -B -m unittest discover -s tests/staging -v
tests/integration.sh -v -run '^TestLateDispatchAfterRecoveryFence$'
```

1. Keep the double-loss checks for standby eligibility, API refusal, SQL read-only state and CHECK marker counts. Create a separate three-replica file stream ELECTION on probe.election with no consumers. Require the opening marker at sequence one. Capture the stream creation time. After fencing west-0, require js-1 leadership and save the creation time, first and last sequence and count for WORK, RESULTS and CHECK.
2. Stop the current js-0 guest. Journal each unique ID to the controller disk before its single publish. Record each result separately. Treat a timeout with working NATS connectivity as unresolved. An immediate acknowledgment, incomplete journal or transport failure stops the drill. Do not resend.
3. Restore the same js-0 disks. Keep application writers closed. Require broker quorum, the original stream identity and unchanged application stream positions. Append a closing marker to order the preceding proposals, require its acknowledgment, then seal ELECTION. Verify the sealed prefix is contiguous and bounded by both acknowledged markers. Compare subject, sequence, message ID, order and synthetic payload against the journal. Only a timed-out ID may appear between the markers, at most once. Require at least one observed late commit for coverage.
4. Challenge the retired subject with a new marker and recheck the sealed inventory. Leave late records isolated without dispatching them. Stop on unexplained commits, mutation or missing evidence. Only after reconciliation may the independent WAL and history guard authorize promotion. Verify the same inventory again after all three replicas return.
5. Retain the separate `no_candidate.py --immediate` negative control. The recovery drill uses a different subject and never relaxes the CHECK count. It does not convert a missing business acknowledgment into a rejection. In the separate PostgreSQL integration test, a dispatch leased before a namespace fence reaches JetStream afterward. Repeated claim and mark operations must remain denied, with no worker attempt and no publication mark.

The journal and sealed stream exist for the duration of the disposable drill. A controller crash requires new evidence and review before recovery. Keep production recovery fences in place. This procedure assumes exclusive synthetic publishers and a drained workflow cell.

### Reviewing a retained WORK delivery

Use the internal Go method `Broker.ReconcileDispatch(ctx, operator, epoch, msg)` only during offline recovery. The operator must have the recovery role in the broker's tenant and namespace and the matching one-way recovery fence must already be committed. Use a trusted WORK consumer in the isolated cell. Validate the original stream identity before review, since sequence numbers can be reused after stream recreation.

The method checks stream metadata, the message ID, schema, dispatch identity, scope, subject and exact outbox bytes. It stores the recovery scope digest and stream sequence in the quarantine source, the dispatch ID as the key and a digest of the envelope. Repeating the same observation is idempotent. A conflicting dispatch or sequence returns `ErrEvidence`. Keep the namespace fenced and investigate any missing or conflicting evidence. The method never acknowledges or replays a message, sets a publication timestamp, issues a grant or removes the fence. No runtime worker receives a recovery credential. This per-message review does not establish completeness of a production stream or cover ambiguous external effects.

## Controller crash after the closing acknowledgment

Use the same three-guest prerequisites and exclusive namespaces as the election drill. Run each drill separately from the repository root with Python assertions enabled.

```sh
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/election.py --crash
```

The supervisor opens a fresh receipt file. The Go controller writes the original stream creation time, ordered IDs and closing PubAck sequence to that file and sends itself SIGKILL before sealing. Require signal termination, an unsealed stream at the recorded tail, unchanged application streams, the original route to the stopped primary and read-only PostgreSQL on js-0. The supervisor syncs the file and reconstructs the expected IDs from the attempt journal.

A fresh process checks the receipt and retained interval before sealing. It must never republish the closing marker. Start another process against the sealed stream and require identical observations. Both passes must see an explicit rejection of a stale publish. Any missing evidence or disagreement blocks promotion. The supervisor and its filesystem survive this fault. Losing either requires separate recovery evidence.

## Late RESULTS from active SDK workers

Build the staging-only worker on arm64 OrbStack alongside the standard staging images. Only the disposable worker deployments use this image. Keep the PostgreSQL primary on friday and all PostgreSQL tunnels intact.

```sh
set -eu
out=$(mktemp -d)
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o "$out/worker-bin" ./tests/staging/resultworker
printf 'FROM scratch\nCOPY worker-bin /worker-bin\nUSER 65532\nENTRYPOINT ["/worker-bin"]\n' | docker --context orbstack build -q -t tessora-resultworker:drill -f - "$out"
unlink "$out/worker-bin"
rmdir "$out"
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/late_results.py
```

1. Complete a normal fork. Stop the js-1 guest, leaving one broker per host. Pause scheduler consumption for each round, place RESULTS leadership on js-0 and record the stream tail.
2. Start a fork through the API. Hold the two SDK results just before publication and match the attempt IDs to live leases. Disconnect only the drill's broker route to friday. Release both pods through their loopback controls. Each single publish must time out. Never replay the ambiguous publish.
3. Restore the route after 20 seconds. Require two additional RESULTS records. Read them without consuming them and compare sequence, subject, message ID and SHA-256 of the wire bytes against both workers' observations. Either order is valid.
4. Resume scheduling with live leases in the first round. In the second round wait for both leases to expire before resuming. Require two accepted original receipts in the first run and two stale receipts in the second. Only replacement attempts may produce outputs in the expired case. Use pure echo and length tasks only.
5. Wait for WORK and the RESULTS consumer to drain. Restart js-1 on its original volumes. Recheck retained records and compare histories, inbox decisions, output epochs and completion counts across all three databases. A timeout alone never proves a late commit.

## Supervisor and local receipt loss before sealing

Use the three disposable guest setup from the election drill. The normal command also needs permission to create a temporary namespace on friday and manage one immutable ConfigMap there. Keep both hosts running. The second command is a separate single-host control. Run only one at a time.

```sh
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/supervisor.py
uv run --offline --no-project --with-requirements tests/requirements.txt python -Bu tests/staging/supervisor.py --local
```

The local control uses the same two OrbStack QEMU standbys and a disposable PostgreSQL primary and third broker in Kubernetes pods. Scaling the latter two to zero replaces the friday guest fault. The local witness lives in the disposable data namespace. This tests process loss and separate storage within one physical host.

1. A separate supervisor owns the attempt journal and captures the Go controller's closing PubAck. After the controller dies and before sealing, the supervisor writes an immutable witness containing the journal, acknowledgment, stream identities and positions, required PostgreSQL barrier and pre-crash WAL receipt. The test coordinator pins the run and Kubernetes UID. It also retains the independently sampled database barrier and receipt for comparison.
2. Unlink the journal and receipt while the supervisor holds their only open descriptors. Verify zero links, kill the supervisor with SIGKILL and check that neither file remains. The witness must already have been persisted. If it was never created, stop.
3. Withhold the witness from recovery using a release label. Check that the recovery lookup refuses to proceed even with broker quorum and a current standby. Require an unsealed stream, unchanged routing, SQLSTATE 25006 from the current database and explicit 503 refusals from both API pods.
4. Release the original witness and repeat the lookup. Require exactly one record with the pinned identity, immutable data, correct run, ordered journal, matching acknowledgment and database evidence. Compare with live stream creation, positions and retained contents. Reconstruct the local files exclusively from the independent copy. Review twice using fresh Go processes, without reissuing the closing publish. Any mismatch or unavailable evidence stops the drill before promotion.
5. Keep the original promotion checks and validate the sealed inventory after three-voter rejoin. The label models delayed availability. It carries no operator authorization. This assumes a trusted test coordinator and Kubernetes control plane, and does not cover loss of the independent copy or authorize a production cutover.

### Staging cell endpoint failover

The control roles accept an ordered pair of writer candidates via
`TESSORA_POSTGRES_PEERS=postgres-east.data.svc,postgres-west.data.svc`.
For control and staging workers an example seed set is
`TESSORA_NATS_PEERS=nats-east.data.svc,nats-west.data.svc,nats-third.data.svc`.
Only the respective lowercase role-prefixed DNS labels in data.svc are
valid, with distinct entries and no credentials or port overrides.
Unset values retain the original service addresses. Provision DNS and
routing before opting in. TLS continues to authenticate postgres.data.svc
and nats.data.svc respectively. The change does not grant new identities.
The loopback lab server retains its existing database target.

Read-write connection validation rejects a standby. It does not arbitrate
between two writers. Keep an independent writer fence in place before
promoting, exclude a stale primary from routing and rebuild it from the
new timeline. No promotion follows from a client timeout. Readiness alone
cannot detect every blocked synchronous commit. Monitor replication
health, commit progress and voter placement separately. R3 readiness
checks WORK, RESULTS and the results durable for a leader and a current
follower. It does not authorize a write. During reconnect the client
refuses buffered publications. Retain stable message IDs and reconcile
the outbox after a missing acknowledgement. Never retry an ambiguous
external write on the strength of a recovered connection.

See [the split-host exercise](../tests/handoff/README.md#split-data-hosts-and-persistent-clients)
for a two-host component test. The private DNS, certificates and routing
of an installed staging cell need their own rehearsal.

### Partition and reseed qualification

The [partition controller](../tests/handoff/README.md#fenced-partition-and-automatic-standby-rebuild)
exercises a live minority, a one-way replication stall, a separate
management connection and a fresh synchronous standby. It requires
positive evidence from the Docker service on the affected host. When
that management path is lost, there is no safe promotion in this model.
Only the test controller can remove its own labelled ephemeral writer.

Keep old writers out of service discovery. A returning endpoint must
reject a direct read-write connection even when it appears first in a
client's seed list. Keep synchronous replication required across promotion.
Writes wait for the replica to be rebuilt. Verify the system identifier,
timeline fork, replay position, named synchronous peer and actual
remote-apply commit behaviour before resuming work. Preserve unknown
external outcomes for reconciliation. The fixture does not provide a
deployed watchdog, independent power fence or durable-volume repair.
