# Wave C execution evidence

Base 9b981a8085036d564facef3ce709f1e8c15a0149, following the [18-workstream plan](../phase1/Gap-Analysis.md) and [Wave B foundation](../phase2/W09.md). Phase 3 exercises W12 service identity, W11 broker recovery and W10 worker execution in an isolated Go harness. The native listener is enabled inside the test only. Production routing, wf/v1 readers, account provisioning, database migrations and the Bridge are unchanged.

## Reproduction

Use the [read-only verified edition](../phase1/Verification.md). Set E to its expanded tessora-0.6.1 directory. The measured environment used Go 1.25.3 darwin/arm64, Docker PostgreSQL 16 Alpine, OpenSSL, nats-server 2.14.1 and Chrome. Run from the repository root. Allow several minutes for installation, process restarts and the actual 90-second AckWait.

```sh
export TESSORA_VERIFY_ROOT="$E/spec"
F="$TESSORA_VERIFY_ROOT/frozen/tessora-0.4.7-errata-2"
go test -count=1 -race -v ./internal/native
tests/shadow.sh
go mod tidy -diff
go vet ./...
go test -race ./...
go run ./cmd/tessora validate --profile tessora.io/v1alpha3 --root "$F" "$F/examples/fork.yaml"
go run ./cmd/tessora validate examples/fork.yaml
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
python3 -B -m unittest discover -s sdk/python -v
python3 -B -m unittest discover -s tests -p test_parity.py
python3 tests/parity.py --known
TESSORA_TEST_CHROME='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' tests/integration.sh -v
```

The shadow harness creates seven empty databases, each installed with the authenticated 001–008 chain. Tests use separate installer, controller, kernel, issuer, directory, retention, effect and reconcile logins. No worker receives a PostgreSQL connection. Helper processes are exercised by their parents. Standalone invocations skip cases that require the disposable environment.

The generated Go files in sdk/go/native/pb derive from local.proto with SHA-256 fb310252cd82ef3082ad9454df37e916fbb95466cf3e560f10d001e03044a746. Reproduce with protoc 7.36.2, protoc-gen-go 1.36.8 and protoc-gen-go-grpc 1.5.1 on PATH.

```sh
pkg=example.com/tessora/sdk/go/native/pb
protoc -I "$F/contracts" --go_out=sdk/go/native/pb --go_opt=paths=source_relative \
  --go_opt=Mlocal.proto=$pkg --go-grpc_out=sdk/go/native/pb \
  --go-grpc_opt=paths=source_relative --go-grpc_opt=Mlocal.proto=$pkg local.proto
```

## Observed results

|Slice|Observation|
|---|---|
|W12 service boundary, X01|Verified the frozen manifest and WorkerSet signatures with fixture keys. Signed RPCs bind scope, worker, instance, session, manifest, request and private destination. A substituted inbox was denied. A worker assertion with a human actor override received the same 401 error shape for existing and unknown tasks. Rotating membership after claim denied decisions via both human and card endpoints. The separate legacy effect revocation test checks submission. Full human authority remains Wave D.|
|W11, K03, C424–425|Three loopback NATS processes each hosted replicas on one machine. PostgreSQL recorded the stream and durable mappings. A deliberately conflicting preimage failed. Worker ACLs denied foreign publishing, reply forgery and stream deletion. A child consumed a signed result, committed and exited 75 without ACK. One ACK remained pending. A different controller connection received delivery two after AckWait, recovered the original disposition and acknowledged it. SQL showed one output, one TaskSucceeded and one closed adapter.|
|W10, X02, C422–423|Two claim receipts and adapter reservations used independent tasks on one session. Refreshed signed retries returned the same grants. Each renewal used a separate pulse stream. Two writers raced generation 2 with one winner. Sync returned generation 3 without a multicast hint. A cancel acknowledgement left the call pending until the simulated fence. Replacing the session denied the old grant and claim. A signed delayed result was retained as STALE.|
|X03–X04 local checks|The signed HTTP count profile ran through a private Unix socket. A separate gRPC probe returned identical outputs for the same invocation keys. Two calls had to overlap for the handler to finish. A third reservation failed, changed input conflicted, unknown inspection failed and local cancellation returned CANCELLED. The process rejected any inherited environment. Immutable result bytes were synced to a private spool, published and republished with the same ID. Work ACK followed PubAck.|
|K04, T08–T09|At 16 held slots a further reservation returned capacity_exhausted. With a free slot and an ineligible zone the result was trust_zone_unavailable. Of 100 PostgreSQL contenders for 8,000,000 microUSD from 10,000,000, one acquired the hold. Two settlements left 8,000,000 charged.|
|K04, T10/C12|10,000 shuffled digest items completed in batches of at most 32. The duplicate was idempotent and a conflicting output failed. All 20 page digests matched source ordinal order. One MapCompleted was observed. The output manifest digest was 06ed707e4dcaf2f080c3d24223ba553124c34bdc6243721bcd24ff01ead04f17.|
|K04, C72/C81|In the deterministic in-process simulation, 3,000 equal-cost admissions split 1,000 and 2,000 with weights 1 and 2. Aging moved rank 1 ahead of rank 6 after six minutes. A blocked request consumed no credit. This measures the scheduling rule only.|
|K05, T11–T12|Two separate databases used the frozen example's signed release, grant, assertion, approval and extension. A disposable provider process synced its record and exited 75 before replying. Both cases entered UNKNOWN, opened an incident and reserved one lookup under a one-call policy. A matching returned receipt gave CONFIRMED. Inconclusive lookup gave MANUAL_REVIEW. Both rejected resubmission. One provider file and one lookup slot remained per trial.|

