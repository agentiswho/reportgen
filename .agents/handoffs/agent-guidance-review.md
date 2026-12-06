# Review handoff — simplify agent operating guidance

- **Task:** User request to make `.agents` practical for delivering ReportGen without overengineering; preserve the user's TaskGen and template edits.
- **From → To:** `software-engineer` → intended independent `code-reviewer` or human reviewer; no receiver is claimed to be assigned/running.
- **State:** READY_TO_RESUME for review; final acceptance is pending.

## Current state

Local changes simplify startup/context loading, task ownership, verification, review and optional records. Six profiles now describe distinct engineering responsibilities. Product summaries no longer impose a past bootstrap-only scope on future work or assert unverified GitHub state. Historical issue/acceptance mappings are retained and explicitly marked unverified.

- **Work reference:** Current uncommitted workspace on the unborn `main` branch; there is no commit/PR to cite. Review the accessible final files, and recheck the work state before issuing a decision.
- **Changed scope:** [AGENTS.md](../../AGENTS.md), [.agents/README.md](../README.md), [protocols](../protocols/), [profiles](../profiles/), relevant [knowledge summaries/plan](../docs/README.md), local handoff/report indexes and [STATE.md](../memory/STATE.md).
- **Preserved scope:** The complete supplied product specification, TaskGen, all templates, optional Graphify/TestGen guides, requirement index, glossary and all product directories.
- **Remaining:** Independent review/verification and any separately required integration. No commit, push, remote issue update or release has been performed.

## Next action

Review the changed operating guidance against the user request and specification, especially §§5–8, 39–45. Check that ordinary implementation can proceed without artificial role/tool/issue prerequisites, while consequential changes still need real acceptance evidence, independent review and required integration. Exercise the instructions against a small code change, docs-only change, unavailable GitHub, blocked dependency and CLI release scenario. Do not treat this handoff or the author's self-checks as approval.

Use the [review protocol](../protocols/code-review.md) and report actual findings/limitations and a revision-specific decision. This transfer grants no additional delegation, repository mutation or publication authority.

## Evidence and verification

- **PASS — author checks:** Python path validation checked 84 local Markdown link targets across 54 Markdown files; none was missing. Scope/format checks covered 33 changed existing files and this one new handoff, with no deleted original Markdown files or unexpected edits.
- **PASS — preservation:** Byte comparisons against a pre-edit local baseline confirmed all 12 protected Markdown files unchanged: six templates, three skills, the master specification, requirement index and glossary. The delivery guide retained all 135 occurrences of historical issue URL references. The user's TaskGen file was preserved exactly, including its pre-existing lack of a final newline; formatting checks applied to edited/new files.
- **PASS — author consistency walkthrough:** Direct docs work can proceed without an issue/Go tests; an implementation owner writes behavioral tests; unavailable GitHub/optional tools do not block unaffected work; real prerequisites block only dependent work; CLI publication still requires its applicable evidence/authority; missing independent review remains a pending gate. This is self-verification, not independent review.
- **Observed limitation:** `gh repo view`, issue list and PR list could not resolve the configured repository in this CLI context. Historical remote state and approvals remain unverified.
- **Not applicable:** Application RED/GREEN tests; this change edits operating documentation and no Go module exists in the inspected workspace. Follow the documentation checks in [TDD](../protocols/tdd.md).

## Review boundary

The author has performed the edits and cannot provide independent approval. Keep the missing review/verification gate explicit until an independent reviewer checks the actual accessible revision. If material edits follow, recheck affected guidance before relying on an earlier review.
