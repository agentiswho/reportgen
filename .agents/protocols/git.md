# Git and shared work

Apply the [agent security protocol](security.md) before any commit or external write. Standing delivery authority is conditional on its outbound gate; neither a draft PR nor later CI/review replaces pre-publication clearance. If runtime enforcement is unavailable, use its bounded single-owner maintenance exception only when every condition passes; otherwise use its human-reviewed, exact-payload fallback. Do not bypass the gate with Git, `gh`, another connector or a delegated agent.

Before edits, inspect `git status --short`, the current branch and any existing diff. Untracked files are existing work too. Preserve user changes and coordinate overlapping files. With no initial commit, HEAD-based diffs/logs are unavailable; inspect files directly or keep a temporary baseline without staging everything.

Use an existing assigned branch/worktree when appropriate. If creating one is needed and supported by the repository state, prefer `codex/<issue-number>-<short-description>` or `codex/<short-description>` without an issue. Do not require a new worktree for an isolated documentation fix or invent an issue number. Keep shared working-tree mutations sequential unless file ownership is clear.

Before an authorized commit or PR:

- Review the exact changed/untracked paths and exclude unrelated files, secrets and generated clutter. Stage explicit paths rather than everything by default.
- Classify and inspect the exact staged blobs, paths, messages and author/committer identities before committing. Before push, inspect every outgoing commit/reference, including historical blobs and metadata, LFS and attachments; the latest diff is insufficient. Use an owner-approved GitHub noreply or service identity; verify the exact identity without printing personal email or changing global configuration.
- Apply the outbound gate to the final PR title/body, diff, reviews and any Issue/comment payload as well as Git data. Bind clearance to the exact content, destination and operation; changes require revalidation. Use a scoped publisher, read back authorized results and keep only sanitized evidence.
- Run applicable verification and inspect the final diff. If CI or independent review is required but missing, disclose it and keep the delivery pending.
- Reference the issue when one applies; do not create one when the user explicitly requested work without task authoring. Write the PR title and description in English. Explain the problem, resulting behavior, material tradeoffs and actual validation concisely; use the [PR template](../../.github/PULL_REQUEST_TEMPLATE.md).

Commit, push, PR creation, merge, tags and release follow the authority already granted for the task; local editing does not imply publication authority. Do not ask again for an already authorized step. Use closing keywords only if merge will satisfy the issue's completion gates; otherwise use a non-closing reference.

Never discard or overwrite others' work, force-push, reset destructively or resolve conflicts blindly. Investigate conflicts and preserve the original state before asking for a decision that cannot safely be resolved. No GitHub status, PR, check or merge is claimed without observing it.

## Checkpoint unfinished work

Before review, transfer to another agent/session or a planned stop with unfinished work, preserve the actual working state using the simplest authorized mechanism: a scoped branch commit accessible to the receiver, an accessible PR, a verified shared worktree, or a sanitized patch/equivalent artifact in approved restricted storage. A local commit is durable locally but does not establish access from another environment. Publication is not required for every checkpoint; all commits and transfers still follow the security gate.

Identify the exact revision or artifact (and any uncommitted delta), verification status, remaining work and next concrete action in the existing Issue/PR or necessary [handoff](handoff.md). Verify that the intended receiver can resolve/read that state through an authorized mechanism; a branch name or written handoff alone is insufficient. Shared uncommitted work must remain stable during review, or changes invalidate the reviewed content. If access cannot be established, retain what is safe locally and report the missing access/artifact without claiming review-readiness. On resume, investigate [recovery](execution-loop.md#recover-interrupted-work) before rebuilding.

## Deliver approved changes

The owner's standing authorization in [AGENTS.md](../../AGENTS.md) covers commit, push, PR creation and merge of assigned repository work. The implementation/integration owner carries this flow through; an independent reviewer may carry it through when assigned integration, but must not edit the change and approve those same edits. A review decision alone is not authorization for unrelated work or release.

1. Complete applicable acceptance checks and obtain independent `APPROVED` review and verification where required. Tie the decision and evidence to the exact commit or accessible change. Resolve every blocking finding; missing evidence is a pending gate. A draft PR may host review/CI earlier, but must disclose outstanding gates.
2. Commit only scoped files on the work branch, push with `gh`/Git as appropriate, and create or update a PR with base `main` using `gh pr create` or `gh pr edit`. Reuse an existing PR for that branch. Use an English title and description explaining why the change is needed, what it does, the linked Issue when applicable, checks actually run and material limits. Do not treat a commit message alone as the PR description.
3. Before merge, inspect the live PR head SHA, base `main`, diff, review decisions/threads, check results, mergeability and applicable repository rules. Confirm that approval and verification cover the current head; re-review affected changes after material revisions. Wait for required checks and approvals, fix failures and resolve blocking feedback. If this scope has no CI configured, record that fact and use the applicable direct checks; absence of CI is not evidence that CI passed. An independent agent review is not a substitute for a GitHub approval required by repository rules.
4. When all gates pass, merge with `gh pr merge` using an allowed repository merge method and `--match-head-commit <reviewed-head-sha>`. Do not use `--admin`, bypass protections, dismiss reviews to force a merge, or push directly to `main`. If a conflict, missing permission or unmet rule prevents merge, preserve the PR, report the exact blocker and continue only unaffected authorized work.
5. Read back the PR's merged state, merge commit and base branch before reporting completion. Report the PR link, verification and any remaining limits in Persian. Update/close an applicable Issue only if authorized and its completion gates are satisfied; do not create a task to record direct execution.