The test harness owns simulated time and pre-enrollment. Pulse timestamps start from PostgreSQL UTC to use the installed partitions. Provider lookup eligibility and broker ACK waits use real clocks. Tests use generated disposable credentials. Application behavior lives in [localcount](../../examples/localcount/main.go) and [keyedprovider](../../examples/keyedprovider/main.go). The dependency check covers the two kernel paths, native transport and Go Runtime.

## Remaining evidence and rollback

- The exercised NATS operations are sync, claim, renew, call_read, call_update and cancel_ack. Bootstrap, continuous advertisement, drift remediation, dynamic ACL retirement, timed lease takeover, authenticated late cancel grace, quarantine, automatic spool recovery after worker death and full broker/database outage recovery remain unverified on this path. Other operations fail closed. The legacy fault suite covers its own protocol.
- The fork harness runs the count branches of two pure runs. It rechecks deterministic output against the signed fork inputs. General artifact staging, hostile peer isolation across Pods, durable local handler restart, multi-host failover and the 1/16/128-slot overhead matrix remain open. Socket directory protection and an empty environment do not establish container isolation.
- Scheduling uses synthetic demand, trusted eligibility inputs and digest batches. Distributed leadership recovery, actual child fan-out, provider hold expiry under competing sweepers and full manifest ingestion remain open. The K05 exercise begins from authorized fixtures and simulates the lost attempt. It does not publish an effect API, sign a human decision, authorize a live provider or prove automatic incident adoption.
- Historical strict parity remains 43/44 with resolveIncident absent. The known-exception check guards against additional drift. T35 load was excluded. The seven [offline reports](../phase1/evidence) reproduced byte for byte. Contracts and schemas passed. Independent trust, history replay, database, authority and sandbox integration remain BLOCKED in that verifier.
- Keep both listeners isolated. Require independent review of the identity and effect boundaries before promotion. Roll back by reverting this branch's changes. No live data conversion, schema rollback or broker cutover is required. Wave D begins with W09 Bridge closure and W04 integrity checks, then human authority, W03 and W13. Release certification remains open.

## Reproducibility record

The archive SHA-256 was a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a. Frozen SHA256SUMS was e64188031d186505f4bd39aaa223f7d62803e66f41ea119effa2255fd0b8a930. All 571 files matched the independent parent directory. The [change manifest](changed.sha256) covers every added or updated file relative to the Wave B commit except itself. Historical manifests refer to their original commits.

Go module consistency, vet, race, both validation paths, legacy offline checks, SDK tests, parity drift tests, isolated shadow and legacy integration suites passed. The first combined trial timed out during JetStream provisioning. All four channel creations now use bounded startup retries. The original identity test incorrectly tried to claim a preassigned manager task and compared random correlation IDs for equality. The final test uses a claimable assignment and validates every denial field, including the correlation ID format.

The following digests identify local run logs. Durations vary. [Selected redacted observations](observations.txt) omit setup noise and generated identifiers.

|Run|SHA-256|
|---|---|
|Shadow with race detector|3b60ef2f81698f85a74b50f1a400b05e7a40b4154b5aa6fb0a5337f7762a774a|
|Legacy integration with race detector|4cf050b55a173ec5eedc1bbf5db9b1c74f9bfbf5f4e3f8781c0f96c99a64bd4d|
