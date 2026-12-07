# Engineering record templates

Four reusable Markdown templates, designed to complement `TASK.md`, `AGENTS.md` and the `taskgen` skill. Copy a template only when its record is needed; do not require all four records for every issue.

| Template | Use when | Primary record |
| --- | --- | --- |
| `HANDOFF.md` | Work transfers between agents or humans, or a paused task needs durable continuation. | Current state, evidence and next authorized action. |
| `REVIEW.md` | An independent review of a change or artifact is required. | Revision-specific findings and review decision. |
| `DEPLOYMENT.md` | A deployment is planned, attempted or completed. | Authorized target, artifact, execution, recovery and verified outcome. |
| `REPORT.md` | A stakeholder needs a task, milestone or project progress/delivery report. | Audience-appropriate outcomes, risks and decisions. |

## Shared conventions

- Before any shared use, classify and sanitize evidence under the [agent security protocol](../protocols/security.md), then clear the exact payload through its outbound gate. Use repository-relative references and approved restricted storage for private runtime evidence.
- The GitHub Issue is authoritative for objective, acceptance criteria, priority, executor and ownership. `TASK.md` is an Issue-authoring template, not a local task record. Existing project policies define TDD, Git, review and deployment procedures. These templates do not override those policies.
- Prefer native GitHub issues, PR reviews, checks and deployment records where they already provide the required information. A Markdown record may link them instead of duplicating them. Use a standalone file when a durable handoff, external report or auditable deployment record is useful.
- Identify agents using actual IDs under `.agents/profiles/`; humans may be senders, receivers, reviewers or deployers when authorized. Keep task priority (`P0`–`P3`), review severity, deployment outcome and handoff state separate. Do not automatically create new GitHub labels from record states.
- Use exact revisions and timestamps when the evidence depends on them. Store full logs in appropriate restricted artifacts and link only useful evidence; redact credentials and sensitive data. Use audience-approved sources for external reports.
- Remove irrelevant sections, unused placeholders and HTML authoring comments in completed records. Keep meaningful unknowns, failures, missing checks and blockers visible. Do not require a separate record for a trivial transfer or review if the corresponding issue or PR already captures the necessary evidence.
- No record grants new authority to modify code, merge, deploy, publish or access private resources. Do not mark a task Done from an isolated review, deployment or status report; use the task's actual acceptance criteria and repository policy.

## Suggested placement

```text
.agents/
  templates/
    TASK.md
    HANDOFF.md
    REVIEW.md
    REPORT.md
    DEPLOYMENT.md
```

This location is a suggestion, not a harness-specific requirement. Keep one canonical template per document type; link it from existing project protocols. The four files do not modify TaskGen, GitHub labels or the existing TASK.md.
