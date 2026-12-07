# Handoff — [Task ID / short title]

<!-- Before shared use, apply the [agent security protocol](../protocols/security.md). Classify the record and audience, use repository-relative paths and sanitized minimum evidence, and clear the exact payload through the outbound gate. Keep restricted runtime evidence outside tracked records; never include raw environment, session or machine context. This template does not grant publication authority. -->

- **Task:** [GitHub Issue link]
- **From → To:** [Profile ID or human] → [Profile ID or human]
- **State:** [READY_TO_RESUME | BLOCKED | DECISION_REQUIRED]
- **As of:** [UTC timestamp]

## Current state

[What has actually changed and what is still incomplete. Link the relevant acceptance criteria instead of restating the task.]

- **Completed:** [Verified work or artifact, with evidence.]
- **Remaining:** [Unfinished work or unmet acceptance criteria.]
- **Work reference:** [PR, branch and exact commit SHA, or document/artifact revision. If applicable, identify uncommitted changes, where they are accessible, and how to resume them.]

## Next action

[The first concrete action the receiver should take, including the relevant path, command or input where useful. State the expected result and the boundary of the handoff.]

## Evidence and verification

- [Check / command → actual result (PASS | FAIL | SKIPPED | NOT_RUN) — evidence link or concise failure/skip reason; identify revision/environment where material.]
- [Other evidence needed to reproduce or validate the current state.]

## Decisions and constraints

- [Non-obvious decision affecting the next step — rationale and source, or explicitly marked proposal.]

## Blocker / required human action

- **Blocked by:** [Missing input, access, decision or failing prerequisite.]
- **Responsible person or role:** [Who can resolve it.]
- **Action and expected return:** [Exact action and sanitized evidence required to resume.]

## Timing

- **Execution window (UTC):** [Started at → ended at, or unknown.]
- **Active effort:** [Measured duration or unknown; optional.]

<!--
AUTHORING RULES
- Required: metadata, Current state, Next action, and evidence appropriate to the work. Omit irrelevant optional sections; combine bullets for simple handoffs.
- Use actual profile IDs from .agents/profiles/ or identify a human role. The receiver can be either. No new assignment authority is created by this document.
- The task/issue remains authoritative for scope, acceptance, priority and ownership. Link durable artifacts; do not copy TASK.md, a complete diff, raw logs or shared protocols. The receiver must have access to the referenced state or be told how to obtain it safely.
- READY_TO_RESUME: the receiver can proceed within existing authority. BLOCKED: a prerequisite prevents the next action. DECISION_REQUIRED: a decision/approval is needed before proceeding. These are handoff states, not GitHub task-status labels.
- Distinguish performed checks from planned ones. Missing evidence is NOT_RUN or unknown, never PASS. Do not expose secrets.
- Include timing only when tracked or required; distinguish active effort from elapsed time. The original task estimate belongs in the issue, not every handoff.
- The receiver validates the referenced revision, scope and evidence before acting. A handoff does not grant authorization or prove task completion.
- Remove placeholders and authoring instructions from the completed record.
-->
