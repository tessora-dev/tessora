# Studio proposals and NewChat cards

Use the [Studio setup](r01-studio.md) and the existing OIDC deployment. All paths below are relative to `/v1/namespaces/{namespace}/`. POST requests need a per-intent Idempotency-Key. Cookie writes require X-CSRF-Token. The existing PostgreSQL inbox stores canonical request digests and results. R02 adds no migration.

## Preview a proposal

Open the starter fork as a designer. Enter “Insert echo before count” in **Design assistant**, select **Propose change**, inspect the staged operations and simulation, then select **Preview diff**. **Apply** submits a separate authenticated patch. Reload on revision conflict.

POST `drafts/{id}/design` accepts a base revision and a short instruction.

```json
{"baseRevision":1,"instruction":"Insert echo before count"}
```

The deterministic offline planner tessora.design@1.0.0 can propose one insertion of an installed echo or length task. It sees IDs, labeled edges and authorized manifest digests. It selects all incoming edges of the named destination. Compilation and simulation check the whole candidate. An invalid wire requires user review. There are no autonomous repair retries, remote calls or provider charges. Requests outside the allowlist are denied. “Add legal review for software licenses before executive approval” checks the pinned supplementary table and reports the existing rule without inserting duplicate work.

Proposals have no publish, signing or effect capability. On drafts with a human or decision node, the server restricts in-place patching to layout edits and pure task insertions. A changed control requires a new reviewed definition. The procurement service checks award evidence again immediately before submission.

POST `drafts/{id}/simulate` runs an existing native draft with explicit mock input. This example fits the starter fork.

```json
{"baseRevision":1,"seed":"example","clock":"2026-12-17T00:00:00Z","mockBindings":{"text":"sample"},"actionScript":[]}
```

Simulation uses the pure reducer and local text stubs. To advance a simulated wait, supply ordered script entries with node, outcome and output. For example, a simulated human action can use `{"node":"review","outcome":"approve","output":{}}`. Unscripted waits remain waiting. The timeline is synthetic. No real task, approval, execution, dispatch or provider intent is created.

## NewChat v1

1. GET `newchat/cards/{id}` with the human session. Render the summary as text. Use the ordinary human task view to inspect authorized evidence before asking the user to decide.
2. After explicit action selection, POST `newchat/cards/{id}/action-sessions` with revision, action and evidenceDigest from the card. The server rereads the task and checks authority. The returned sessionId expires within two minutes and is tied to the authenticated session, task, action, evidence, revision and current authority.
3. Send the sessionId as NewChat-Session alongside the existing human authentication. POST `newchat/cards/{id}/claim` with revision, or POST `newchat/cards/{id}/decisions` with revision, action, evidenceDigest, comment and fields. The initial profile requires empty fields. After a claim, refresh the card and obtain a new action session for a decision.
4. On a lost response retry with the same key, action session and body. A changed body conflicts. If authority expires or is revoked, reread the task before proceeding. Never treat a displayed card as signing authority.

The adapter is a same-origin HTTP integration surface. It does not send chat messages, impersonate users or provision an external bot.
