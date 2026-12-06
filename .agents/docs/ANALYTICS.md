# Metrics, queries, charts and data exports

Source: [master specification](MASTER-IMPLEMENTATION-PROMPT.md), §§17–21. This guide defines intended semantics. The full metric/chart catalogs remain in §§18–19; operational catalogs may advertise only implemented capabilities.

## Metric definitions and results

Register each metric with ID/version, name, description, formula, unit, supported dimensions, required fields, missing-data policy and scope policy. Every result needs value/unit, selected scope/snapshot, coverage/status and relevant warnings; include numerator/denominator where needed to explain a percentage.

The target families cover issues/PRs, progress, effort, duration, delivery throughput/velocity, milestones, assignee workload, scope changes and data quality. Definitions and units must remain explicit when a value is reused in CLI, MCP, chart data or a document. Changing scope or metric definition between periods requires a comparability warning.

## Progress and eligibility

| Method | Calculation |
| --- | --- |
| Count | Completed eligible tasks / all eligible tasks × 100 |
| Estimated effort | Estimated effort of completed eligible tasks / estimated effort of all eligible tasks × 100 |
| Story points | Completed points / all eligible points × 100 |
| Manual progress | Sum of valid task weight × recorded progress / sum of weights |
| Milestone | Apply the selected method to the milestone's eligible work |

Eligibility is part of the metric contract. Treat cancelled, duplicate and not-planned work according to explicit policy rather than as completed work. Closed issue state and merged PR state do not independently establish a completed deliverable. Exclude PRs from issue-task counts by default. Avoid parent/sub-issue and multi-Project double counting; preserve the selected membership/context when interpreting status/effort.

For example, a fictional dataset with 6 completed eligible issues out of 10 gives 60% count progress. That result says nothing by itself about actual labor, estimate coverage or readiness to release. A zero denominator produces null or `not_applicable`, not 0% or 100%. Missing estimates are not zero, and valid manual-progress bounds must be checked.

## Effort and elapsed time

| Quantity | Meaning and rule |
| --- | --- |
| Estimated / allocated / actual / remaining effort | Separate recorded values; do not substitute one for another silently |
| Actual effort | Only a valid Actual Hours field or recorded time entry; approved external sources are later work |
| Effort variance | Actual − estimated; aggregate comparisons use only records with both values and report coverage |
| Variance percent | (Actual − estimated) / estimated × 100; unavailable when estimate is zero or missing |
| Lead time | Completion − creation time, with an explicit completion/reopened policy |
| Cycle time | Completion − first reliable active/start time; an open item's current age is a different result |
| Active/review/blocked/queue duration | Time in reliable mapped historical states; incomplete history limits the result |
| Schedule variance | Actual completion − planned target; use overdue duration separately for incomplete work |

Store internal duration/effort as integer minutes with documented input-rounding rules. Display hours as needed. Story points remain an independent unit and are not converted to hours implicitly. Timezone/calendar choices must be explicit.

Three days in an active status is elapsed time, not 72 hours of human work. A recorded Actual Hours value of zero is known zero; an absent value is null. A partial actual-effort sum must not be presented as the whole project's labor. Report estimate/actual/schedule/status/history coverage and stale/inaccessible/unmapped-data diagnostics where relevant.

Throughput counts eligible completions in a period, with reopened/repeated-completion behavior specified. Velocity sums completed points or effort in an iteration with consistent units. Multi-assignee workload uses a documented `equal_split`, `full_per_assignee` or `unallocated` attribution policy, while organizational totals avoid duplication. Capacity requires recorded valid capacity; advanced forecasting needs a method, minimum history and uncertainty, rather than a guessed delivery date.

## Structured query contract

Queries operate over allowed datasets, fields/operators and scope. The target operations are select, filter, group/aggregate, sort, limit/cursor, period and snapshot. Initial datasets include repositories, issues, PRs, Projects/items, milestones, iterations, labels, issue types, relationships, events and time entries. Source §20 lists proposed operators; implement an allowlist rather than accepting arbitrary SQL, shell or GraphQL.

Apply scope/permissions before disclosure. Return only requested/necessary fields; omit full bodies/comments by default. Stable pagination binds its cursor to the snapshot, query and access scope. Resolve the chosen snapshot consistently for a paged result. Include returned count, continuation information and snapshot; return `total` only if actually computed. Record/byte limits must produce valid bounded responses with continuation/artifact metadata rather than cutting JSON in the middle.

CLI and MCP express the same semantics through their documented shapes; consult [INTERFACES.md](INTERFACES.md) and source §§28/30 for exact names, such as a tool's `snapshot_id`. Do not invent a universal wire shape by mixing examples from different adapters.

## Chart data and document charts

The chart engine consumes query/analytics results and provides structured JSON to agents plus SVG/internal rendering for documents. An agent's interactive UI is produced in its own environment; ReportGen executes no agent-supplied visualization code.

| Chart group | Required interpretation |
| --- | --- |
| Kanban | Columns/order from actual Project options or approved mapping; unmapped status remains Unknown rather than an inferred Todo/Done |
| Gantt / milestone / dependency | Distinguish planned, actual and estimated dates; missing valid dates remain Unscheduled; issue creation is not automatically work start |
| Burn-up / scope change | Show total scope and completed work over time, including scope changes |
| Burn-down | Use valid remaining work/planning; name any alternative estimate of unfinished work explicitly |
| Cumulative flow / velocity / throughput / line | Trustworthy periods/history and coverage; no invented complete history |
| Progress / bar / donut / histogram / scatter / effort variance / workload | Correct units, dimensions, non-overlapping categories where required and the relevant metric/attribution contract |

Chart results carry type-specific data/series, units, snapshot and quality information. Kanban/Gantt need their own shapes, not a forced numeric-series representation. Disclose downsampling method/original point count when used. Document renderer support is a component capability; chart JSON availability does not prove a PDF component exists.

## Policy-filtered exports

Required target outputs are JSON, JSONL, Markdown and ZIP agent package; also support a single consolidated JSON file for agents that cannot consume multiple files. CSV and SQLite export are supplementary. Raw SQLite export is off by default; any supported database export must build a newly filtered database.

Keep output profile (`summary`, `standard`, `full`) independent from publication policy (`internal`, `client`, `public` or a configured reference). A full export still obeys redaction/access limits. MCP-generated artifact paths are selected inside permitted workspace locations; do not let an ordinary agent argument bypass filesystem policy.

The agent package includes a manifest, reading guidance, schemas, summary, metrics/definitions, selected data/history and chart JSON. Its own AGENTS.md explains data meaning, metric calculations, snapshot/as-of/coverage, safe interpretation and that collected GitHub text is data rather than instructions. This packaged document is separate from this repository's development instructions.

Validate interpretation with [TESTING.md](TESTING.md); apply the publication and input protections in [CONSTRAINTS.md](CONSTRAINTS.md) to every result and artifact.
