# Review — [Task / PR ID]

<!-- Before shared use, apply the [agent security protocol](../protocols/security.md). Classify the record and audience, use repository-relative paths and sanitized minimum evidence, and clear the exact payload through the outbound gate. Keep restricted runtime evidence outside tracked records; never include raw environment, session or machine context. This template does not grant publication authority. -->

- **Task / PR:** [Link to the authoritative task and reviewed change]
- **Reviewer:** [Independent agent profile ID or human; disclose any conflict]
- **Reviewed revision:** [Exact head commit SHA or immutable artifact revision; base revision if relevant]
- **Date:** [UTC timestamp]
- **Decision:** [APPROVED | CHANGES_REQUESTED | BLOCKED]

## Scope and evidence

[What was reviewed against which acceptance criteria, including material exclusions. Reference the task and relevant decisions.]

- [Criterion or check → PASS | FAIL | SKIPPED | NOT_RUN — concise result and evidence.]
- [Material limitation or unverified requirement, if any.]

## Findings

### [F01] [BLOCKER | MAJOR | MINOR | NOTE] — [Specific problem or observation]

- **Location:** [File:line at reviewed revision, criterion, or artifact link.]
- **Evidence:** [Observed behavior, reproduction or relevant code.]
- **Impact:** [What breaks, who is affected, or why this matters.]
- **Required change / suggestion:** [Smallest acceptable correction or optional improvement.]

## Decision and next step

[Explain why the selected decision follows from the evidence and findings. State exactly what must be fixed, verified or supplied before approval, or note any non-blocking follow-ups.]

<!--
AUTHORING RULES
- Required: metadata, scope/evidence, findings (or "No findings"), and decision/next step. Repeat the finding block only for real, distinct findings. Do not manufacture findings.
- BLOCKER: critical security, data loss, safety or severe correctness risk; blocks approval. MAJOR: material defect, failed required acceptance criterion or violation that must be corrected; blocks approval. MINOR: non-blocking improvement or low-impact defect. NOTE: informational or optional suggestion. Severity is not task priority P0-P3.
- APPROVED: required scope was reviewed, mandatory evidence is sufficient, and no blocking finding remains. CHANGES_REQUESTED: a BLOCKER or MAJOR finding requires correction. BLOCKED: required access, evidence, revision or decision is missing and prevents an adequate review; list the missing items. Report all known defects even when review is blocked.
- Clearly separate observations from assumptions. Record checks actually run or inspected, and identify their source and revision. Do not imply you ran a check merely because CI or another agent did.
- Review the submitted change, not the entire project. Link shared standards rather than copying them. Avoid unrelated refactors and style-only blocking findings unless they violate a required standard.
- A new material revision requires review of the affected changes and evidence before relying on approval. Resolve findings with evidence, not just a changed status. Do not approve your own implementation as independent review.
- Approval is not proof of merge, deployment, release authorization or production health. Do not mutate issue status or merge unless separately authorized.
- Remove placeholders and authoring instructions from the completed record.
-->
