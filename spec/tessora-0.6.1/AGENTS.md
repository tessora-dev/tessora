# Codex handoff · Issue #1

Use this document alongside the source repository's AGENTS.md and the [current issue](https://github.com/tessora-dev/tessora/issues/1). Keep the extracted package read-only and separate from the product checkout. Follow the explicit issue scope if a historical backlog suggests a different starting task.

## Phase 1 only

1. Verify the distribution using [START-HERE.md](START-HERE.md). Record the checkout HEAD, branch, tooling and existing changes. Compare the reviewed revision against source-index.json. If main moved, refresh affected links and dispositions. Preserve unrelated edits.
2. Read [Gap-Analysis.md](Gap-Analysis.md), [AI-Development-Plan.md](AI-Development-Plan.md), [tickets.json](tickets.json) and [traceability.json](traceability.json). Replan all 18 streams with dependencies, risk and evidence. Distinguish implementation status from target acceptance. Continue with the two slices below.
3. **PR 1** adds reproducible contract inventory and route-parity tests. Exercise execution-only and full fixture compositions. Compare both directions. Test conditional mounts and distinguish denial from an absent route. Recheck resolveIncident and the three historical checksum mismatches. Preserve the old sums. Do not alias the purchase action or change production routes.
4. **PR 2** adds the offline verifier slice under [the verifier contract](spec/engineering/acceptance/verifier.md). Keep tessora validate compatible. Cover archive integrity, schema and API controls, signature mutations, history commitments and the two research input maps. Use disposable copies for negative controls. The profile input for --root is the expanded spec/ directory. Verify the outer package separately. Use an independently supplied baseline for frozen comparison.
5. Return reproducible commands, source pin, changed paths, environment, evidence digests, failures, blocked prerequisites, rollback and next unblocked task. Use separate commits if two PRs are unavailable. Stop after Phase 1.

## Guardrails

- Preserve all 571 frozen files, old readers, signatures, authority boundaries and migrations. A conflict with a frozen invariant requires a failing fixture and review.
- Run the [legacy checks](AI-Development-Plan.md) and new tests in isolation. Keep live providers and secrets out of fixtures. Record unobserved tests as NOT_RUN. For executed verifier suites use the specified PASS, FAIL and BLOCKED outcomes.
- Separate offline chain verification from runtime replay. A missing dependency cannot produce a pass. Database and integration drivers, production changes, deployments, merges and subsequent phases are outside issue #1.
