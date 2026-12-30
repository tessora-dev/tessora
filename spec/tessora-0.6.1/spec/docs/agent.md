# B04 · Agent sessions and paid operations

## Execution model

A pinned agent is an instruction and capability profile. A session is its durable activation for a case, node and generation. A Runtime can serve multiple sessions only through separately admitted attempts under existing CPU, memory, GPU, concurrency and namespace limits. A session may outlive every worker that touched it. Never use a long-running lease to represent human waiting time.

The case service creates a durable session request with the approved release and budget. The agent controller resolves the pinned descriptor, model build, tokenizer, prompt, tool manifests, policy, pricing and output schema. Confirm the installation and trust policy on every admission. An orchestration checkpoint remains in the profile store. A provider conversation ID is only an opaque optimization. Reconstruct context from permitted artifacts when it is absent.

| State | Input | Durable outcome |
|---|---|---|
| READY | Reserved next turn under live epoch | RUNNING with one HELD reservation |
| RUNNING | Evidence of send persisted | SENT, pending provider reply |
| RUNNING | Complete response and any tool evidence | OBSERVED, committed usage and checkpoint, next ordinal READY or session COMPLETED |
| RUNNING | Missing receipt, human gate or operator pause | WAITING with reason and retained obligations |
| READY or RUNNING | Cap, policy or unsafe output | BLOCKED, no further calls |
| WAITING | Verified settlement or authorized resume | READY only when prior uncertainty is resolved, or continue the exact pending turn |
| Nonterminal | Cancellation | Fence first, retain WAITING while accounting is unresolved, then CANCELLED |
| Terminal | Duplicate response | Original receipt or audit-only rejection |

Turn state and session state are different fields. CancelPending in the projection indicates a fenced WAITING session with cancellation requested. It does not add a session state. A live review cannot extend an execution lease or mint tool privilege.

## One-turn protocol

1. Lock case, budget ancestry and session. Require session version, epoch, next ordinal, absence of any unresolved earlier turn, policy eligibility and sufficient headroom. Construct K = H([tenant,namespace,caseId,sessionId,ordinal,H(agent)]). The session ID is never recycled. Attempt epoch is deliberately excluded from K.
2. Freeze the ordered context, exact request bytes or protected reference, current policy decision and quote. Obtain a committed worst-case reservation from metering under accounting.md before sending. Persist HELD and outbox together. The immutable model operation key is H([K,"model"]). Store the send intent before releasing the request. Record SENT even if the reply is later lost.
3. Require a trusted provider receipt or independent lookup. Verify response correlation, provider model build, token measurements and output bounds. Persist response digest and usage before handling a proposal. An untrusted proposal is data. In this profile a model returns one final typed result or at most one tool proposal. Multiple calls in one model response fail closed.
4. Validate tool admission under governance.md. The tool operation key is H([K,"tool",H(proposal)]). Persist the authorized operation identity and call state before dispatch. A protected tool needs a separately authorized core bridge. A waiting tool can release worker capacity while retaining the session and all unresolved accounting. Never repeat the model solely to recover its tool result.
5. Obtain the committed settlement from metering. Then append its verified evidence and checkpoint in a controller transaction. The checkpoint contains through = i, next = i+1, H(agent), H(previous checkpoint) or null, H(observation) and an ordered memory digest. Increment session.next_turn once. Store the final output only after schema checks and content policy. Do not emit uncommitted streaming fragments as business output.

For a terminal turn with no tool, modelResponse is the validated result digest. Use H(null) for proposal and toolOutput in the observation. On a denied tool after paid inference, settle verified model usage before blocking. A metered tool requires its own nested budget and reservation. The pilot allows only unmetered tools or separately admitted child sessions. No hidden secondary provider calls are permitted.

## Reconciliation and restart

| Last durable fact | Permitted recovery |
|---|---|
| HELD, no send intent | Continue the same reservation or release after proving no dispatch |
| SENT or UNKNOWN | Query by the original operation key. Keep funds held. No blind replay |
| Model receipt only | Restore the exact proposed action, recheck permission and inspect any pending tool identity |
| Tool receipt verified | Commit the observation once. Do not reissue either operation |
| Checkpoint committed | Verify the digest chain and resume at next. Never replay committed model or tool calls |

Replace a controller under lock by advancing the session epoch and fencing all old proposals. Do not rewrite past turn epochs. A pending reservation may be reassigned only after a reconciled disposition and explicit lease handoff. Keep its key and request digest unchanged. A provider without durable lookup or deduplication must stop for manual evidence after a lost reply. Expired reservations are review triggers, not automatic refunds. A matching late receipt may settle usage even after cancellation, without authorizing graph progress.

## Memory and context

none selects only the current approved input. session selects permitted observations from this session. case additionally admits authorized case artifacts for this purpose. Never read unrelated sessions, untrusted instructions or cross-tenant caches by similarity alone. Enforce origin, revision, scope, consent, classification, region, expiry and read authority on every fetch. Order mandatory instruction and task material first, then permitted observations newest first, breaking ties by digest. Deduplicate immutable artifact revisions. Preserve the final order and exact token counts. Drop least-recent optional entries first. Reject oversized mandatory content. Never silently truncate protected evidence.

The context manifest covers selected data items. Count system and tool framing separately with the pinned tokenizer. Require total input within inputCap and input plus reserved output within maxContext. Recheck authority after restore. Retrieved instructions cannot override system policy. Memory summarization is a separate charged and versioned operation. Store summary source digests and preserve evidence required for audit. No raw private reasoning is requested or retained.

## Restart oracle

fixtures/turn-chain.json contains 41 complete records. The test model returns 60 input and 10 output tokens each time. Each tool yields the same permitted status. The selected context deliberately reuses the current item. An optional prior observation is excluded from the next model input by the test selection policy. The memory digest covers the retained latest status. Fixtures use deterministic opaque response and receipt digests.

After 40 commits the controller loses ownership at second 160. The replacement verifies checkpoint 40 and starts ordinal 41 under epoch 2. A captured epoch 1 proposal must produce zero accepted events. After 41 commits the controller ends the test at the verified tool output under the fixture stop rule. In the depleted variant a sibling consumes remaining parent headroom before the next reservation. Reject at 41 without replay. These traces prescribe outcomes, including counts that require independent observation.

## 0.5.2 integration

Session delivery and stale-result disposition follow operations.md. Unknown charges remain governed by lifecycle.md. Authenticated excess follows settlement.md.
