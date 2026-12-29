# Workflow history capacity 0.35.0

A long-running workflow can carry an inline array of old events. Converting
it to a live prefix, checking a rollover or reading a cold page requires
proof that its events match the scoped ledger. These operations now
compare each complete JSONB object at its sequence position. They no
longer construct a second ordered aggregate or spool an expanded copy
of the inline array for those checks.

## Integrity and limits

The statement captures the array once. The scoped history primary key
makes each positive sequence unique. For a nonempty array of length N,
N rows in [1, N] imply complete coverage. A guarded cast indexes the
array only inside that range. Whole-object JSONB equality preserves
numeric equality and rejects reordered entries, extra keys and absent
data even when the expected value is JSON null. The history payload
column disallows SQL NULL. A gap shared by both representations is
rejected too. No digest substitutes for this comparison.

The existing run locks, transactions, scoped roles, checkpoint proofs,
cursor format and history authority are unchanged. Database migration,
SDK changes and domain-specific branches are unnecessary. Existing
readers can consume the resulting images. Restarting an interrupted
batch uses the committed generation and the same recovery command key.

Restoring an inline predecessor still requires a complete ordered
aggregate. Both the original retention command and the batched command
set the Events field directly after removing HistoryRef, saving an
intermediate object. Both verify the source before the update. Rollover
of a live image still materializes the inline prefix plus its suffix.
Keep the existing event limits, constrain concurrent restores and size
the database for the largest individual image, even for a one-row batch.
The change reduces allocation on specific paths. Memory still grows with
a large inline image and the reader still walks the ledger.

## Reproduce

Run from this version of the repository with Python 3.11+, Go, cached
modules, Docker with the integration images cached, openssl and
nats-server. Use a private, unused output directory on a dedicated lab
machine. The replay starts six independent mixed fixtures plus one
sequential scale fixture. Allow at least 30 minutes and adequate free
memory and disk. Each disposable PostgreSQL 16 Alpine container uses
two CPUs and 1536 MiB, disk storage, 192 MB max WAL size and WAL
compression. Test databases use generated passwords and loopback ports.

```sh
python3 -B tests/capacity.py run /tmp/tessora-035-trial > /tmp/tessora-035.json
python3 -B tests/capacity.py report /tmp/tessora-035-trial
```

The base object `aa1c14b15babef95e6535c75bef3e810e20a2746` must be
available locally. A Go overlay replaces just the five runtime files.
Both variants use the same instrumentation. A new directory is required
for every run. The report requires successful exits, all phases and
the expected correctness counters in all twelve logs. A missed
experimental goal leaves the JSON report intact and returns exit 1. Keep logs private. Only counts, metrics and log digests
belong in the shared report.

For correctness checks alone, run the following with an ephemeral
PostgreSQL, JetStream and object store.

```sh
TESSORA_LOAD=segments sh tests/integration.sh -race -v -timeout 8m \
  -run '^Test(Inline|ChainBatch|ChainEmptySource|ChainRetention|ChainScope|WideProofFailure)'
```

## Measurement plan

Use three observations per variant. Compare medians of individual
runs. The primary target is a reduction of at least 25% in backend
VmHWM at the first 100,000-event conversion. The lighter tenant's
median per-run p99 may grow by at most 10%. Other phases diagnose
where cost moves. None of these numbers defines a production SLO.

- **Dense history.** Seed the inline prefix, convert once, verify the
  cold page, then follow 6,000 committed changes with a reader. Require
  106,001 ordered events, one initial frame and zero cursor retries.
- **Wide history.** Start with a 68,158,184-byte inline representation.
  Measure conversion, append, first live page, rollover, packing and
  restore separately. Recheck the cursor page and checkpoint chain.
- **Long chain.** Seed 10,001 generations. Seek generation 9,876 from
  generation 5,000, process 10,000 predecessors in each direction,
  walk 20,002 events and compare snapshots and ledger digests. The
  maintenance phases include an intentional lock wait while a reader
  and an independent workflow make progress.
- **Mixed load.** Launch base/new, new/base and base/new seven seconds
  apart. Run the scale pairs in the opposite order, one at a time.
  Each mixed test uses the race detector for 30 minutes with two
  scheduled tenants, real broker redelivery and two receiver kills.
  Another scope walks a 100,000-event history and a separate fixture
  converts 4,096 old events every twentieth cycle. The lighter lane's
  timer starts at its own submission and stops at the first observation
  of all its completions, including scheduling and polling delay.
  Count one sample per cycle. Keep the original limits of 540 cycles,
  cycle p99 at most five seconds and zero final broker backlog.

Scale data is synthetic. Database work and broker traffic are real.
IDs and timestamps are generated independently. Shared host contention
affects timings, particularly the tail of the latency distribution.
These overlapping runs do not measure isolated maximum throughput.

## Reading the counters

Reset the measured pools before each phase. Sample Go HeapAlloc and
whether a scheduler is waiting on a PostgreSQL lock every 10 ms
(250 ms for the sustained mixed phase). A blocked sample is a point
observation, not a count of distinct locks. Sampling can miss peaks.
The Go figure covers the test process and excludes database memory.
VmHWM is the largest Linux process high-water mark among the measured
scheduler connections still idle at phase end, including shared pages.
It excludes the seeding admin, closed connections and extra fixture
pools outside the measured set. It is neither aggregate container RSS
nor private allocation. The lab admin reads the counters. No new access
is granted to application roles.

Temporary bytes are database-wide PostgreSQL statistics deltas with
flush requests around measurement. They include concurrent statements
and may lag. Zero does not imply zero WAL or physical writes. The timed
window excludes setup, pool resets and the final statistics collection.
See [the evidence record](../backlog.md) for the actual comparison.
