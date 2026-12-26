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
