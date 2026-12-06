# Verified checkpoints

## 2026-12-06 — GitHub task migration

- The owner confirmed `agentiswho/reportgen` as the task repository. Repository read/write administration and active organization membership were verified after the earlier access failures; no tasks were published to the personal-account repository.
- Migrated all 63 tasks to [GitHub Issues](https://github.com/agentiswho/reportgen/issues), beginning with [#1](https://github.com/agentiswho/reportgen/issues/1); 9 milestones, intended labels, 93 native start dependencies, 16 linked delivery gates and all 196 acceptance checkboxes were read back successfully. At verification, one Issue had `status:ready` and 62 had `status:backlog`; recheck live state before acting.
- GitHub Issues are the only operational task source by explicit owner instruction. Local task files were removed after verification; [requirement coverage](../docs/REQUIREMENT-COVERAGE.md) retains technical traceability to real Issue URLs. Templates are authoring aids, not an offline task tracker.
- Source-code/docs files remain local/uncommitted; this operation did not commit, push or implement product features. Independent review of the workflow/documentation edits remains pending; author verification is not independent approval.

## 2026-12-06 — local agent-guidance revision

- Observation: the local branch was `main` with no commits; existing workspace files were untracked. Source inspection found directory placeholders, with no `go.mod` or Go implementation/tests. This is a dated observation, not a permanent product-status claim.
- Remote limitation: `git remote -v` pointed to `https://github.com/agentiswho/reportgen.git`; `gh repo view agentiswho/reportgen` and issue/PR reads returned `Could not resolve to a Repository`. Repository existence, permissions, issue state and historical approvals were not verified in this CLI context.
- Operating-guide changes are local and uncommitted. Independent review/verification and any separately required integration remain pending; see the [review handoff](../handoffs/agent-guidance-review.md). No commit, push or GitHub mutation was performed for this revision.

Recheck time-sensitive observations before relying on them. Follow the [memory protocol](../protocols/memory.md); current files and verified task evidence take precedence over a stale checkpoint.
