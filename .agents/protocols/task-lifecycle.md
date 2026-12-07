# Task lifecycle

Follow the [agent security protocol](security.md) throughout the lifecycle. Every Issue, comment, label or milestone creation/edit is an external write and requires its outbound gate before sending, including claims and status updates. Use minimal public-safe evidence and a scoped publisher; when runtime enforcement is unavailable, use the protocol's bounded single-owner maintenance exception if eligible, otherwise its human-reviewed fallback. Do not request repeated approval for already authorized, cleared routine updates. Continue safe local work without creating a substitute tracker.

Use this protocol to start, coordinate and finish a bounded outcome. Task authoring and label definitions belong to [TaskGen](../skills/teskgen/SKILL.md) and [TASK.md](../templates/TASK.md); do not maintain a second taxonomy here.

For project/milestone instructions, the [execution loop](execution-loop.md) selects the outcome and returns here for its execution. Resume requests investigate existing work before starting another implementation. A specific Issue or direct request does not authorize unrelated backlog execution.

## Before starting

- Identify the outcome, acceptance criteria, owner and required verification in the GitHub Issue. A direct user request can supply the scope for creating/updating that Issue; do not add a separate planning ticket or local task file for routine preparation. If the user explicitly requests direct execution without task authoring, use the request as the scope, do not create an Issue, and record delivery evidence in the resulting PR. Issue claiming, labels and estimates do not require creating a task for that exception.
- Inspect the current files, relevant requirements and existing work. Resolve overlap before editing shared files. Distinguish prerequisites to start from gates to merge or release.
- Ready means a capable executor can start now: scope is understandable, essential inputs/contracts and access exist, real start blockers are resolved, and success is observable. Optional tools, future library choices and a complete design for the whole product are not prerequisites.
- Assess size by behavior, implementation, integration and verification risk. Keep future scope at Backlog detail; refine execution choices and record the executor's estimate before implementation starts. Include units/range, assumptions, uncertainty and comparable measured history when available; absence of history is explicit.

## Keep one operational record

When managing GitHub work, verify the remote and access with `git remote -v` and `gh repo view`, then inspect the issue, PRs and existing labels before mutations. Maintain remote records only within the request's authority. Reuse equivalent labels/Project fields; follow TaskGen for new issues. Agent role labels are not evidence of an active executor or a GitHub assignment.

In this repository, existing `enhancement`, `documentation` and `bug` labels represent TaskGen's feature, documentation and bug types; do not add duplicate `type:*` equivalents. Other used types and the priority/status/executor/agent/component families use the TaskGen conventions. Apply exactly one equivalent type, priority, status and execution mode, with an agent role only for agent-executable work.

Link prerequisites to real Issues. Use native blocked-by relationships for start dependencies where supported; keep later delivery gates explicitly in the Issue body so they do not prevent useful work from starting. Read back body, labels, milestone and dependency relationships after publishing.

For an authorized claim, confirm the issue is open, executable, not actively owned by someone else, and has no unmet start blockers. Record the active executor and work reference in the issue, then read back ownership and recent activity before edits when possible. Claims are not atomic locks; resolve a conflict with the other owner or coordinator before overlapping edits. An old timestamp alone does not release ownership: inspect recent PR/branch activity and seek confirmation from the executor/coordinator when needed. If exclusivity cannot be established, defer that scope and use sequential coordination. A project-manager session is not needed for an uncontested claim.

GitHub Issues are the only task tracker. The explicit direct-execution exception above does not create another tracker. Do not create `.agents/tasks/`, Markdown task records or another on-disk backlog. TASK.md is an authoring template for an Issue body, not a local operational record. Keep drafts temporary during preparation, then publish/update within the user's authorization and read back the actual Issue, labels and dependencies.

If the repository cannot be verified/accessed, report the exact blocker and request the missing access/target information; continue only unaffected authorized work. Do not fall back to local task files or infer remote state. For a migration, remove the old task folder only after all contents and links have been published and read back successfully.

## Record real state changes

Use the established workflow. When no workflow exists, TaskGen supplies the vocabulary:

- `backlog`: deferred candidate; `planning`: scope or material decisions being resolved; `ready`: executable now.
- `in-progress`: claimed and active; `testing`: verification active; `review`: awaiting independent review; `approved`: required review passed, delivery pending; `done`: scoped delivery gates met.
- `blocked`: an actual unmet prerequisite prevents the next required step. Name the missing result, its impact, who can resolve it and the condition for resuming. Continue unaffected work.

Update states when useful facts change; a small task need not pause at every intermediate label or create a comment for each internal step. Skipping a label never skips its applicable verification or review gate. Keep one current status and executor consistent with the execution mode; preserve history and evidence. Preserve the pre-execution estimate. After execution record only measured effort, elapsed or blocked time, with units and measurement basis; missing timing stays unknown. Compare compatible measurements and use actual history to improve later forecasts, never issue age or update timestamps.

## Finish or transfer

Check the acceptance criteria against the delivered revision. Record checks actually run, material failures/skips, independent review/verification and integration where required. Before review or transfer, establish the [accessible checkpoint](git.md#checkpoint-unfinished-work); inaccessible implementation is not review-ready. For documentation, use the alternative checks in [TDD](tdd.md). A planning, test or research task is judged by its own artifact criteria; it does not require an application deployment.

Close an issue only within authority and after its delivery gates are met. A local implementation is not a merged feature; an approved PR is not a release. If a required gate is unavailable, state what is ready and what remains; do not claim Done. For transfer or abandoned work, leave the [next action and accessible state](handoff.md), and release/update ownership when authorized. Cancellation and duplication are separate from successful completion.

For assigned repository changes, complete the [approved-change PR and merge flow](git.md#deliver-approved-changes) under the owner's standing authorization. A successful review is a delivery trigger: create or update the English PR and proceed to `main` when its gates pass, rather than stopping at a review report. When a gate fails or is unavailable, keep delivery pending and report the exact next action.
