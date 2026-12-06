# ReportGen documentation

ReportGen turns GitHub operational data into a persistent local project history, deterministic metrics, structured answers and reusable professional reports. Humans use its CLI; agents use the same services through MCP or exported data. Report design is stored in versioned templates so recurring reports keep their structure while the data changes.

## First reading

1. [PROJECT.md](PROJECT.md): the problem, users, product scope and a complete usage example.
2. [REQUIREMENTS.md](REQUIREMENTS.md): required behavior and how acceptance is organized.
3. [ARCHITECTURE.md](ARCHITECTURE.md): how the parts fit together and where a change belongs.

Then read only the guide relevant to the task. The guides explain the supplied specification; they do not prove that the product is implemented or select unresolved library/API versions.

## Find the relevant contract

| Work or question | Guide | Source sections in the master specification |
| --- | --- | --- |
| Purpose, audience, operating modes and initial scope | [PROJECT.md](PROJECT.md) | §§1–5, 33–34, 43 |
| Functional requirements and acceptance coverage | [REQUIREMENTS.md](REQUIREMENTS.md) | §§9–35, 44–45 |
| Module boundaries, service flow and extension points | [ARCHITECTURE.md](ARCHITECTURE.md) | §§6–10, 15–16, 26, 29, 36 |
| Workspace/configuration, GitHub collection, sync, storage and history | [DATA-PIPELINE.md](DATA-PIPELINE.md) | §§9–16 |
| Metrics, missing data, queries, charts and agent exports | [ANALYTICS.md](ANALYTICS.md) | §§17–21 |
| Templates, components, brands, narratives and document generation | [REPORTING.md](REPORTING.md) | §§7.1, 22–27, 34 |
| CLI/MCP operations, response conventions and agent workflows | [INTERFACES.md](INTERFACES.md) | §§28–33, 37 |
| Security, publication policy and product exclusions | [CONSTRAINTS.md](CONSTRAINTS.md) | §§5, 35 |
| Test boundaries, all 20 acceptance scenarios and release evidence | [TESTING.md](TESTING.md) | §§38–45 |
| Delivery phases and GitHub task source | [DELIVERY-PLAN.md](DELIVERY-PLAN.md) | §§43, 47 |
| Catalog/acceptance-to-Issue traceability | [REQUIREMENT-COVERAGE.md](REQUIREMENT-COVERAGE.md) | §§17–23, 28–34, 44 |
| Technology candidates and when to verify/pin them | [DEPENDENCIES.md](DEPENDENCIES.md) | §§7, 40, 46 |
| Decisions still needed for a particular implementation | [OPEN-QUESTIONS.md](OPEN-QUESTIONS.md) | Task-specific source sections |
| Terms that must stay distinct | [GLOSSARY.md](GLOSSARY.md) | Throughout the specification |

The [master specification](MASTER-IMPLEMENTATION-PROMPT.md) contains the detailed field lists, example schemas, catalogs and command/tool inputs and outputs. Follow its relevant subsections before implementing a contract; summaries deliberately avoid reproducing every payload.

## How to interpret these documents

- The latest explicit user decisions govern authorized scope. The supplied specification defines the product target; these guides explain it. Resolve material conflicts rather than silently changing the contract.
- All capability descriptions and command examples here are **planned behavior** unless accompanied by current implementation evidence. Example IDs, counts, dates and paths are illustrative. Target package/schema names do not prove those files exist.
- Check current code, manifests and executed results for delivered behavior. Use verified issues/PRs for live work state and [dated checkpoints](../memory/STATE.md) only as observations that may be stale. Project task definitions/state are maintained only in GitHub Issues; the requirement-coverage document maps source obligations to those links without tracking their state.
- Source configuration values and exit codes described as proposed remain proposed until implemented/documented. Architectural guarantees such as read-only GitHub, deterministic metrics and approved-template immutability are requirements.
- Where older material uses labels: CONFIRMED means specified, INFERRED means derived, PROPOSED means unapproved and UNKNOWN means not established. None means a test passed.

## Keep the documentation useful

This directory is the agent-facing product brief. The root `docs/` directory is the target location for the user/developer references listed in specification §41; write those alongside the corresponding real features. This revision does not create placeholder implementations, install instructions for a nonexistent release or a second copy of the master specification.

Update the relevant guide and source references when an accepted contract changes. Keep detailed payloads in the specification or implemented schemas, live status in the task tracker and operating rules in [AGENTS.md](../../AGENTS.md). Product-specific agent skills from §42 can be introduced when useful; they should use discovery instead of loading every schema into context.
