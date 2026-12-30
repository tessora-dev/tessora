# Long-running cases, memory and non-queryable providers

## D51-15 · Deterministic context

Pin the tokenizer build and exact model framing template. Verify both before selection. Normalize text to NFC, LF line endings and UTF-8. Preserve binary artifacts as authorized references. Reject malformed text. Use the exact serialized request when accounting for delimiters, tools and control tokens. Re-tokenize the complete candidate after each insertion since boundary tokenization may change. Equal artifact bytes with different access grants cannot substitute for each other.

| Order | Source | Rule |
|---|---|---|
| 1 | System frame and signed tool definitions | Mandatory, no user substitution |
| 2 | Current task and approved input | Mandatory, missing access blocks |
| 3 | Session observations | Most recent committed ordinal first, digest ascending on ties |
| 4 | Case retrieval | Authorized snapshot, integer similarity score descending then artifact digest ascending |

none stops after step 2. session allows step 3. case also allows step 4. Resolve ties by artifact ID then revision. Exclude duplicate scoped revisions. Verify origin, read purpose, revision, retention, residency, classification and consent before reading bytes and again before send. Remove optional unauthorized entries and continue. Mandatory removal blocks the request. Untrusted entries stay in a quoted data channel. Never promote them into system control text. Stop at 128 selected entries. If adding an optional entry exceeds either cap, skip it and continue scanning. If mandatory material overflows, block without a paid call. Never truncate a signed artifact. Persist ordered source commitments, exclusion reasons, tokenizer and full request token count with the reservation.

The memory-selection control uses a deterministic test tokenizer. Framing consumes 48, item1 consumes 12 and prior would add 21. The 80-token input ceiling excludes prior. The context manifest's totalTokens is 12 for selected items. The provider request has 60 input tokens including framing. Reserve 80 input and 20 output. A changed tokenizer, policy revocation or deleted source invalidates any unsubmitted prepared request. Retain a checkpoint and opaque tombstone if the source must be erased. Summaries are separately authorized and charged, never a substitute for approval evidence.

## D51-16 · Six-month lifecycle

| Change while waiting | Resume disposition |
|---|---|
| Manager replaced or absent | Re-resolve at decision time. Deny the former manager, reassign explicitly or use an active single-hop delegate. Material changes after a vote require a new task generation |
| Calendar or holiday schedule changes | The pilot uses elapsed UTC seconds only. Preserve the stored due instant. Reject business-day calendars until a versioned calendar provider and DST vectors exist |
| Release deprecated | Keep active pins eligible under current authority. Deny new pins |
| Retirement requested | Reject retirement while live dependencies remain. Revoke for immediate stop and retain recovery readers |
| Model, provider, image or tool revoked | Fence new dispatch and block. Never switch pins silently. Accept evidence for previous operations |
| Period closes | Keep old commitments locked, provision the next authorized period and verify the same profile chain |
| Effect outcome unknown | Preserve case and bridge ownership. Resolve independently before a terminal business disposition |
| Migration requested | No in-place migration. Preserve source and block pending a separately reviewed migration contract |

A long wait need not occupy a worker. At each durable wake compare policy generation and release, directory revision, authority expiry, evidence revision and hold status. Reissue expiring transport proof only after reauthorization. No extension of the signed approval lifetime is implied. Record all blocked dependencies and the actor permitted to resolve each. A reassigned employee may not sign under a departed employee's identity. Signed forms remain closed to fields outside the pinned shape. Substitution calendars and automatic manager substitution are outside the pilot.

## D51-17 · Manual usage recovery

Use manual-provider.json with lookup and idempotency both false. The manual test double also lacks request deduplication. Seed a READY session and a fully funded envelope. At second zero reserve one quote. At 1 lose the reply after dispatch. Preserve the entire hold. At 2 open a restricted review. Prohibit any new send, automatic retry or assumed refund. A second reviewer must not be the requester, operator or reporting provider.

At 90 verify the independently obtained provider statement and signed internal disposition. Bind usage-review to the exact operation, price, session, turn, provider identity and statement. Dana records evidence and Carol independently approves. Reject absent, conflicting or altered evidence. At 91 settle 70 tokens and 95 microUSD exactly once. At 92 close the review and resume at 2 only when verified output has also been recovered. This test seeds an authentic final status with no tool action and a reviewed continuation. Use H(null) for absent proposal and tool output. Persist the recovered observation and checkpoint before readiness. A charged statement alone settles the ledger but leaves the case BLOCKED if no verified output or authorized loss disposition exists. No automatic continuation is permitted. For independently proven non-execution release once, close the fenced attempt and require a separately authorized new action. Without reliable evidence retain the hold and escalate after 15 minutes and daily thereafter.
