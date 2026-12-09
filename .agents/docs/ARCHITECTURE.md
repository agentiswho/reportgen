# Architecture and responsibility boundaries

Source: [master specification](MASTER-IMPLEMENTATION-PROMPT.md), §§6–10, 15–16, 26, 29, 36. Package paths below are the target ownership map; verify actual files before editing. A directory placeholder is not an implemented module.

## Two connected paths

The data path collects evidence, keeps its history and answers structured questions. The reporting path consumes a fixed selection of that data and produces an audience-appropriate document. Data operation is independently usable without the reporting renderer.

```mermaid
flowchart LR
    GH[GitHub] --> CLI[GitHub CLI]
    CLI --> Ingest[Collect and normalize]
    Ingest --> Store[SQLite current state and history]
    Store --> Data[Snapshot queries and analytics]
    Data --> App[Shared application services]
    App --> Terminal[ReportGen CLI]
    App --> MCP[Local MCP]
    App --> Export[Agent data exports]
    App --> Prepare[Prepared report with pinned inputs]
    Templates[Template and brand versions] --> Prepare
    Prepare --> Compile[Compile and lay out document]
    Narrative[Validated narrative] --> Compile
    Compile --> Render[HTML and selected PDF backend]
```

Arrows show conceptual data flow, not Go imports. CLI and MCP invoke the same application services, including collection, queries and reports. Neither adapter owns a second implementation of validation, authorization, metrics or persistence.

## Where work belongs

| Target area | Responsibility and boundary |
| --- | --- |
| `cmd/reportgen`, `internal/cli`, `internal/mcp` | Process entry, flags/tool schemas, transport and serialization; delegate behavior to services |
| `internal/application` | Coordinate use cases and enforce workspace/publication permissions consistently across entry points |
| `internal/config`, `workspace`, `doctor` | Validated settings, isolated workspace paths/identity/locks and feature-specific prerequisite checks |
| `internal/github` | Central allowlisted `gh` executor, capabilities, auth checks, trusted REST/GraphQL requests, headers and pagination |
| `internal/collector`, `sync` | Resource planning, bounded fetching/staging, full/incremental/reconcile strategies, checkpoints and recovery |
| `internal/model`, `normalizer` | Stable typed entities, relationships, field/status mappings and the shared WorkItem projection |
| `internal/storage/sqlite`, `storage/backup` | Durable records, parameterized access, migrations, short transactions and recovery |
| `internal/history`, `snapshot`, `baseline` | Versions/events, pinned resource state and named comparison references |
| `internal/analytics`, `query`, `charts`, `export` | Deterministic definitions/results, bounded access, chart contracts and policy-filtered exports |
| `internal/template`, `components`, `branding`, `narrative` | Declarative document inputs, registries/descriptors, versioned assets and validated text/bindings |
| `internal/report`, `renderer` | Prepare/instance/manifest, semantic compilation, layout, HTML/SVG and selected PDF rendering |
| `internal/policy`, `security`, `errors`, `diagnostics`, `logging` | Shared permission enforcement, safe inputs/outputs and structured, redacted failure evidence |

The stack is Go, Cobra, SQLite with a pure Go driver, YAML/JSON Schema with semantic validation, the official Go MCP SDK, standard-library logging/templates/embedding and Go-generated SVG. The selected PDF backend is Chromium/Chrome; exact package versions and implementation evidence remain subject to [dependencies](DEPENDENCIES.md) and [reporting](REPORTING.md).

## Contracts between the parts

| Boundary | Required information/guarantee | Detail |
| --- | --- | --- |
| Configuration → services | Stable workspace identity; host/account/scope; independent project contexts; effective settings and enforced policy | [Data pipeline](DATA-PIPELINE.md) |
| GitHub → normalization | Endpoint-aware typed content, stable identity, membership/field definitions, capability/completeness and observation information | [Data pipeline](DATA-PIPELINE.md) |
| Staging → persistence | Merge/history/checkpoint commit consistently; failure preserves prior valid data; no long write transaction around network requests | [Data pipeline](DATA-PIPELINE.md) |
| Stored data → analytics/query | A fixed snapshot/scope, raw and mapped semantics, trustworthy missing-data/history precision and reproducible definitions | [Analytics](ANALYTICS.md) |
| Data services → caller | Bounded results, units/coverage/warnings, stable pagination and policy enforcement before disclosure | [Interfaces](INTERFACES.md), [constraints](CONSTRAINTS.md) |
| Prepare → Generate | Report ID, pinned template/brand/snapshot, resolved data, validated narrative/context and publication policy | [Reporting](REPORTING.md) |
| Renderer → artifacts | Validated outputs, diagnostics and manifest/provenance; no dependency on live GitHub to regenerate | [Reporting](REPORTING.md) |

Use the master specification and implemented schemas for exact payloads. These boundaries do not prescribe unimplemented Go signatures, a universal repository interface or a finished database schema ahead of actual consumers.

## Persistence and concurrency

SQLite holds both current state and historical evidence. A snapshot identifies retained versions/materialized inputs, rather than naming a mutable database state. Workspace identity includes GitHub host, authenticated principal and permitted scope to prevent accidental account/organization mixing.

A workspace lock prevents conflicting synchronization. Permit concurrent readers where supported; keep write transactions short. Stage network results first, then merge data, history and the relevant checkpoint consistently. Destructive migrations need the necessary backup/approval, while active report/snapshot references must survive cleanup.

## Cache and reproducibility

Introduce caches only when measurement justifies them. Depending on the artifact, keys must account for snapshot, scope, query hash, metric version, template/brand hashes, narrative/context, renderer version and publication policy. HTTP cache additionally isolates host/principal, endpoint/parameters, headers, API version and method. Reuse must never cross an authorization boundary or silently bring an old narrative into a new snapshot.

Content reproducibility requires retained inputs and semantic versions. Byte-identical PDF output also depends on controlled fonts, renderer, metadata and timestamps; do not equate the two claims.

## Extending the product

- **CLI command or MCP tool:** implement/reuse the application use case, define schema/errors and permissions, then add thin adapters and semantic parity checks. Register only implemented tools.
- **GitHub resource:** add a trusted read path, capability/complete-pagination handling, normalization and a resource-specific sync/checkpoint/reconciliation strategy with fake-`gh` tests.
- **Metric or chart:** register its versioned definition, inputs, scope, unit and missing-data behavior; check it against independently calculable fixtures. Advertise only implemented output/renderer support.
- **Component or template:** add the descriptor and trusted rendering support, validate declarative references and policy, and keep approved versions immutable. Product templates are independent from agent record forms under `.agents/templates/`.
- **Storage change:** add a versioned migration and compatibility/recovery checks; preserve identity, history, checkpoints and pinned report inputs.

Create packages and abstractions with the feature that needs them. Preserve these boundaries while starting with a small working path; the target tree in specification §8 is not a mandate to generate every future source file.
