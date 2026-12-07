# Independent review

Apply the [agent security protocol](security.md) to the reviewed revision and every review payload before sharing. Protected or unclassified data, missing required outbound protection and bypasses are blocking findings; report only sanitized evidence and repository-relative locations, never repeat a leaked value. Inspect exact outgoing commits/identities and relevant artifact contents/metadata; approval after publication cannot substitute for the outbound gate. Policy and gate changes require independent review before adoption.

Review consequential behavior, security, persistence, shared contracts and agent operating-rule changes before final acceptance/integration. Use an independent reviewer who did not author the reviewed change; changing role names does not create independence. Small wording/formatting edits may use direct verification unless the task requires review.

In this single-owner project, a separate reviewing agent can satisfy independence. This does not imply a second human, second GitHub account or native GitHub approving review. Do not create those requirements from the word "independent". Record revision-specific review evidence in the PR and follow live repository rules; if an unexpected rule requires another account, investigate its source and owner intent rather than inviting collaborators or bypassing it.

Provide the task/criteria, exact revision or accessible local change, verification results and material limits. Review the actual change and affected callers/contracts. Check correctness, regressions, input and secret handling, missing-data behavior, test quality and relevant performance. For docs, check executable guidance, local references and consistency with the specification. Do not demand unrelated refactors or block on personal style.

Report real findings with a precise location, observed evidence, impact and smallest required correction. Match [REVIEW.md](../templates/REVIEW.md):

- `BLOCKER`: critical security, data loss or severe correctness risk; blocks approval.
- `MAJOR`: material defect or failed required acceptance criterion; blocks approval.
- `MINOR`: non-blocking improvement or low-impact defect.
- `NOTE`: informational or optional suggestion.

These are finding severities, separate from task priority P0–P3. Findings that violate a mandatory acceptance criterion require correction even if the edit is small.

Return `APPROVED` when required scope/evidence is sufficient and no blocking finding remains; `CHANGES_REQUESTED` for a blocking defect; `BLOCKED` when access, revision, evidence or a decision prevents adequate review. State inspected checks separately from checks you ran, and disclose limitations. Include known defects even if review is blocked.

Independent verification means reproducing relevant acceptance checks or inspecting traceable results/CI for the actual revision; do not simply repeat the author's claim. The same independent reviewer may supply this evidence; a second testing handoff is not automatically required. Material fixes need review of affected changes before relying on approval. If independence is unavailable, report the missing gate and leave final acceptance pending; self-checks remain useful evidence.

Use the PR review or a concise record based on REVIEW.md; do not duplicate both by default. Review approval does not grant merge/release authority or prove integration.

## After the review decision

For `CHANGES_REQUESTED` or `BLOCKED`, identify the correction or missing evidence and leave acceptance/merge pending. For `APPROVED`, record the reviewed revision, verification and any non-blocking findings, then route the change to the integration owner through the [PR and merge flow](git.md#deliver-approved-changes). Under the owner's standing authorization, that owner creates or updates an English PR targeting `main` and merges after the live PR gates pass, without another permission request. If the reviewer is also assigned integration, they may perform those delivery steps while preserving independence from authorship. New material edits require review before using the approval again.
