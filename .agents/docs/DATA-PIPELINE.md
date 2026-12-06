# Workspace, collection and historical data

Source: [master specification](MASTER-IMPLEMENTATION-PROMPT.md), §§9–16. This guide describes the required data path. Exact example fields/table lists remain in the corresponding source subsections; no schema or database is claimed to be implemented here.

## Workspace and configuration

A workspace is the local boundary for configuration, source identity/scope, durable SQLite data, history and artifacts. One workspace can contain several business project contexts. Each context selects relevant repositories/Projects and reporting defaults; it is separate from the GitHub organization and Project IDs.

The target layout uses `reportgen.yaml` beside `.reportgen/`, with `store/reportgen.db`, cache/temp files, snapshots/baselines, templates, brands, narratives, exports, reports and logs underneath. Global templates/configuration use OS-appropriate user directories. Keep a stable workspace ID and associate the data with its host, authenticated principal and permitted GitHub scope. Sensitive files stay out of Git; non-secret templates/brands can be maintained separately in Git.

Configuration precedence, lowest to highest, is:

```text
built-in defaults → global configuration → workspace configuration
                  → approved environment settings → explicit CLI arguments
```

Validate configuration structurally and semantically. Security/access policy cannot be bypassed by a template or ordinary agent argument. Never store credentials in configuration. Field names are configurable; an explicit Project field ID takes precedence over its name, and a Project-specific mapping can override the general mapping. Preserve raw values alongside normalized semantics.

The full YAML in §10 is a proposed configurable starting point, including overlap, concurrency, limits and retention. It is not proof of final defaults. Use workspace locks for conflicting syncs, atomic file changes and appropriate permissions; allow concurrent readers where supported. Delete staged raw responses after successful processing unless retention is requested.

## GitHub transport and capability detection

Before collection, check the installed `gh`, its supported behavior, authentication and scope access. Use existing `gh` auth without reading tokens or broadening scopes automatically. Query/report operations over existing local data do not require `gh`.

The central executor uses `exec.CommandContext`, independent argument arrays, timeouts/cancellation, bounded output, separate stdout/stderr and sanitized logs. Only trusted allowlisted commands/queries run. In MCP mode, child-process output must not pollute protocol stdout. Recheck current official API/CLI compatibility when implementing the integration; source examples are target designs.

Track capability states independently as `supported`, `unsupported`, `permission_denied`, `disabled` or `unknown`. Relevant capabilities include account/repository/Projects access, issue types, sub-issues, dependencies, iterations, timelines and conditional requests. Missing support/access is not an empty successful dataset. GitHub.com is mandatory; GHES requires version-specific evidence.

## Source entities and relationships

| Data | Rules that normalization must preserve |
| --- | --- |
| Repositories, issues and PRs | Stable host/kind/source identity, scope and timestamps. The REST issues endpoint can include PR records; preserve their separate kinds/IDs. An issue number alone is not globally unique. |
| Labels, issue types and milestones | Independent definitions/relations. Rename/color changes do not create new identities. Missing issue type stays unknown unless a user mapping explicitly provides a fallback. GitHub milestone counters remain raw evidence, separate from computed metrics. |
| Projects, fields, options and iterations | IDs, types, configuration and raw/mapped values. Keep iteration start/duration/exclusive end and available current/completed/future iterations. |
| Project items/memberships | Field values belong to the Project item, not globally to its issue. Preserve multiple memberships, archived items and distinct Issue/PR/DraftIssue/UnavailableContent cases. Drafts need no repository issue number. |
| Parent-child and dependency relations | Store separately, including source and observation time. Cross-repository references obey workspace scope; do not recursively collect external repositories merely because they are referenced. |
| Timeline, reviews and optional comments | Preserve source precision and refresh policy. PR-level review decision and individual reviews are distinct. Comments are optional/off by default and untrusted. |

The unified WorkItem in §15.3 is a shared projection over these entities. It includes `kind`, stable identity, source issue state/type and `memberships` with Project-specific status, priority, effort and schedule. It supports query/analytics without discarding the original normalized records.

## Complete pagination

- **REST:** consume all pages. For controlled/incremental requests, parse status/headers and validated `Link` next-page targets. A fixed `--limit` is not a completeness guarantee. `--slurp` wraps pages; normalization must understand each endpoint's actual shape.
- **GraphQL:** traverse `hasNextPage`/`endCursor` for every required connection, including nested fields/items/values. `first: 100` does not mean complete. HTTP 200 with GraphQL errors may still be partial.
- Do not substitute GitHub Search for complete collection. Mark truncation, permission failures and incomplete scopes explicitly.

