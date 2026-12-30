# Deterministic input and observation contract

F12 consumes the matrix in acceptance/golden-matrix.json. Each row names an isolated release, input, intervention schedule and expected history. Validate both schemas, H(schedule) and H(history) separately. Never expose the history or expected counters to the driver. An independent comparator reads the results after the run.

## Clock and controls

Initialize a clean scope per row at origin UTC. Supply eventIds in order from a test-only ID allocator, one per accepted event. Fail on reuse, overflow or leftover IDs. These opaque IDs give no transition authority. Order starts at one, increases by one and is the sole tie breaker for equal atMs. Reject decreasing time, gaps, repeated orders, unknown actors or actions, dangling references and unused payloads before starting. Resolve each payloadRef within that schedule only. Resolve named source files from the package root and forbid path traversal. No step can read an expected history.

Advance UTC to origin plus atMs, then apply one step. Drain its synchronous transactions, consecutive imports and immediately runnable graph work in sequence before the next step. Worker deliveries and provider answers wait for explicit inputs. Time advances only through steps. At equality authority has expired even before the sweeper. fireDue runs the named due work once. A duplicate or rejected action consumes no event ID. Capture each command disposition outside the accepted event stream.

| Actor and action | Driver input and behavior |
|---|---|
| client start | Load run ID, release, input and authenticated policy snapshot. Use company/demo and fixture bindings. Start once |
| client suspend, resume, cancel | Empty payload, authorized run command with a fresh request key |
| runtime claim | Select specified task, dispatch, session and epoch. Require matching queued work. Initialize valid test registrations for fork sessions. Use the signed publication chain for publish |
| runtime submit | Inject the specified message and outcome at the reducer boundary for fork tests. Treat content as the opaque authenticated proposal digest. For publish load and verify the signed source. Full transport tests use real signed proposals separately |
| runtime duplicate, staleProposal | Replay the named message or present the closed epoch. Require the prior disposition for identical authorized replay or rejection on fencing. No new transition |
| runtime renew, keepSession | Renew the task lease for the specified epoch, or advertise then observe the same session. Allocate next heartbeat sequences. Keep routine broker progress ACKs separate. The delayed task has no progress-reporting requirement |
| harness stopRenewals | Suppress renewals and result for the selected epoch only. Keep the session alive via scheduled pulses |
| harness killRuntime, restart | Stop the named process and its pulses. Register a distinct identity binding on restart with no inherited claim. The stale proposal is a captured negative probe |
| issuer replaceResource, revokeApprovalKey | Commit a higher resource revision or revoke the referenced issuer before begin |
| runtime begin | Send the named signed begin RPC through the fixture adapter. Count write ingress separately |
| provider commitReply, commitDropReply | Commit one pending write, persist receipt and output, then deliver success or report explicit connection loss |
| clock fireDue | Trigger the timer, lookup, session, lease or hard deadline named in cause. Process under database time |
| provider lookupReply | Return the named verified receipt on the original key. Automation follows the pinned policy |
| human claimIncident, resolve, adopt | Use the named verified owner and expected version. Ordinary resolution uses the recorded evidence digest. Adoption submits the exact source body and resolves its immutable evidence |

The auto schedule confirms at second 4 and accepts the live worker result at 6. The manual control keeps Dana's original command sequence. In the delayed schedule 15-second session pulses and 20-second lease renewals preserve authority until the 600-second cap. The owner adopts at 1200, before the 1800-second overall deadline. In the crash schedule session sp expires at 45 before its lease at 60. Restart at 46 cannot inherit sp. Claim at 61 and adoption at 62 are human actions. Missing or late stale results change nothing. A real C188 run must also terminate the process and probe the provider independently.

## Separate observations

Use an independent provider ingress counter before deduplication, a durable commit journal and a lookup ingress counter. Count every attempted write reaching the provider, including repeated identical requests. Obtain exit count from committed graph exits and human commands, automatic resolutions and adoptions from committed audit records. Collect independent signed source attestations even for empty streams. Correlate by operation key for protected actions and H([tenant,namespace,run]) for the fork. Strip raw credentials and business data.

Normalize to observation-log.schema.json. Assign ordinal from one after merging by atMs, source order provider, audit, kernel, then source-local sequence. Require the same schedule digest throughout. Only provider emits write_received, write_committed and lookup_received. Only audit emits human_command, auto_resolved and adopted. Only kernel emits exit. Compare those totals respectively with providerWrites, providerCommits, lookups, humanCommands, automaticResolutions, adoptions and advances. Count one human command per committed command including adoption. A second send is a failure even with one durable write. Missing source coverage is BLOCKED. A mismatched count or digest is FAIL. An unexecuted case is NOT_RUN. The observation example is synthetic.

For every row compare the entire ordered array, canonical digest, release, input, rows, lastEvent, consecutive effectStates and all counters. Require exactly one output on success and no exit on a blocked or cancelled trace. Preserve actual schedules and independently measured evidence with the test build. Do not copy expected counts into an observation log.

## Combined loss input

Use acceptance/schedules/history-publish-post-auto-loss.json with the confirmed_lookup snapshot. Commit the system claim and resolution at 4000 ms, kill sp at 5000 before submission, expire the session at 45000 and register sp2 at 46000. At 61000 claim the new incident then inject the stale proposal in the specified order. At 62000 adopt with post-auto-command. Resolve the evidence digest to post-auto-evidence. The original session never regains execution rights.

The synthetic post-auto-observations file illustrates the merged provider, audit and kernel stream. One human adoption contributes a human_command and an adopted observation. A worker proposal rejected on the old session produces no accepted event. Compare all actual source streams independently.
