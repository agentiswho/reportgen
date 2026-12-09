# Delivery roadmap

Source: [master specification](MASTER-IMPLEMENTATION-PROMPT.md), §§43–47. This guide organizes target delivery outcomes; it does not assign implementation now, report live progress or authorize issue changes, commits or publication. Verify actual source and tasks before execution.

## GitHub task source

Project tasks are maintained in [agentiswho/reportgen Issues](https://github.com/agentiswho/reportgen/issues), grouped by [Milestones](https://github.com/agentiswho/reportgen/milestones). Start with [#1](https://github.com/agentiswho/reportgen/issues/1): Bootstrap the Go CLI, project structure and development checks. Its scope is a runnable foundation; later capabilities have their own acceptance and real Issue dependencies.

[Requirement coverage](REQUIREMENT-COVERAGE.md) maps the source catalogs and acceptance scenarios to those Issues. It is technical traceability, not a local task tracker. The old local task directory and provisional RG/INT-to-URL mappings have been retired; use actual Issue titles/numbers and do not infer state from old planning notes.

The earliest data slice is [#1](https://github.com/agentiswho/reportgen/issues/1) → [#2](https://github.com/agentiswho/reportgen/issues/2) → [#3](https://github.com/agentiswho/reportgen/issues/3)/[#4](https://github.com/agentiswho/reportgen/issues/4) → [#7](https://github.com/agentiswho/reportgen/issues/7): collect one explicitly permitted repository, restart and inspect retained issues locally. Organization discovery, PR reviews and Projects are separate extensions. [#18](https://github.com/agentiswho/reportgen/issues/18), [#19](https://github.com/agentiswho/reportgen/issues/19), [#27](https://github.com/agentiswho/reportgen/issues/27) and [#28](https://github.com/agentiswho/reportgen/issues/28) extend the working slice with structured queries, basic metrics, portable exports and stdio MCP without requiring the full source/chart catalog.

Reporting similarly reaches pinned core HTML in [#41](https://github.com/agentiswho/reportgen/issues/41) before selected-backend PDF in [#69](https://github.com/agentiswho/reportgen/issues/69); complete component/chart/template integration remains required for [#45](https://github.com/agentiswho/reportgen/issues/45) and the full release. These are delivery boundaries, not claims of implemented behavior. Future tasks retain approved obligations in Backlog and resolve execution choices and forecasts near Ready.

## Delivery outcomes

The source roadmap separates a usable data product from the reporting extension. Phase 5 must work without PDF; the complete initial reporting product also needs Phases 6–9 and the applicable final acceptance scenarios. Tests, security and relevant documentation accompany each feature; Phase 9 adds measured hardening/distribution evidence.

| Source phase | Scope | Demonstrable exit outcome |
| --- | --- | --- |
| 1 — Foundation | Go module, CLI/config/workspace, doctor/logging/errors, SQLite/migrations, fake `gh` | Initialize a workspace/database and correctly diagnose feature prerequisites without fake success |
| 2 — GitHub collection | Discovery, issues/PRs/labels/types/milestones, Projects/items/fields/iterations and normalization | Complete permitted fixture/source data enters durable storage with no hidden truncation |
| 3 — Synchronization/history | Incremental checkpoints, conditional requests, canonical merge, reconciliation, versions/events/snapshots and recovery | Repeated sync preserves valid history/state, applies changes safely and creates no duplicates or incorrect failed-resource checkpoint advances |
| 4 — Analytics/query | Versioned metrics, progress/effort/duration, chart data, structured query and agent export | Independently calculable datasets produce correct, scoped, quality-aware results and usable bounded exports |
| 5 — MCP data server | Local stdio workspace/collection/query/metric/history/chart/export operations | An agent can ask about project data and receive chart data without a PDF renderer; independently useful data release |
| 6 — Components/templates | Descriptors/registries/schema, versioning, data binding, narrative slots, brands and publication policy | Different audience structures can be defined through the same declarative component model, with safe validation and immutable approved versions |
| 7 — Report rendering | Selected Chromium PDF backend, HTML/SVG, localization/pagination, prepare/generate and artifacts/manifests | Produce appropriate client and engineering reports from one pinned dataset, with readable English/Persian layout and retained provenance |
| 8 — MCP report tools | Component/template discovery, validate/save/preview, prepare/generate and artifact metadata | An agent creates a valid template and reuses it on a later report without redesigning its structure |
| 9 — Hardening/distribution | Performance, security/visual regressions, docs, release workflow and platform verification | Full applicable acceptance and measured platform/security/performance evidence support an authorized distribution |
| 10 — Advanced | Advanced forecasting/capacity, other resources/providers, remote MCP, marketplace and needed webhooks | Separately scoped later outcomes; no prerequisite chain into MVP |

These are target outcomes, not completed milestones or an exhaustive issue backlog. Detailed resource/metric/chart/component/template requirements remain in the source and [REQUIREMENTS.md](REQUIREMENTS.md). Validate all 20 source acceptance scenarios through [TESTING.md](TESTING.md) when claiming the complete initial product.

## Choose the next useful slice

1. Establish the user-authorized outcome and inspect current implementation, checks and accessible existing issues/PRs.
2. Define the next result a person can execute/verify. Keep #1’s runnable foundation first, then extend through configuration/workspace/gh into #7’s one-repository collect/restart/query outcome. Doctor can progress independently once its real health services exist.
3. Refine only the near-term work with [TaskGen](../skills/teskgen/SKILL.md) and its existing template. Include routine implementation, tests and docs with the feature; link precise requirements and failure/acceptance behavior. Do not generate an issue per package or source file.
4. Extend through fake-`gh` collection, local persistence and a query before expanding every resource; then add history, deterministic metrics and MCP data. Keep real validation/recovery work with the boundary it protects.
5. For reporting, build the needed descriptors/queries/template contract, then prepare/pin, compile/render and verify. Do not advertise a renderer/component until it actually works.
6. At each exit, inspect actual acceptance, independent review/verification and required integration. Report remaining gates; a roadmap row or closed issue alone is not delivery evidence.

## Sequence only real dependencies

| Choice or prerequisite | Boundary it affects |
| --- | --- |
| Minimum Go/toolchain and actual foundation libraries | Module/build/CI and the feature using the dependency |
| Stable identity, membership and persistence semantics | The data collectors/sync/query contracts using those entities |
| Completion/effort/history policy | The affected metric and comparison, with explicit fixture expectations |
| Component/query schema and publication rules | The corresponding template validation and report data path |
| Owner-selected Chromium/Chrome backend | Implement and verify local and user-selected Actions rendering; not a data-only prerequisite or a new backend-selection exercise |
| License, target-platform evidence and release authority | Public distribution; not unrelated local implementation |

[OPEN-QUESTIONS.md](OPEN-QUESTIONS.md) and [DEPENDENCIES.md](DEPENDENCIES.md) explain the remaining choices. Avoid requiring every future package/API/schema decision before a first slice. Start prerequisites differ from merge/release gates. Independent work is possible only with clear scope/file ownership and available authorized coordination; no separate role is required for every internal step.
