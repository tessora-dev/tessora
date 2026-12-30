# Agent runtime and cost controls

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [agent sessions](../spec/tessora-0.6.1/spec/docs/agent.md), [governance](../spec/tessora-0.6.1/spec/docs/governance.md), [accounting](../spec/tessora-0.6.1/spec/docs/accounting.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

Represent an agent as a versioned plan executed by a worker. The model may request tools. The kernel checks grants, budgets and approval gates for each call. Tool allowlists live in the release. Retrieved documents and tool outputs are untrusted data.

## Durable agent turn
1. Resolve selected context fields and authorized retrieval. Preserve IDs and hashes. Reserve response space before pruning low-priority evidence.
2. In one transaction reserve from each applicable ancestor budget and record provider intent. Enforce recursion depth, iterations, children, tools, duration and parallelism.
3. Record model identifier, prompt revision, visible response, usage, tool requests and next state. Never collect private reasoning. Validate outputs against the contract.
4. Save the checkpoint and enqueue a child command atomically. Release the worker slot. Resume from the checkpoint when the tool or human outcome is committed. Deduplicate by turn and call ID.

## Budget arithmetic
Use integer token counts and micro-USD with an immutable price-list ID. Available equals limit minus settled usage minus outstanding reservations. Lock ancestors in stable order. For 10,000 available tokens, reservations of 4,000 and 5,000 leave 1,000. Deny 3,000. If the second request settles at 3,200, release 1,800. An unknown provider outcome keeps its hold. Refund only with evidence. A provider charge ID is unique. Record real retry costs separately.

## Streaming and replay
A live preview carries turn ID, offset and final flag. Core NATS progress can be lost. Fetch the durable final response after disconnect. Only validated final output advances control. Recorded replay reads saved responses. Live replay forks a new budget and approval context. Never substitute a fresh generation for missing historical evidence.
