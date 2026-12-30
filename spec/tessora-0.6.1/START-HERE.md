# Start here · Tessora v0.6.1

## Pick your entry point

| Task | First document | Next step |
|---|---|---|
| Begin GitHub issue #1 | [Agent instructions](AGENTS.md) | Compare the checkout with [the source review](Gap-Analysis.md) |
| Understand ownership | [Architecture](ARCHITECTURE.md) | Review [the decisions](DECISIONS.md) before changing a boundary |
| Plan implementation | [Status](IMPLEMENTATION-STATUS.md) | Use [the roadmap](ROADMAP.md) and [work cards](AI-Development-Plan.md) |
| Locate contracts or tests | [Specification index](SPEC-INDEX.md) | Open the relevant profile and its own verifier |
| Audit this distribution | [Edition](edition.json) | Verify the three manifests below |

## Verify before use

Obtain the consolidated ZIP digest from the authenticated issue. Compare it with the downloaded file before extraction. In the extracted directory run the following read-only checks on a system with sha256sum.

~~~sh
sha256sum -c SHA256SUMS
(cd spec && sha256sum -c SHA256SUMS)
(cd spec/frozen/tessora-0.4.7-errata-2 && sha256sum -c SHA256SUMS)
~~~

Stop on a mismatch. Compare against an independent trusted baseline when a gate requires it. Rechecking the same tree against itself cannot establish independent evidence.

## Resolve apparent conflicts

- **Current planning** comes from the root Gap-Analysis.md, AI-Development-Plan.md and tickets.json. W08 was completed as a static review of one commit. Refresh it if the checkout moved.
- **Contract authority** lives in spec/edition.json and its listed profiles. Apply spec/engineering/docs/execution.md for integration precedence. Within the frozen boundary use the frozen release as published.
- **Historical evidence** includes spec/planning/gap-analysis.md and the source-access warning in spec/README.md. They describe the earlier access state. Do not reopen the old blocker solely because those preserved files say BLOCKED.
- **Path rules** distinguish the source checkout from this package. Source references with #L point into the pinned GitHub tree. Resolve ticket inputs and target paths from spec/. Resolve a profile's fixture and schema paths from that profile. Write reports outside the extracted package.
