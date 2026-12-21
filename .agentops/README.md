# AgentOps v0.2 · Tessora dispatch

[Mac installation and acceptance](orca/setup.md) · [Cloud ledger #21](https://github.com/tessora-dev/tessora/issues/21) · [Codex](agents/implement.md) · [Claude](agents/review.md)

This bundle replaces the pilot for new work. Install in parallel with the **disabled** #20 checkout. Never run both versions. No new service, database, webhook, CI job or access grant is required. One designated Mac polls #21 through gh. The cloud coordinator checks GitHub hourly. Orca checks each role every five minutes with staggered start times. The cloud daily summary is read-only. These are polling intervals, not delivery guarantees.

## Starting a task

For a new, bounded, owner-authorized implementation, use a new issue after #21 opened by julianshen. Include a clear goal, allowed paths and acceptance tests. Add the following standalone lines to its body. Replace sample dependencies with completed issue numbers or omit the Depends-On line entirely. Omit Priority to default to P2.

```text
AgentOps: ready
Priority: P2
Depends-On: #24,#26
```

The coordinator discovers these issues and selects the highest priority independent work first. Never opt in untrusted content. Avoid changing scope after dispatch. #18 is the sole legacy exception and only targets #19. Its first v2 job is implementation from 81c027d, already reviewed. The design proposals remain out of scope.

## Protocol

Post each control record as a standalone unedited comment on #21 from the designated login. The full dispatch comment ID is the ticket ID. PR 0 means a new branch from the exact current main. DEPS is a comma-separated list of issue numbers without hash prefixes, or a single minus sign. The SHA is always 40 lowercase hexadecimal characters.

```text
AgentOps v0.2 ENABLED
/tessora-v2 dispatch ROLE ISSUE PR SHA Pn DEPS
/tessora-v2 ack ID
/tessora-v2 done ID RESULT PR SHA
/tessora-v2 pause
/tessora-v2 resume
```

Codex takes implement tickets. A ready result must advance to a new SHA and reference a linked draft PR. Claude takes review tickets for this exact candidate. Changes authorizes a scoped follow-up only when the cloud coordinator checks the findings and emits a new implement ticket. Verified or blocked stops that chain. The coordinator does not reissue a ticket after silence or a lost ACK. Review results never authorize merge or release. Three implementation claims per issue are allowed, counting the first attempt.

One active job per role is allowed on this Mac. A source or PR cannot have two active roles. New issues use dedicated agentops/issue-N branches and sibling worktrees. The local dispatch script validates claims and handoffs. The provider executes the instructions to edit, test, push and open draft PRs subject to permissions. The orchestrator does not automatically provision unlimited workers. Each role examines at most the first three eligible queued candidates per check. Resolve stale tickets instead of letting them accumulate.

## Safety and recovery

Restrict both workspaces to trusted repositories and existing least privileges. Retain interactive approval for operations requiring it. Keep the old schedules disabled and the old local PAUSED file in place. Full shell access, production credentials, changes to permissions, migrations, force pushes, merge, release and automatic closure are outside this setup. No code from untrusted PRs should be executed. The shared GitHub account is a coordination convention, not independent authentication. Neither prompts nor this queue can enforce hard access separation. No branch protection is added.

Never launch a second host on this ledger. The local lock does not coordinate multiple machines. Each claim is persisted before ACK. A crash, an ambiguous write, a changed SHA or missing evidence needs operator reconciliation. Pause the schedules and check #21 plus active.json, provider state, branch, source and evidence. Do not clear an active job by timeout. If its ACK is confirmed, use the original ticket and matching report to finish it once. If done already exists or ACK definitively never posted, archive the local state and resolve only the affected entry with owner supervision. A blocked chain requires owner disposition, never a forged success. No automatic rollback of remote changes.

Run offline tests from the checkout with `python3 -B -m unittest discover -s .agentops/tests -v`.