## Full, incremental and reconciliation runs

A full run discovers permitted resources, plans requests, stages responses, validates/normalizes them, merges records/history, commits checkpoints, records snapshot resource state and cleans successful temporary work. Use it when no valid checkpoint exists.

An incremental run starts from the relevant last successful resource checkpoint and overlap window, inserts new identities, updates changed content, skips unchanged records and commits history/checkpoints with the corresponding data. Re-fetching an overlap reduces boundary misses but does not replace reconciliation.

| Resource | Required strategy from the specification |
| --- | --- |
| Issues | `since` plus overlap, all states and complete pagination |
| Pull requests | Updated-descending scan with a safe watermark/overlap stopping condition; no invented `since` parameter; independent refresh for relevant open PRs/reviews |
| Projects/items/fields/iterations | Independent metadata/lightweight item/field scans, hashes and periodic configuration refresh; a Project change can occur without an issue timestamp change |
| Repositories/labels/milestones/issue types | Appropriate lightweight complete refresh and conditional REST requests where supported |
| Dependencies/sub-issues/timeline/reviews/comments | Selective refresh for relevant changed/active/incomplete-history entities, supported cursor/since behavior and reconciliation |

Respect rate-limit headers and retry guidance, distinguish primary/secondary limits, use bounded conservative concurrency and avoid N+1 refreshes. Do not query `/rate_limit` before every request. Project scans may still inspect all item IDs/lightweight values; incremental benefits for them must be measured separately from issues/PRs.

Reconciliation verifies complete identity/membership sets, deletions, stale/out-of-scope records, removed/renamed fields and changed access. A 403/404 alone is not deletion evidence. Distinguish deleted, inaccessible, out-of-scope and unknown; create tombstones only with sufficient evidence from a complete scope.

## Merge, checkpoints and recovery

Identity uses the GitHub host, entity kind and stable GitHub ID. Hash canonical content so label ordering, JSON formatting and internal observation timestamps do not create fake changes. Older source data and equal timestamps with different hashes need resource-specific conflict/reconciliation handling.

Stage network data before opening a short SQLite write transaction. Merge, history and the corresponding checkpoint belong in a consistent logical commit. Keep checkpoint scope/resource independence: if issues succeed and PRs fail, only the successfully committed issues checkpoint may advance.

A watermark uses a conservative run-start cutoff with overlap, equal timestamps and clock skew accounted for; it must not jump to request end and skip unseen changes. Data observed after the cutoff may be stored without moving the boundary past uncollected changes. Strict/partial behavior needs the explicit task contract identified in [open questions](OPEN-QUESTIONS.md).

On crash, cancellation or invalid/partial responses, preserve prior valid data, avoid invalid checkpoints and duplicate retries, record diagnostics and never present incomplete data as a complete snapshot. Run states are `running`, `success`, `partial`, `failed` and `cancelled`; keep these separate from capability and snapshot/resource states.

Conditional REST cache keys include host, principal, endpoint/query parameters, relevant accept/API-version headers and request method. A 304 reuses a valid matching cache entry, not an empty JSON list. If the cache is absent, repeat a full request; do not reuse an ETag across unrelated pages/queries.

## SQLite, history and pinned snapshots

SQLite stores current entities/relations, entity versions, events, metric history, baselines, sync runs/checkpoints, HTTP cache and report/artifact records. Use migrations, foreign keys, parameterized SQL, appropriate indexes, short transactions, configured busy timeout and WAL where compatible. Design indexes from real access paths/query plans. Failed migrations must preserve data; destructive migration requires the relevant backup/approval. Active pinned snapshots must survive garbage collection.

Template/brand files can remain their canonical source with indexed registry metadata. Do not introduce a second incompatible database copy as another source of truth.

A snapshot retains the resource versions/inputs needed to reproduce a result, along with resource freshness/completeness and observation times. Current tables alone are insufficient. GitHub endpoints are independent; even a complete collection is not an atomic global view of GitHub at one instant.

An event with a trustworthy source timestamp can use `precision = exact_source_timestamp`. A change discovered only by snapshot comparison has `precision = observed_only`, `observed_at` and possibly null `occurred_at`. Do not manufacture exact change time or complete intervening history; downstream duration/trend calculations must disclose their coverage.

A baseline records scope/work items, estimates, planned dates/milestones, metric definitions, snapshot and creation time. Preserve approved baselines rather than silently updating them during sync. Report preparation pins snapshot inputs so later collections cannot change an existing report's meaning.

Continue with [ANALYTICS.md](ANALYTICS.md) for calculation/query semantics and [TESTING.md](TESTING.md) for failure, idempotency, history and recovery evidence.
