# Project execution loop

This protocol connects existing task execution to project-level intent. The current agent owns reconciliation, selection and continuation; the selected implementation owner owns the bounded change and its delivery. Use existing [profiles](profiles.md), not a new orchestrator. Issues/PRs remain the operational source of truth; this loop creates no tracker, runtime service or mandatory per-step record.

## Bootstrap and route intent

Read [security](security.md) first, then the agent/knowledge indexes. Interpret the latest user request with its existing authorization before choosing a role or implementation. State the bounded scope, existing role and execution budget; load only relevant profile/SOUL, contracts and evidence.

| Intent | Route and boundary |
| --- | --- |
| Start/continue the project | Reconcile project state and continue across eligible tasks and milestones until the authorized project outcome is delivered or a stop condition applies. Respect any explicit scope or budget. |
| Work on the next task | Reconcile project state and own one work-item attempt unless the user authorizes a broader loop. |
| Continue until a milestone is delivered | Reconcile that milestone and loop within it until delivered or a stop condition applies, subject to harness limits. |
| Execute a specific Issue | Inspect that Issue, related PRs, ownership and prerequisites; use its appropriate existing profile and [task lifecycle](task-lifecycle.md). Stop at its bounded outcome. |
| Direct user-requested work | Use the request and resulting PR under the existing direct-execution exception; no Issue or substitute task file is required. Stop at that outcome. |
| Resume previous work | Investigate interrupted work and accessible checkpoints first. Resume only its authorized scope; do not infer a project-wide budget from “resume.” |
| Review only | Use [code review](code-review.md) on the specified revision. Return the decision; delivery requires an integration assignment or existing delivery responsibility. |
| Plan/refine backlog | Use project-manager responsibilities and TaskGen when applicable; implementation is not implied. |
| Release/deploy | Use [deployment](deployment.md) for the expressly authorized target/operation. A project-start instruction does not authorize release or deployment. |

For project coordination, use project-manager responsibilities in the current session; do not require a separate manager agent. State a role transition before taking implementation responsibility. Investigate ambiguity first and ask only when a consequential scope/authority decision remains. Do not expand any route into unrelated work.

## Observe and reconcile

At project startup and after meaningful delivery, inspect the relevant local branch, working tree/untracked files, commits and worktrees; verify repository identity/access, remote branches, open Issues and PRs, active ownership, milestone, priorities and dependencies. Include review decisions, current-head checks, integration gates and applicable security restrictions. Inspect pending operating-policy/security PRs for overlap; do not adopt unaccepted policy or overwrite concurrent work.

Use the user-selected milestone; otherwise reconcile the earliest incomplete milestone in the agreed [delivery roadmap](../docs/DELIVERY-PLAN.md) against live Issues/PRs and implementation evidence. Do not start a later milestone merely because it has no dependency. Resolve a material conflict in milestone intent before selecting. When project-wide execution is authorized, reconcile and select the next milestone after delivery; a milestone-bounded request ends at its stated outcome.

Start with active work/PRs and a small candidate set in that milestone, then inspect candidate bodies, claims and native dependencies. Refresh only changed/relevant state after delivery; do not repeatedly fetch the entire backlog. Local files and executed evidence establish implementation. Memory/handoffs are supporting historical context, not live status. In particular:

- A closed Issue does not prove working implementation; an open PR does not imply approval.
- Local tests do not establish remote CI; a role label does not identify a running executor.
- An old claim is not automatically abandoned; a named branch does not establish accessible changes.
- Security instructions do not establish runtime enforcement. Apply the accepted security policy to discovery, delegation, checkpoints and all outgoing payloads at every stage.

If GitHub is unavailable, preserve accessible work, state the access blocker and continue only unaffected authorized local work. Do not infer remote readiness/ownership, claim tasks blindly or create an offline tracker.

## Recover interrupted work

Before restarting reported implementation, inspect available local/remote branches, relevant commits, worktrees, PRs and authorized handoff/artifact references. Resolve the actual revision and uncommitted changes, preserve existing work, and resume the latest accessible relevant state after validating scope, ownership and verification. Fetch only relevant authorized refs when needed; never reset, discard, overwrite or silently recreate another executor's work.

