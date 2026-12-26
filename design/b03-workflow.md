# B03 workflow profile

This page describes the original sequential fixture. See
[orchestration 0.9.0](stabilization/orchestration-0.9.0.md) for the
current reader, mixed parallel scopes and published child workflows.

This example requires the procurement domain pack. Set `TESSORA_DOMAIN_PACK=procurement` on the lab server and CLI. See [Domain packs](domain-packs.md) for compatibility and setup.

Apply migration 006 after the evidence migration. The scheduler calls `Store.Tick` for its configured tenant and namespace. Each invocation locks one due run or settled child barrier, or queues one aged signal alert. Restarting the scheduler needs no reconstruction of in-memory timers.

## Review a shipment

Run `TESSORA_DOMAIN_PACK=procurement go run ./cmd/tessora validate examples/shipment.yaml`. For the complete synthetic flow use `tests/integration.sh -v -run '^TestT2[01]$'`. The tests provision the directory, object storage, case owner, mandate and synthetic sessions. The loopback Compose demo does not provision an OIDC organization.

Use the authenticated case owner as the start principal. Supply the current case ID, numeric revision, PO reference, canonical whole TWD amount string and currency in the execution input. The owner and unit come from the database. An example input follows.

```json
{"caseId":"case1","revision":1,"poId":"po7","amount":"50000","currency":"TWD"}
```

The optional lab shipment endpoint is `POST /v1/namespaces/lab/signals`. Configure the scheduler with a base64 Ed25519 public key in `TESSORA_SHIPMENT_PUBLIC_KEY` and the dedicated bearer in `/server/shipment`. Provisioning creates the bearer. Keep the signing key with the source. Sign tenant, LF, namespace, LF and the exact JSON body bytes. Send the base64 signature as `Signal-Signature` and the event ID as `Idempotency-Key`. The endpoint derives the source identity from its configuration.

```json
{"eventId":"shipment7","caseId":"case1","revision":1,"correlation":"poId","reference":"po7","payload":{"receipt":"sealed7"}}
```

Facts expire after 45 elapsed days. The scheduler alerts on unmatched facts after 24 hours. An early fact and a later subscription serialize on the same scoped key. Only the first eligible unconsumed fact advances a visit. A return requires a new visit and a fresh fact. A cycle requires explicit budgets on every participating node, at most 100 each and 1024 visits per scope. Exceeding the budget opens LOOP_LIMIT.

Manager and procurement reviews use the existing human inbox and decision API. Return and reject require a comment and an explicit edge. The evidence digest includes the release, visit, current document, amount, currency, available policy results and receipt references. At 24 hours a reminder enters the outbox. At 48 hours a manager review can move to the next manager with a valid mandate. Missing eligibility or no configured escalation path opens an incident. These notifications use the NOTIFICATIONS stream. No timer signs.

## Decisions and child scopes

- `procurement.award@1.0.0` binds amount and currency and exports role on ok. The embedded award table uses UNIQUE. `procurement.route@1.0.0` binds role and selects none, head or executive.
- `procurement.supplement@1.0.0` binds the booleans overrun, restricted and software. COLLECT returns roles in finance, privacy and legal order. Determining the required roles does not complete their reviews.
- A call binds text. A map binds items, a list of up to 16 strings or bid objects. The fixture projects only the vendor label from a bid. Each child runs a separate locked workflow using `lab.echo@1.0.0` or `lab.length@1.0.0`. Exports are text or length. Map returns results in original index order. All children must succeed. The default deadline is 24 hours. Children are pure and have no external grants or independent spending authority.

This slice supports sequential extended graphs. Parallel fork and join remain in the M1 profile. Mixed forks, threshold maps, arbitrary child imports, production calendars, agents and financial effects are outside this fixture. The full procurement graph remains unsupported.
