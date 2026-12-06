# Requirements and traceability

Source: [master specification](MASTER-IMPLEMENTATION-PROMPT.md). The existing RG-F/RG-N identifiers below remain broad navigation groups, not issue IDs, implementation status or an exhaustive decomposition of every field/catalog item. All behavior described here is required target behavior unless explicitly identified as supplementary or advanced.

## Functional requirements

Acceptance numbers refer to the full 1–20 table in [TESTING.md](TESTING.md), matching source §44. They highlight relevant scenarios; detailed failure/security requirements apply in addition.

| ID | Required outcome | Source / detailed guide | Relevant acceptance |
| --- | --- | --- | --- |
| RG-F01 | Discover and completely collect permitted GitHub resources through read-only `gh`; detect support/access, paginate REST/nested GraphQL and preserve distinct source entities/memberships | §§11–13; [data pipeline](DATA-PIPELINE.md) | 1, 2 |
| RG-F02 | Persist collection in SQLite; synchronize incrementally, deduplicate/canonically merge, reconcile deletions/access/scope, commit checkpoints safely and recover without corrupting valid data | §§14–16; [data pipeline](DATA-PIPELINE.md) | 3–7 |
| RG-F03 | Retain versions/events/snapshots/baselines and compute versioned deterministic metrics with units, scope, provenance, coverage and honest missing-data/history precision | §§16–18; [data pipeline](DATA-PIPELINE.md), [analytics](ANALYTICS.md) | 5, 8, 9, 18, 19 |
| RG-F04 | Provide bounded structured queries, type-appropriate chart JSON/SVG and policy-filtered JSON/JSONL/Markdown/agent-package exports | §§19–21; [analytics](ANALYTICS.md) | 10, 16, 20 |
| RG-F05 | Discover trusted components and save/validate/version declarative reusable templates, independent brands and constrained narrative slots; preserve approved versions and explicit user approval | §§22–25, 34; [reporting](REPORTING.md) | 11, 12 |
| RG-F06 | Prepare pinned report inputs, validate/generate/regenerate professional HTML/PDF with manifests, offline assets, Persian/English layout and readable pagination | §§26–27, 7.1; [reporting](REPORTING.md) | 13–15, 17, 19 |
| RG-F07 | Expose the same application use cases through CLI and local stdio MCP with validated machine-readable schemas/results/errors, bounded discovery and semantically consistent requests | §§28–33; [interfaces](INTERFACES.md) | 1, 10–12, 20 |
| RG-F08 | Enforce publication/workspace/input policies, actionable diagnostics and measured performance; verify unsafe inputs, confidential outputs and distribution targets | §§35–40; [constraints](CONSTRAINTS.md), [testing](TESTING.md) | 1, 7, 15, 16, 18 |

## Cross-cutting product requirements

| ID | Invariant | Consequence |
| --- | --- | --- |
| RG-N01 | Local-first, CLI-first, AI-agnostic, deterministic, graceful degradation, provenance and reproducibility (§5) | Existing local data remains usable without live GitHub/AI; PDF absence does not block the independent data path; results retain evidence/limits |
| RG-N02 | Read-only GitHub CLI integration (§§5, 11, 35) | No product GitHub mutation, independent HTTP client or token extraction/management; execution uses trusted commands/queries |
| RG-N03 | Missing data is distinct from zero; no invented metrics/claims (§§17, 35) | Actual effort needs recorded evidence; duration does not imply labor; incomplete history/coverage stays visible in results, charts and reports |
| RG-N04 | Reusable stored report design (§4) | New periods reuse approved structure; design changes create a new template revision/version rather than silently redesigning each report |

## Foundation and configuration

These requirements support several groups and must be included in the relevant feature work, rather than disappearing between subsystems:

- Stable workspace identity, host/principal/scope isolation, configurable paths, safe locks/atomic changes and durable local state (§9).
- Versioned configuration with structural/semantic validation, documented precedence, independent business project contexts, ID-aware/per-Project field mappings and policy enforcement (§10).
- Feature-specific doctor checks, non-interactive/clean machine output, cancellation, structured errors and no implicit user-file overwrite (§§11, 28–29, 37).
- Schema migrations/backups/recovery, retained active snapshots, short transactions, parameterized access and complete failure evidence (§§14–16).
- Publication protection before agent disclosure and artifacts; approved template/version integrity; safe import/export/assets/rendering (§§22–27, 35).

## Scope and catalogs

Source §§18, 19, 23 and 34 define the target metric, chart, component and built-in-template catalogs. Implement them progressively and maintain truthful per-item/version/renderer availability. A category label, descriptor example or this broad table is not proof of implementation or catalog-complete coverage. Preserve detailed source requirements when creating near-term tasks.

The first independently usable data milestone is roadmap Phase 5; it does not depend on PDF. The initial reporting path adds component/template/brand/narrative/policy and controlled rendering, with the full initial product subject to the applicable acceptance/hardening/distribution work in Phases 6–9. Security and tests accompany features; Phase 9 adds final hardening evidence rather than postponing all safety work until then.

Phase 10 explicitly defers advanced forecasting/capacity planning, remote MCP, marketplace, additional providers and webhooks. Releases/Actions collection is MVP work only when needed; CSV/filtered SQLite export and Persian-calendar support are extensions. Do not silently drop other source behavior or make those extensions start prerequisites.

## Using this index for delivery

For a task, link the relevant RG group, precise source subsection, observable outcome and focused verification. Resolve only material contracts needed by that task; [OPEN-QUESTIONS.md](OPEN-QUESTIONS.md) distinguishes unresolved choices from settled requirements. At milestone acceptance, reconcile detailed source/catalog coverage and [all final scenarios](TESTING.md), rather than counting broad groups or closed issues as product completion.

The [delivery plan](DELIVERY-PLAN.md) explains roadmap outcomes and links the GitHub task source. [Requirement coverage](REQUIREMENT-COVERAGE.md) maps catalogs/acceptance to real Issues. Maintain task definitions and state only on GitHub; verify code, checks and review/integration evidence before treating anything as started, supported or Done.
