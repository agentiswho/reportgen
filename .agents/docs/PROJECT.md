# ReportGen: product brief

Source: [master specification](MASTER-IMPLEMENTATION-PROMPT.md), §§1–5, 33–34, 43–45. This brief describes the intended product, not an available release.

ReportGen is a GitHub-native project intelligence and reporting engine. It collects operational data through GitHub CLI, keeps current data and history in local SQLite, calculates engineering metrics in Go, and exposes the results through CLI, MCP, exports and professional PDF/HTML reports.

Its central idea is **Design once. Generate continuously.** A person or agent designs and approves a reusable report template. Later runs supply new data and, if needed, new narrative text while preserving the template's structure and design rules.

| Identity | Value |
| --- | --- |
| Product / binary | ReportGen / `reportgen` |
| Owner | Agent Is Who |
| Target repository / proposed Go module | `agentiswho/reportgen` / `github.com/agentiswho/reportgen` |
| Operating model | Local-first, CLI-first, agent-ready; no required AI provider or central service |
| Primary source | GitHub; GitHub.com is required for MVP, GHES support needs target-version evidence |
| Report output | Professional PDF plus HTML; data/chart outputs include JSON, JSONL, Markdown and SVG as appropriate |

## The problem it solves

A team's delivery information is spread across issues, pull requests, Projects, custom fields, milestones, iterations, dependencies and reviews. A current GitHub view alone does not provide the retained history, consistent metric definitions and audience-specific reporting needed to answer questions such as:

- What is complete, what remains, and which work or milestone is blocked or overdue?
- How has scope or progress changed since last week or an approved baseline?
- What estimated, actual and remaining effort is recorded, and how much data is missing?
- Which pull requests await review, and how does delivery change over time?

ReportGen collects and normalizes the evidence needed for those answers. It reports uncertainty and coverage instead of filling missing information with invented numbers or dates.

## Users and operating modes

| User | Useful result |
| --- | --- |
| Developer or engineering lead | Queryable work items, review state, blockers, history and engineering metrics |
| Project manager or organization | Consistent progress, milestone, workload, effort and scope-change evidence across permitted repositories/projects |
| Client or executive reader | A clear report with the right detail, brand and permitted information for that audience |
| A user's own agent | Small structured queries, metric definitions, chart data and controlled report/template operations |

The same underlying data serves four modes:

1. **CLI:** a person runs collection, queries, metrics, exports and report operations directly.
2. **Local MCP:** the user's agent invokes those shared application services through a stdio server.
3. **Agent export:** a standalone JSON file or ZIP agent package carries permitted data, definitions, quality information and chart data to an agent without local MCP access.
4. **Professional report:** saved templates combine computed facts, approved branding and human/agent Markdown into PDF or HTML.

Core operations work without AI. An agent can interpret results and draw interactive charts in its own environment; ReportGen supplies their structured data. Official calculations remain Go code.

## A complete usage example

Consider an organization with two repositories, a GitHub Project and a client-facing business project. This is a fictional workflow, not evidence that these commands/features already run:

1. Configure an independent workspace with a permitted GitHub host/account/scope, project-field mappings and a business project context. Client identity and brand come from configuration/context rather than being inferred from the organization name.
2. Collect the permitted resources through `gh`. The first run populates durable SQLite data; later runs merge changes, record history and reconcile missed/deleted/inaccessible records without duplicates.
3. Query current blockers and progress, inspect data freshness, and compare the selected scope with a previous snapshot or baseline. Each metric includes its unit, definition/version, snapshot and coverage. Missing Actual Hours remain unknown.
4. Select an existing weekly client template, or design/validate/preview a new one and obtain explicit user approval. The approved version stores sections, components, queries, narrative slots, audience and brand reference.
5. Prepare a report for a reporting period. ReportGen fixes the template/brand versions and snapshot, applies publication policy, computes the facts and returns only the context needed for narrative slots. Preparation does not silently sync GitHub.
6. Supply the required Markdown slots manually or through an agent. A template without required narrative can proceed without that step. Numbers referenced by bindings are filled from computed metrics.
7. Generate and validate the document. Save artifacts, diagnostics and a manifest identifying the inputs, data-as-of time, engine/renderer and checksums.
8. Next week, collect changes and reuse the approved template. Regenerating the earlier report uses its earlier pinned inputs, even after newer data has been collected.

The same snapshot can support a detailed engineering report and a concise client report, with different templates and permitted content.

## Product scope

The initial delivery spans durable GitHub collection/synchronization, historical snapshots/baselines, deterministic analytics, bounded queries, chart data, agent export and local MCP, followed by reusable components/templates, brands, narrative slots and controlled HTML/PDF rendering. Persian RTL and English LTR are required report targets. The owner selected Chromium/Chrome as the sole MVP PDF backend, running locally or in the user's GitHub Actions from a prepared report package; see [reporting](REPORTING.md). This is an approved target, not a claim of implementation.

Phase 5 of the source roadmap is independently useful: an agent can ask about project data without a PDF renderer. Report generation extends that foundation; the complete initial product still needs the applicable reporting, security and distribution acceptance evidence.

Advanced forecasting/capacity planning, remote MCP, marketplace, other data providers and webhooks belong to later scoped work. Releases/Actions collection is added to MVP only for a real need. CSV and filtered SQLite export are supplementary. These options must not become prerequisites for the initial working path.

## Boundaries that define the product

- GitHub integration is read-only and uses `gh`; ReportGen changes only its permitted local data/artifacts.
- Data queries and local reports do not require a live GitHub session once the needed data/assets exist. PDF generation still needs its chosen renderer.
- A closed issue, merged PR, long active-state duration or a missing field does not independently prove delivery, actual labor or a zero value.
- Template audience, export detail and publication permission are separate choices. Client branding/layout never grants access to confidential information.
- Reproducible report content depends on pinned inputs and versions; byte-identical PDFs require additional environmental controls.

Read [architecture](ARCHITECTURE.md) for responsibility boundaries, [requirements](REQUIREMENTS.md) for delivery obligations and [testing](TESTING.md) for all 20 final acceptance scenarios. Establish implementation status from current source/checks; [STATE.md](../memory/STATE.md) contains only dated observations.
