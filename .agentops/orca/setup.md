# macOS · Orca pilot for Tessora

Use this runbook from the reviewed setup commit in a separate checkout. The domain design and stabilization branches do not need this folder. Never copy credentials into this repository or a prompt.

## 1. Inspect the Mac

- Check macOS 13.4 or later, git, Python 3.9+, GitHub CLI with `gh api --slurp`, and both local CLIs. Check `gh auth status --hostname github.com` and `gh api user --jq .login`. The pilot expects julianshen. Use existing sign-ins. If a login, permission dialog or service limit requires the owner, report the exact blocker without exposing tokens.
- If Orca is absent, use the [official macOS installer](https://orca.dev/docs/install) or, with an existing Homebrew installation, `brew install --cask stablyai/orca/orca`. Bare `orca` is a different cask. Open Orca. Register the bundled CLI under Settings → General → Orca CLI. Verify `orca automations create --help`, `orca automations list --json`, `codex --version` and `claude --version` from the environment Orca will use.
- Use an ordinary account. Keep tool confirmations enabled. Do not set permission bypass flags. Require platform branch protections and constrain the reviewer to reading the private repo and commenting as far as available. A single shared login does not give hard privilege separation.
- Inspect the two role prompts and Python files before installation. A precheck runs from a trusted private copy under the user's Library, independent of PR modifications. Verify the candidate source and worktree hooks are trusted before opening folders. This workflow does not require the Orca GitHub app or GitHub event permissions.

## 2. Bind two local workspaces

Wait for the current manual Codex session to reach a safe checkpoint. Do not switch, reset or duplicate an active worktree. Use `git worktree list` and `orca worktree list --json`. The implementation workspace must be the clean checkout on `codex/issue18-stabilization` at the current published head. Register that existing worktree in Orca. The automated implementer must have exclusive use when enabled.

Create a separate, clean reviewer worktree from the pinned base or reuse an existing dedicated read-only checkout. A detached example from a trusted Tessora clone follows.

```sh
git fetch origin codex/phase6-history-erratum
git worktree add --detach "$HOME/tessora-orca-review" FETCH_HEAD
```

Register it in Orca. The reviewer reads exact GitHub objects at the candidate SHA. Local checkout contents alone are insufficient. Check the two stable selectors with `orca worktree show --worktree "id:ACTUAL_ID" --json`. Match each ID to its absolute path, never use the active tab. Do not use the setup checkout for either role.

## 3. Dry run and installation

From the setup repository root, substitute verified values in this example.

```sh
IMPL_ID='id:REPLACE_IMPLEMENTER'
REVIEW_ID='id:REPLACE_REVIEWER'
IMPL_PATH='/absolute/path/to/current/implementation'
REVIEW_PATH="$HOME/tessora-orca-review"
python3 -B -m unittest discover -s .agentops/tests -v
python3 .agentops/scripts/setup.py --implement "$IMPL_ID" "$IMPL_PATH" --review "$REVIEW_ID" "$REVIEW_PATH"
```

After the dry run succeeds and paths match, repeat with installation enabled.

```sh
python3 .agentops/scripts/setup.py --implement "$IMPL_ID" "$IMPL_PATH" --review "$REVIEW_ID" "$REVIEW_PATH" --install
OPS="$HOME/Library/Application Support/TessoraAgentOps"
Q="$OPS/bundle/scripts/queue.py"
python3 "$Q" inspect
orca automations list --json
```

The installer creates two **disabled** schedules and an independent local PAUSED file. Inspect the saved implement.json and review.json and both Orca entries. Verify providers, stable workspace IDs, prompts, prechecks and Asia/Taipei schedules. Confirm `gh` and login access in both agent shells. Inspect never claims a task. Never use Run now for a test since [Orca manual runs bypass precheck](https://orca.dev/docs/cli/automations).

## 4. Activate and report

Check #18 for the latest local claim. Do not activate two owners of the same branch. If manual repair work is still active, leave the schedules paused and hand over at its next clean, published checkpoint. When both workspaces are idle and the checks pass, use the actual schedule IDs from Orca.

```sh
orca automations edit "$REVIEW_SCHEDULE_ID" --enabled --json
orca automations edit "$IMPL_SCHEDULE_ID" --enabled --json
python3 "$Q" resume
python3 "$Q" check review
python3 "$Q" status
```

Check exits 0 for eligible, 1 for idle or paused, 2 for error. Treat an idle baseline as success. The first persisted check initializes the comment cursor and ignores all historical commands. If a new PR head already exists it queues review. Confirm that head has not already been reviewed manually before enabling. Never enable a duplicate review if it has. In that case record the decision and update the baseline only through a reviewed policy revision.

Verify at least one scheduled tick in Orca, including `skipped_precheck` on idle. Review precheck errors separately. Post a single status comment to #18 with the setup commit, Orca version, schedule names and enabled state, observed head, smoke result, open blockers and next owner. Do not include paths, tokens or account credentials.

## 5. Operations

Post standalone unedited comments on #18 using the current full 40-character PR head. Replace FULLSHA. These are literal command formats. A pause blocks future claims, it does not stop a running process.

```text
/tessora pause 19 FULLSHA
/tessora resume 19 FULLSHA
/tessora review 19 FULLSHA
/tessora implement 19 FULLSHA
```

Use implement only for an explicitly authorized new repair of an already reviewed SHA. A review cannot be repeated on a previously reviewed head. No command is needed for normal handoffs. When a case is already active, do not send a second command. A role must post a new top-level PR conversation comment, then invoke finish with its comment ID. A formal GitHub review ID is a different object. No trailing bot footer on control commands.

For immediate local pause use `python3 "$Q" pause`. To inspect use `python3 "$Q" status` and `python3 "$Q" inspect`. Local resume only clears the local pause. A remote pause requires a fresh GitHub resume command. If necessary stop the agent in Orca. No timeout automatically frees an abandoned job.

For a crash or blocked job, pause both schedules. Verify both terminals are idle, inspect #19, logs, local changes and remote head, then reconcile evidence manually. Use `python3 "$Q" recover FULLSHA --confirm-idle` only after establishing the result. Recovery clears the claim and leaves a remote pause. Post a fresh resume command and, if needed, a separate review or implement command. Recover does not reset the fix limit. A changed base, closed PR, exhausted budget or unexpected owner requires explicit reconciliation. Never delete the ledger to bypass limits.

If registration fails halfway, keep PAUSED, inspect both automation entries and remove only the disabled Tessora entries created by this attempt. Archive the private setup folder and preserve any queue ledger before retrying. To uninstall, pause locally, disable both schedules in Orca, wait for active runs to stop, remove the two schedules and archive the private folder. Never remove a developer worktree or reset the implementation branch as part of cleanup.
