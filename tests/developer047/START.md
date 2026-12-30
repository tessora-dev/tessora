# Tessora 0.47.0 · Create your first Domain Pack

This developer preview builds one pure task in two compatible versions.
Use Linux or macOS, Python 3.11+ with zlib and Go 1.24+ on the same
architecture as the target Linux daemon. No platform checkout, database,
broker, Docker daemon, login or signing key is needed to author it.

## Build and change a task

Check the ZIP digest against the trusted distribution record before
extracting it into a fresh private directory. Read the SDK and task
code first. Use a disposable offline build account with no credentials.
From the extracted directory run:

```sh
python3 -B new_pack.py observatory
python3 -B check.py observatory ./first
(cd first && shasum -a 256 -c SHA256SUMS)
```

On Linux use `sha256sum -c SHA256SUMS`. The checker uses the local
file proxy even when Go prints a download message. Run it only on
reviewed code. It builds and executes native programs.

1. Keep go.mod and go.sum unchanged. Choose an ID matching
   `[a-z][a-z0-9_]{0,30}`. The initializer refuses reserved IDs and
   existing paths. Reserved names are sdk, text, lab, agent, effect,
   inspection, classification, maintenance, procurement, gateway and accepted. The starter accepts a non-flagged item in 1.0.0.
   With strict mode on, 1.1.0 rejects it. Inspect vectors.json.
2. Replace the task in main.go. Change the operation in both author.Pair
   and author.Serve. Keep the build-time version variable, the same
   ports in both versions and the original behavior for 1.0.0. No clock,
   mutable state, network, credentials, external writes or extra modules.
3. Update workflow.yaml. Keep the lab namespace, graph version 1.0.0,
   a single task using the original selector and an end node that returns
   the entire result. Update both input and output bindings. The operator
   lab publishes a second graph with the new selector.
4. Update vectors.json with a single input and **different** exact
   expected objects for 1.0.0 and 1.1.0. Use only nonempty strings and
   booleans. Save vectors.json as UTF-8 without a BOM, as required by
   the Go operator lab. Include every declared port. Refer to [the SDK guide](README.md)
   for message limits and the two original examples.
5. Run `python3 -B check.py observatory ./changed`. The output directory
   must be new. Verify its checksums and retain the exact bytes.
   The operator validates the workflow against the platform later.

## Handoff and compatibility

Send the source.zip from the changed directory to the designated reviewer.
Record its SHA-256 separately along with the kit digest, architecture and
Go, Python and zlib versions. Keep the other outputs for comparison.
Do not send credentials or authorize a deployment yourself. The local lab
rebuilds the artifacts from approved source. It does not run a supplied
binary or trust a checksum in place of review.

| Stage | Contract | On change or withdrawal |
| --- | --- | --- |
| Author | wf/v1, tessora.pack/v1, two editions of one pure task | Create a new submission and repeat review for any changed byte |
| Install | tessora.pack.release/v1 and tessora.pack.build/v1 | Independent publisher and builder keys, scoped enrollment then approval |
| Upgrade | Reader 1.1.0 retains task 1.0.0 | Existing runs keep their pinned code and output |
| Rollback | Retire the 1.1.0 graph and drain all dependent work | Return to reader 1.0.0 only after the drain |
| Retirement | Revoke the permit and retire the publisher | No reactivation in that scope. Keep evidence and use a fresh namespace for a new enrollment |
| Emergency | Revoke immediately, stop gateways and preserve the original records | New starts, claims, renewals and late results must fail. Escalate outstanding tasks for investigation |

This preview is for local evaluation. Lab keys are ephemeral. Independent
human review, signing custody and release approval are separate steps.