If inaccessible, state what artifact/access is missing, which acceptance criteria cannot be checked, whether another recovery route exists, who can supply it and what safe work can continue. Ask for the smallest reviewable branch/patch or authorized shared access. If recovery is genuinely impossible, propose the smallest reconstruction; obtain owner authorization before rebuilding when it could duplicate/conflict with inaccessible work. Do not repeatedly attempt an unchanged failing recovery operation. An inaccessible implementation cannot enter review-ready state; follow the [checkpoint](git.md#checkpoint-unfinished-work) and [handoff](handoff.md) rules.

## Select and claim

Filter out work outside authorized scope, with unmet start prerequisites, active ownership by another executor, unavailable mandatory inputs/permissions, a required human decision, or unsafe execution. A security blocker excludes affected unsafe actions, not unrelated safe local work. Include recoverable PRs and pending delivery, not only new Issues.

Among eligible work, apply these considerations in order:

1. Actionable critical security or data-loss remediation within authority.
2. Recoverable interrupted work and pending delivery that can safely advance.
3. Work necessary for the current authorized milestone.
4. Work unblocking the next useful product outcome within that scope.
5. Existing priority and dependency relationships.
6. Lower Issue number (or PR number for otherwise equivalent delivery work) as a stable final tie-breaker; prefer the Issue on an equal number.

Verify readiness against actual evidence: distinguish **start prerequisites**, **review/integration gates**, and **release/publication gates**. A later gate is not automatically a start blocker. If documented dependencies and native GitHub relationships materially disagree, investigate and reconcile through authorized task updates before selecting affected work. A backlog label alone does not prevent essential refinement when work becomes executable. Reuse suitable existing tasks; do not generate replacements or issues for routine testing, review, planning or documentation.

Follow the [task lifecycle](task-lifecycle.md) for essential refinement, the pre-execution estimate, claim and status. Preserve original estimates; record measured time only when reliable, never derive active effort from Issue age. For direct work, a concise estimate in the request discussion/resulting PR suffices. Use existing labels/fields; if a needed status is missing, reconcile only that status under existing conventions and authority, with readback, rather than migrating labels in bulk. Check ownership before edits and after claiming when possible; stale ownership requires investigation, not timestamp expiry. Follow [profiles](profiles.md) for one coordinator, integration ownership, bounded non-overlapping delegation and sequential fallback when exclusivity is uncertain.

## Execute through delivery

The normal path is:

```text
BOOTSTRAP → OBSERVE → RECONCILE → RECOVER (when relevant) → SELECT → CLAIM
→ EXECUTE → VERIFY → CHECKPOINT → REVIEW → DELIVER → RECONCILE
→ CONTINUE OR STOP
```

These are control transitions, not new Issue labels or mandatory reports. Recovery may return directly to the needed execution, verification, review or delivery stage of existing work once readiness and ownership are confirmed; it need not restart implementation.

| Stage | Owner, exit evidence and next transition |
| --- | --- |
| EXECUTE | Implementation owner makes the smallest complete change, relevant tests and docs under the task lifecycle. Optional helpers have practical native fallbacks. Proceed to VERIFY. |
| VERIFY | Change owner runs applicable [TDD/documentation checks](tdd.md) against acceptance. Fix failures and repeat affected checks; do not weaken them. On success, CHECKPOINT. |
| CHECKPOINT | Change owner establishes the exact accessible state, checks, remaining work and next action under [Git](git.md#checkpoint-unfinished-work)/handoff rules. Only accessible evidence proceeds to REVIEW. A transfer/stop can require this stage earlier. |
| REVIEW | Independent non-author follows [code review](code-review.md) where required, reproducing checks or inspecting traceable current-revision evidence. Nonconsequential changes use existing applicable direct checks. Apply decisions below. |
| DELIVER | Integration owner completes the existing authorized [PR/merge flow](git.md#deliver-approved-changes), checks live rules, exact head, approvals, threads and CI, then verifies actual integration and task acceptance. Update task state only from observed evidence. Return to RECONCILE. |

Review decisions control the next transition:

- **APPROVED:** confirm the exact current revision is covered, then DELIVER. Material edits invalidate affected approval. An agent review does not replace a native GitHub approval when live rules require it. Missing required CI blocks merge even with approval.
- **CHANGES_REQUESTED:** send actionable findings to the implementation owner, return to EXECUTE, rerun relevant VERIFY, refresh CHECKPOINT and obtain renewed review for material fixes. A profile change cannot provide independence.
- **BLOCKED:** name the missing access, evidence, environment or decision and responsible resolver; preserve the checkpoint and leave acceptance pending. Resolve the gate within authority or consider independent authorized work through RECONCILE.

Keep security clearance separate from engineering review. Every commit, push, Issue update, PR/review, external tool call, delegation, report, handoff and memory write follows [security](security.md). Use its bounded maintenance exception only when every condition passes; otherwise stop the affected write and use its authorized human-review fallback. Do not route around an unavailable gate. This documentation does not implement runtime-wide enforcement.

## Continue or stop

After observed delivery, reconcile affected Issues/PRs, ownership, prerequisites and newly executable work. For a project/milestone request, continue to the next eligible item within scope and remaining budget; do not stop merely because one task shipped. A bounded Issue/direct/review request ends at its requested outcome. A blocked item can be parked with an accessible checkpoint while unrelated authorized work advances.

For project-wide requests, keep selecting eligible work after each task and milestone within the authorized scope and any explicit budget. A progress report, commit, completed task or context compaction is not project completion. Use a supported runtime goal when one is already active or the user explicitly requests one; follow its actual status and continuation controls. This protocol is guidance and does not itself schedule another turn. Never manufacture a continuation by overriding a paused or blocked goal, an interruption, a later user instruction or a security decision. If runtime continuation is unavailable, preserve the checkpoint and report that limitation rather than claiming automatic continuation is active.

For the same unresolved failure, allow at most **two additional evidence-driven attempts** after the initial failure before reassessing/escalating; retry only with changed evidence or a plausible corrective action. Ordinary productive coding/debugging is not repeated failure. Do not retry identical unsuccessful operations, poll continuously, bypass security or weaken checks. Reassessment must change the plan or expose the blocker, not reset the retry count.

Stop or hand control back when the requested outcome/milestone is delivered, budget is reached, no useful executable work remains, a required human decision cannot be resolved, mandatory access/security or independent review is unavailable, continuing conflicts with existing work, the harness cannot safely preserve/continue state, or attempts cease producing meaningful progress. A missing gate stops its affected path; first consider unrelated safe work within the remaining authorized scope/budget. Wait for checks only with bounded, meaningful observation.

Before a planned stop, checkpoint unfinished work and provide a concise [report](reporting.md): observed delivery, actual checks/review/integration, pending gates, accessible work reference and next concrete action/resolver. If a checkpoint itself is impossible, say so without claiming successful transfer. Use existing Issue/PR context; create a handoff or [memory](memory.md) entry only when it adds durable value. No second backlog or time-tracking system is introduced.
