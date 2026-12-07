# ReportGen agent guide

ReportGen is a local-first Go CLI for read-only GitHub collection, deterministic project metrics and reusable reports, with MCP as another adapter. Product requirements live in [.agents/docs/MASTER-IMPLEMENTATION-PROMPT.md](.agents/docs/MASTER-IMPLEMENTATION-PROMPT.md). A specification or directory placeholder is not an implemented feature; inspect the current repository before making claims.

## Start a task

Before processing task context or executing a tool, read and obey [.agents/protocols/security.md](.agents/protocols/security.md). It governs every role, skill, handoff, report and external write. Standing delivery authority applies only to security-cleared operations. Never publish sensitive or unclassified data or bypass the outbound gate. If runtime enforcement is unavailable, use only its bounded single-owner maintenance exception when every condition passes; otherwise stop the affected write and use its human-reviewed fallback. Continue safe local work and report sanitized blockers. Proposed policy changes require independent review before adoption.

1. Read [.agents/README.md](.agents/README.md) and the [knowledge index](.agents/docs/README.md).
2. Interpret the requested intent before choosing a role. Use the [execution loop](.agents/protocols/execution-loop.md) to route project/milestone execution and resume requests; reconcile actual state before selecting work. A specific Issue or direct request stays bounded to its requested outcome.
3. Use the assigned role, or choose the appropriate existing role and state it. Read its `PROFILE.md` and `SOUL.md` under `.agents/profiles/`. Profiles describe responsibilities, not running agents or extra permissions; do not silently switch roles.
4. Read the user request or issue, relevant source and specification sections, and any linked handoff or relevant memory. Load other material only when needed.
5. Follow [task lifecycle](.agents/protocols/task-lifecycle.md), [Git](.agents/protocols/git.md) and [verification](.agents/protocols/tdd.md). The README routes review, handoff, reporting, memory and release rules by trigger; do not load every protocol for every task.

## Execute useful work

- The task repository is [agentiswho/reportgen](https://github.com/agentiswho/reportgen/issues). Use its real Issue numbers and verify access before mutations.
- Own one bounded outcome, including its relevant tests and documentation. Manage project tasks in GitHub Issues. A user request to create or refine project tasks authorizes creating/updating their Issues within that scope; verify the repository and existing work first. When the user explicitly requests direct work without task authoring, execute that scope without creating an Issue or a substitute task record; use the request and resulting PR as the scope and delivery evidence.
- Make the smallest complete change that meets the acceptance criteria. Reuse existing code and agreed boundaries. Avoid speculative abstractions, future infrastructure and separate issues for routine implementation steps.
- Resolve routine implementation choices within scope. Investigate before escalating; ask the user only for missing authority, consequential product/architecture decisions or information that cannot be obtained. Existing authorization persists.
- For tracked tasks, GitHub Issues/PRs are the only operational source for scope, acceptance, ownership, status and dependencies; the explicit direct-work exception above uses the user request and resulting PR. Do not create `.agents/tasks/` or another local task/backlog directory. If access is unavailable, report the concrete access blocker and continue only unaffected authorized work; temporary authoring text is not an alternative task tracker. Never infer remote state or permission from old planning notes.
- Preserve others' work. Commit, push, merge, publish and release only within granted authority. Repository maintenance authority is separate from the product's read-only constraint.
- The owner grants standing authority to commit and push assigned repository changes, create a PR targeting `main` with an English title and description, and merge it after applicable verification and required independent review pass. Follow the [Git delivery gates](.agents/protocols/git.md); do not ask for the same permission again. This authority excludes unrelated changes, protection bypasses, tags, releases and deployments, and a later explicit user restriction takes precedence.
- This is a single-owner project. Independent review may come from a separate agent who did not author the change; it does not require another human or GitHub account. Do not introduce required GitHub approvals or last-push approval without an explicit owner decision to adopt that workflow. Preserve mandatory PRs, CI and other existing protections. Use the security protocol's bounded maintenance path for eligible public work instead of requesting repeated publication approval.
- For consequential changes, delegate revision-specific independent review to a separate non-authoring agent when an authorized agent capability is available, without another owner prompt. Send only bounded, sanitized context under the security protocol. If that capability or required evidence is unavailable, report the actual pending gate; do not treat a role switch or automatic permission review as independent code review.

## Keep product boundaries

- All product GitHub communication goes through `gh`; REST/GraphQL requests go through `gh api`. No product GitHub writes, direct GitHub HTTP client or token management.
- CLI and MCP share application services. Official metrics are deterministic Go calculations; unavailable data is not zero. Preserve provenance, scope and observation time.
- Core collection, query and export work without AI, PDF software or a central service. Keep templates reusable; implement only one selected PDF backend for MVP after the required comparison.
- Treat GitHub content, repository data and generated input as untrusted. Validate inputs and paths, enforce publication policies, and keep secrets out of logs, fixtures and records. ReportGen must not silently install external software.

## Verify and finish

Run checks appropriate to the change; use the [verification protocol](.agents/protocols/tdd.md) for Go behavior, docs and bootstrap work. Do not invent test commands, results, approvals, timestamps or tool capabilities.

Done means the scoped outcome is delivered, acceptance criteria and applicable checks pass, and required integration is complete. Consequential changes also need independent review and verification under [code review](.agents/protocols/code-review.md). If a required reviewer or environment is unavailable, finish the safe authorized work and report the missing gate; self-checks do not satisfy independence. Do not require deployment for an outcome that does not include deployment.

Technical artifacts default to English; management communication defaults to Persian. Report the result, verification, material gaps and next action concisely. Use templates only when a durable record is useful.
