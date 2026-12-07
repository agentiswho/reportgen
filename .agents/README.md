# Working on ReportGen

Start with [AGENTS.md](../AGENTS.md). Use this directory to find the next useful instruction, not as a checklist of documents to produce.

## Choose the role for the outcome

| Role | Owns | Typical result |
| --- | --- | --- |
| [project-manager](profiles/project-manager/PROFILE.md) | Milestone scope, executable tasks, priorities and blockers | A small delivery plan or a reconciled backlog |
| [senior-engineer](profiles/senior-engineer/PROFILE.md) | Consequential design decisions, shared contracts and integration risks | A justified decision or an integration change when assigned |
| [software-engineer](profiles/software-engineer/PROFILE.md) | A working change, its tests and relevant docs | A verified implementation ready for review |
| [test-engineer](profiles/test-engineer/PROFILE.md) | Independent behavioral verification and difficult test scenarios | Reproducible failures or acceptance evidence |
| [code-reviewer](profiles/code-reviewer/PROFILE.md) | Independent review of a specific change | Actionable findings and a revision-specific decision |
| [deployer](profiles/deployer/PROFILE.md) | Authorized binary release or deployment | Verified artifacts and an accurate release outcome |

Route the user's intent through the [execution loop](protocols/execution-loop.md) before choosing a role. For project-level work, the current agent can perform lightweight coordination using project-manager responsibilities; no separate manager session is required. State any transition to an implementation role. One task does not need all six roles. The implementation owner can write tests; independent testing and review provide separate evidence where required. A profile file does not start an agent. Use only delegation capabilities and authority actually available; otherwise leave a precise handoff and identify the missing review.

## Read rules when they apply

| When | Read |
| --- | --- |
| Every task, before role/skill context, and every disclosure or trust-boundary crossing | [Agent security](protocols/security.md); mandatory for all roles and external writes, including Issue updates, commits and draft PRs. When runtime enforcement is missing, use only its bounded single-owner maintenance exception if eligible; otherwise follow its exact-payload human-review fallback. Policy text alone does not establish runtime enforcement. |
| Routing startup intent; starting, continuing or resuming project/milestone work | [Execution loop](protocols/execution-loop.md); reconcile, recover, select, deliver and continue within a bounded scope |
| Starting and completing work | [Task lifecycle](protocols/task-lifecycle.md), [Git](protocols/git.md), [verification/TDD](protocols/tdd.md) |
| Assigning a role or coordinating overlapping work | [Profiles](protocols/profiles.md) |
| Reviewing a consequential change | [Code review](protocols/code-review.md) |
| Another agent/session must continue | [Handoff](protocols/handoff.md) |
| A durable decision or lesson would prevent repeated work | [Memory](protocols/memory.md) |
| Reporting progress or a delivery | [Reporting](protocols/reporting.md) |
| Preparing or performing a release/deployment | [Deployment](protocols/deployment.md) |

## Find the source of truth

- [Knowledge index](docs/README.md): product summaries and the full specification. Read the sections relevant to the task, including their contracts and acceptance scenarios.
- [GitHub Issues](https://github.com/agentiswho/reportgen/issues): authoritative project tasks, acceptance, ownership, dependencies and state.
- [Delivery plan](docs/DELIVERY-PLAN.md): roadmap outcomes; [requirement coverage](docs/REQUIREMENT-COVERAGE.md) links technical obligations to Issues without tracking their status.
- [TaskGen](skills/teskgen/SKILL.md): task quality and label conventions. Its existing directory is named `teskgen`; the skill is `taskgen`. For ReportGen, publish authorized tasks as GitHub Issues; draft-first guidance is temporary authoring, not permission to create a local backlog.
- [Templates](templates/README.md): optional structure for records. Use the issue/PR directly when it already holds the information; omit irrelevant sections.
- `memory/`: durable decisions, lessons and role-specific knowledge. Read relevant entries; do not copy status logs into every memory file.
- GitHub Issues/PRs hold task definitions, acceptance, ownership, state and dependency links. Do not keep task files or an offline backlog in the repository. If access fails, report it and obtain the missing repository/access information instead of creating a substitute tracker.
- `handoffs/` and `reports/`: concise evidence/continuation records when useful, linked to the authoritative Issue/PR. They do not duplicate task definitions or status.

[Graphify](skills/graphify/SKILL.md) and [TestGen](skills/testgen/SKILL.md) are optional helpers. Normal source inspection and native Go tests are valid fallbacks. Never block delivery because an optional helper is absent.
