# Git and shared work

Before edits, inspect `git status --short`, the current branch and any existing diff. Untracked files are existing work too. Preserve user changes and coordinate overlapping files. With no initial commit, HEAD-based diffs/logs are unavailable; inspect files directly or keep a temporary baseline without staging everything.

Use an existing assigned branch/worktree when appropriate. If creating one is needed and supported by the repository state, prefer `codex/<issue-number>-<short-description>` or `codex/<short-description>` without an issue. Do not require a new worktree for an isolated documentation fix or invent an issue number. Keep shared working-tree mutations sequential unless file ownership is clear.

Before an authorized commit or PR:

- Review the exact changed/untracked paths and exclude unrelated files, secrets and generated clutter. Stage explicit paths rather than everything by default.
- Run applicable verification and inspect the final diff. If CI or independent review is required but missing, disclose it and keep the delivery pending.
- Reference the issue when one exists. Explain the problem, resulting behavior, material tradeoffs and actual validation concisely; use the repository PR template if present.

Commit, push, PR creation, merge, tags and release follow the authority already granted for the task; local editing does not imply publication authority. Do not ask again for an already authorized step. Use closing keywords only if merge will satisfy the issue's completion gates; otherwise use a non-closing reference.

Never discard or overwrite others' work, force-push, reset destructively or resolve conflicts blindly. Investigate conflicts and preserve the original state before asking for a decision that cannot safely be resolved. No GitHub status, PR, check or merge is claimed without observing it.
