# Mac handoff · v0.2

Owner authorization covers installing v0.2 and enabling it after successful acceptance. Leave Tessora 19 Implement and Tessora 19 Review disabled, and preserve the v0.1 PAUSED file. Never enable the old pilot as a fallback. No automatic merge, release or publication. Do not change repository access, branch protections or system permissions.

## Before installation

Use a separate pinned setup checkout. Review the files and use the existing signed macOS Orca app and CLI, authenticated gh with pagination and slurp support, git, Python 3.9+, Codex and Claude Code. Confirm current login, repository, #18, #19 and [ledger #21](https://github.com/tessora-dev/tessora/issues/21). Confirm no second host, active manual owner or conflicting automation. The live #19 head and base must match the first ticket and policy. If changed, report the mismatch and wait for revised dispatch. Do not replay the previous review.

Inspect the original private workspaces.json and Orca entries locally. Reuse the two independently verified workspaces only while v0.1 stays paused. Verify each stable selector using the installed CLI and match to the actual root. Do not post personal paths. Require clean checkouts, the matching implementation branch, isolated reviewer workspace, existing restricted permissions and working CLI access. No secrets in a checkout. Existing unprotected branches remain a risk. If permissions cannot be constrained to the authorized scope, hold activation and report the blocker. Do not disable safeguards.

## Install disabled

From the new setup checkout substitute the real stable IDs and absolute worktree roots.

```sh
set -e
OPS="$HOME/Library/Application Support/TessoraAgentOpsV2"
OLD="$HOME/Library/Application Support/TessoraAgentOps"
test -f "$OLD/PAUSED"
orca automations list --json
python3 -B -m unittest discover -s .agentops/tests -v
python3 .agentops/scripts/setup.py --implement "$IMPL_ID" "$IMPL_PATH" --review "$REVIEW_ID" "$REVIEW_PATH"
python3 .agentops/scripts/setup.py --implement "$IMPL_ID" "$IMPL_PATH" --review "$REVIEW_ID" "$REVIEW_PATH" --install
Q="$OPS/bundle/scripts/queue.py"
python3 "$Q" status
python3 "$Q" inspect
```

Verify both new disabled schedules against the generated prompts, CLI environment, Python and gh paths, selectors, cron, timezone and 55-second precheck. Confirm manual runs cannot claim while paused. Check scripts with `check implement` and `check review` directly. Exit 1 is expected while paused, 0 is eligible and 2 is error. Do not use Run now. Confirm existing v0.1 remains untouched. If registration fails halfway leave PAUSED in place and inspect the two new schedule names before retrying.

## Activation and acceptance

1. Inspect #21 before writing. If an owner pause is in effect, resolve with the owner. If acceptance checks pass post exactly one fresh standalone line `AgentOps v0.2 ENABLED` on #21. Do not append any signature. This permits cloud coordination. Keep the local pause until the final steps. Do not post this marker on a failed install.
2. With the local pause still set run `python3 "$Q" inspect`. The expected first candidate is the #18 implement ticket. No duplicate review of 81c027d. Confirm its SHA, current role and ownership. The old manual session must not resume implementation.
3. Enable only the two new schedules using their actual IDs with `orca automations edit "$NEW_REVIEW_ID" --enabled --json` and `orca automations edit "$NEW_IMPL_ID" --enabled --json`. Verify both. Then run `python3 "$Q" resume`. Do not invoke claim manually. A scheduled agent must claim once and ACK on #21.
4. Observe the scheduled trigger, duplicate suppression and reviewer idle state. Post a summary on #21 and link from #18 with installation SHA, actual schedule status, observed head, check results and any blocker. Confirm a real Claude handoff only after a new candidate and its ACK exist. No artificial commits for testing.
5. On a failed activation after the marker post a standalone `/tessora-v2 pause` on #21 and immediately run `python3 "$Q" pause`. Disable both new schedules and report the failed step. For a normal pause use the same procedure. A pause stops new claims only. Reconcile any active work with the owner before recovery. Resume requires clearing both the local pause and any ledger pause.

## Results

The role prompt posts a top-level evidence comment with the exact header and runs finish from its assigned workspace. Formal review IDs are different from conversation comment IDs. Read the installed prompts before resolving a failed report. Never replay an ambiguous write. Keep all remote work intact. Follow the README for recovery.
