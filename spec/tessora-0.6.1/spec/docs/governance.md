# AI governance, authority and accounting

## Model and tool controls

Default deny. Compute effective permission as the intersection of live tenant and namespace policy, release ceiling, actor or service authority, case classification, session limits, selected capability grant, deployment posture and current provider policy. A narrower live policy takes effect immediately. A wider later policy cannot expand a pinned release. Verify policy version and image revocation before reservation, dispatch, retrieval, tool invocation, review, result acceptance and resume. A missing required authority fails closed.

| Risk | Enforcement point | Required outcome |
|---|---|---|
| Unknown model, changed version or price | Registry and metering gate | Block before spending. No silent substitution |
| Region, training or classification conflict | Context builder and egress adapter | Withhold data, quarantine conflicting output |
| Tool invented by a model | Proposal validator | Deny unknown digest, schema or permission |
| Indirect prompt injection | Retrieval and proposal policy | Mark source untrusted, prohibit authority changes and require review on risk |
| Protected write | Case coordinator and existing effect service | Independent human approval, immutable intent and verified receipt |
| Policy disable or model revocation | Every new admission | Fence new sends. Preserve evidence capture, settlement and safe cancellation |

Policy review is scoped to one pending proposal digest. The reviewer is an independent human with current permission and fresh assurance. An allow decision removes only the review blocker. Revalidate all other guards. A deny terminates that proposal. No human can override an absolute data residency or prohibited-tool rule through an ordinary review. An AI agent cannot approve, delegate, edit policy, increase a budget, assert a trusted business fact or sign its own recommendation.

Resolve tool arguments against the exact input schema before dispatch and the response against the pinned output schema before context reuse. Limit retrieval count, response bytes, timeout and aggregate calls per session. Bind egress to the deployed adapter's allowlist and isolation boundary. Exclude arbitrary URLs, raw credentials and dynamic executable content from tool arguments. A read capability with material side effects must be classified protected. When status is uncertain, keep the original operation identity through recovery.

## Hierarchical accounting

Use nonnegative checked integers for tokens, microUSD and paid model calls. A microUSD is one millionth of a US dollar. The pinned rate multiplies input and output tokens independently and adds the fixed fee once per model request. Count input and output including provider-billed categories. Do not use a mutable price lookup to settle an earlier call. Reject an adapter that cannot bound billing or attribute a call before admission. Use wider exact intermediates and reject values outside the published safe integer range.

For each budget and dimension d maintain

```text
available[d] = limit[d] - spent[d] - reserved[d]
quote.tokens = inputCap + outputCap
quote.microUSD = inputCap * inputRate + outputCap * outputRate + fixed
quote.calls = 1
actual.microUSD = inputTokens * inputRate + outputTokens * outputRate + fixed
```

The tree is immutable during a session. Require a root, a single parent per non-root, no cycles, the ordered scopes in accounting.md and new child ceilings within parent ceilings. A child's limit constrains spending and does not reserve that entire allowance. Under the global lock order validate every ancestor, reserve the same quote in each and bump each version once. Commit the postings across all ancestors atomically. The controller separately commits the turn, audit and outbox after verifying the reservation receipt. A sibling cannot consume a reservation. Do not sum the parent and child rows to calculate total usage. Report the root total or disjoint leaves.

| Transition | Atomic mutation per ancestor |
|---|---|
| New reservation | Add quote to held, retain original pricing and command key |
| Proven unsent cancellation | Remove held quote once, mark RELEASED and close this turn |
| Verified usage | Remove held quote, add actual tokens, actual cost and one call to used |
| Missing or inconsistent receipt | Preserve reservation. Suspend that operation and reconcile |
| Duplicate settlement | Return previous disposition with zero delta |
| Actual exceeds bound | Stop controller and provider route, quarantine excess in separate liability evidence, escalate for authorized reconciliation. Never discard real usage or silently raise caps |

A cap cannot be increased via resume. A new approved funding envelope requires a separately audited policy and session disposition. The funding service may allocate or top up the period instance inside signed ceilings. Preserve all outstanding commitments. Never grant a refund on a timeout or while usage evidence is absent. Count billed failed calls. A second confirmed request is an incident even when its content matches a prior result.

### Worked example

The fixture quote is 100 tokens, 145 microUSD and one call. Actual usage is 70 tokens and 95 microUSD. A commit releases the 30-token and 50-microUSD remainder. After 40 calls usage is 2800 tokens and 3800 microUSD. The parent limit is 10000 tokens. A sibling fixture consumes 7190 tokens of its own allocation, leaving ten. The child still has 2200 tokens, but the next 100-token reservation fails at the root. In the independent successful schedule, 41 calls consume 2870 tokens and 3895 microUSD.

## Operational controls

Require a risk review before enabling any new model, provider, tool, retrieval source or materially changed system prompt. Review the signed release, capability permissions, redaction samples, prohibited actions, evaluation corpus and a tested kill switch. Record the human decision, reason, target hash and expiry. Disable admission on revocation. Re-enable only with independent evidence and a higher policy generation.

The pilot permits public and internal data under the supplied policy. Confidential data requires an approved separate profile. Unclassified or restricted data fails closed. Record consent, provider region, retention and training prohibition in controlled configuration. Apply the shortest applicable data retention window to ordinary prompt and response material, with the fixture policy limiting retained data to 30 days. Preserve required audit evidence under independently authorized retention holds. Block deletion while held. Store evidence digests and issuer references separately from sensitive bytes. Redact user-facing explanations and disallow raw prompt or response logging.

Monitor held cost age, actual versus reserved, policy denials, tool refusal, unknown usage, duplicate charges, retrieval scope violations and approval reversals. Page on any confirmed duplicate send, negative headroom, cross-scope disclosure or successful action after revocation. Pilot admission requires zero such failures across the adversarial suite, no unresolved high-risk leakage and reconciliation of every charged request against independent billing evidence.

## 0.5.2 integration

For route quarantine, independent adjudication and excess settlement use settlement.md. Registry policy bootstrap is specified in queries.md.
