# Tessora local agent operations

[macOS installation and runbook](orca/setup.md) · [Queue configuration](policies/queue.json) · [Codex role](agents/implement.md) · [Claude role](agents/review.md)

This pilot coordinates **one Mac, one draft PR and two dedicated Orca workspaces**. The control thread is [#18](https://github.com/tessora-dev/tessora/issues/18). Code and review reports belong on [#19](https://github.com/tessora-dev/tessora/pull/19). No GitHub Actions runner, public webhook, database or third-party Python module is required.

Orca starts Codex and Claude on staggered five-minute schedules. A local precheck reads GitHub. The agent must also claim the exact task, even on a manual run. A file lock and durable local state serialize the two roles. A claim survives process exit. No timer silently steals it.

1. The existing Codex session owns the initial repair. The baseline c54238d has already been reviewed. Do not run a second implementer on it.
2. A new eligible PR head triggers an independent review. The reviewer reports changes, verified or blocked against that SHA.
3. Changes hand off to Codex. A new pushed candidate and a ready report hand back to Claude. Verified stops the cycle. Blocked awaits reconciliation. At most three implementation claims are allowed per local queue, including interrupted attempts.
4. Merge and release remain owner decisions. #12–#17 remain design only.

## Boundaries

The control parser accepts exact, unedited commands from the configured GitHub login. Normal comments are not shell input. Since cloud and local agents may share that login, this cannot establish which person or agent posted a command. The two roles are workflow roles, not separate security principals. Use trusted private branches, restricted credentials, protected branches and provider approvals. Do not use this on untrusted PRs or with unrestricted shell access. Use separate identities before relying on independent identity enforcement.

The queue limits **dispatch**, not what an interactive agent can do with its existing credentials. The cap does not enforce token or dollar limits. Set per-provider limits separately. No automatic release, credential installation, changes to protected branches, CI edits or deployment authority are included.

The queue operates only while the Mac and Orca scheduler are available. It does not inject text into an existing terminal, promise to wake a sleeping Mac, or continuously run a cloud ChatGPT session. The next cloud check reads the recorded activity. Review the policy and create a new queue for another PR.

## Offline checks

From the repository root run `python3 -B -m unittest discover -s .agentops/tests -v`. These checks use fixtures for GitHub and workspace state. A live macOS smoke test is required during setup.
