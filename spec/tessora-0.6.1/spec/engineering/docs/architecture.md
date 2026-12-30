# Architecture and decision record

## Responsibility and failure boundaries

The API authenticates the caller, selects a tenant and namespace, establishes the effective actor and reads the live authority generation. The planner owns immutable revisions, publication checks and admission proofs. The case service owns human and decision state. The meter owns holds and dispositions. Only the effect service holds external write credentials. The core remains the sole owner of its history. An agent can propose a plan, expose an authorized capability or act as a worker under a grant. No proposal, prompt, Skill, MCP discovery result, external agent message or queue delivery conveys execution authority.

~~~mermaid
flowchart TD
  A["Human or agent"] --> B["Authorized API"]
  B --> C["Planner and registry"]
  C --> D["Case and meter"]
  D --> E["Bridge"]
  E --> F["Frozen kernel"]
  F --> G["NATS"]
  G --> H["Scoped Runtime"]
  H --> I["Local handler"]
  I --> H
  H --> G
  G --> F
  F --> J["Authorized effects"]
  C --> K["Artifact evidence"]
  D --> K
~~~

The diagram shows authority relationships. NATS remains mandatory on the execution plane. An embedded HTTP server in a local application does not become a controller endpoint. Remote agents are untrusted adapters. External collaboration protocols remain optional. Native capabilities bind versioned input and output schemas, effect, policy, budgets and immutable targets. A tool is a callable exposure. A skill supplies instructions. Neither changes the binding. A published workflow has the same review requirements as another target.

## Decisions and review disposition

| Reference | Decision | Verification |
|---|---|---|
| C55-01 | Three controller delegations followed by a separately admitted revision. Keep fixed-input semantics for this trial. | W01, research.json, vendors-inputs.json and blockedmail-inputs.json |
| C55-02 | Use the physical delegation tree and additionally require complete operation links. Store verified minima before funding. | W03, W04, storage/060-engineering.sql |
| C55-03 | Bind run lineage and allocation, schedule owner, latest interval and transitions, and candidate type. | W04 SQL rejection gates |
| Preparation churn | Bound preparation creation, reclaim idle work and preserve replay tombstones. | W05 |
| Host publication cost | Distinguish absent and unapproved bindings after visibility checks. | W05 and W13 |
| Version ambiguity | Retain planning/inherited-0.5.2.json only for inherited pins. | W06 |
| Bridge nonce retention | No purge permission added. Measure growth and escalate capacity pressure before exhaustion. | W16 and W18 |
| V40-03 | Define an independently runnable verifier and evidence format. Execution remains future work. | W07 |
| Independent evidence | Require independent races and BR01 through BR06 against a real kernel before rollout. | W07 and W09 |

## Persistence boundaries

Use transaction-local scope and a distinct NOINHERIT login per writer group. A scoped database session assumes only its assigned group. The database trusts the service to set both scope values after authentication. A guessed scope never suffices at the API. Force RLS on preparations and outputs. Planner inserts both, metering reads preparations. No handler receives SQL credentials. Trigger functions with elevated access use fixed search paths and have public execution revoked. Recheck deployed owner, role inheritance, row policies, grants and function paths during installation.

Persist proposal, preflight evidence, preparation, admission and dispatch separately. Use existing records and history for immutable content, receipts for replay, queue and pending projections for delivery. A prepared budget has no execution grant. A case, allocation or artifact may survive a partial failure without creating a runnable node. Reconstruct by the original activation. Never issue a new identity to bypass an ambiguous outcome.

Typed resolution uses a planner record keyed by the scoped run, generation and consumer with a unique command target. Keep one canonical payload in protected storage. Commit the receipt and queue entry with history under the run lock. The outputs table uniquely identifies the accepted producer artifact. Neither a trace nor an artifact URI can create that row. Retain content through every live consumer, approval, dispute and replay horizon. A denied read must not refresh retention or leak a producer.

## Integration sequence

W08 must identify actual command and transaction owners before changing the implementation. Examine durable waits and case handoff before wiring agents. Confirm replay under a stopped provider, then replace the provider with a deterministic simulator and inject crashes. Enable external effects only after an independent reviewer checks authorization, fencing and disposition. An inability to represent the required contract at an existing boundary blocks that adapter. It does not authorize a kernel redesign.
