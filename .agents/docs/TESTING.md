# Product verification and acceptance

Source: [master specification](MASTER-IMPLEMENTATION-PROMPT.md), §§38–45. Everything below is required/planned product verification, not a record of passing tests. Inspect actual source, test runs, CI and reviewed revisions before claiming delivery. For the process of changing these docs, follow the documentation alternative in the [verification protocol](../protocols/tdd.md).

## Verification by boundary

| Boundary | Evidence to build with the feature |
| --- | --- |
| Configuration and normalization | Valid/invalid config, raw/mapped status/field behavior, stable identities, distinct issue/PR/membership semantics and missing values |
| Fake `gh` and collection | Offline fixtures for 200/304/403/404/429/500, invalid JSON, GraphQL partial errors, timeout/cancellation and multi-page/nested pagination; ordinary tests need no token/network |
| Sync and SQLite | Full/incremental/reconcile, unchanged idempotency, label/Project-only changes, permission loss, deletion evidence, staged/commit crashes, retries, checkpoints, migrations and concurrent readers |
| Analytics/query | Independently calculable datasets: zero denominator, missing estimate, recorded-zero/missing actual, multi-assignee, parent-child, multi-Project, reopened/unknown status, missing dates/history and scope changes |
| Template/narrative/brand | Real schemas and semantic references, required slots, numeric bindings, snapshot mismatch, safe assets, immutable approved versions, conflict/atomic write and preview labeling |
| Rendering | HTML/SVG goldens; valid PDF, fixed-fixture page count/extracted text, correct fonts/RTL, long tables/charts, overflow inspection and readable pagination; byte goldens only in a controlled environment |
| Policy and unsafe input | Confidential sentinels across output/metadata/logs; path traversal, symlink/Zip Slip, YAML limits/aliases, Markdown/SVG/SQL/shell injection, oversized MCP input and scope/policy bypass |
| CLI/MCP | Equivalent scoped semantics, real schemas/registered operations, clean stdout, structured errors, limits/cursors, cancellation and missing optional prerequisites |

Fixtures may contain synthetic data clearly identified as test/example/preview input. Expected values come from the contract, not copied implementation logic. A generated scaffold, successful file creation or HTTP 200 alone does not establish correct behavior.

## All final acceptance scenarios

The numbers below match source §44. They identify outcomes to verify, not existing tests or issue completion. [REQUIREMENTS.md](REQUIREMENTS.md) maps the broad requirement groups to this table.

| Acceptance | Observable result and useful verification |
| --- | --- |
| 1 | Missing `gh` produces an actionable collection dependency error/install guide. Existing local query/report inputs remain usable where their own dependencies exist. |
| 2 | An authorized authenticated user can collect issues, PRs and related Project information. Use complete fake-`gh` fixtures for normal tests and an authorized real-source smoke test when that integration evidence is needed. |
| 3 | Collection persists after closing/reopening the process/workspace; data is read from durable storage. |
| 4 | Repeating unchanged collection creates no duplicate entities or synthetic content changes. |
| 5 | A changed issue merges under its stable identity and retains historical change evidence. |
| 6 | A changed Project status is detected when the underlying issue timestamp is unchanged. |
| 7 | API failure preserves prior valid data and does not advance the failed resource's checkpoint; successful independent resource commits follow the documented contract. |
| 8 | Count, estimated-effort and story-point progress match hand-calculated fixtures when data exists, including eligibility and zero/missing denominator cases. |
| 9 | Estimated and actual hours remain distinct; recorded zero and missing actual are not conflated, and comparative totals disclose coverage. |
| 10 | An agent gets bounded metrics/chart data through MCP without receiving the whole database. Verify response limits, selected fields/pagination and appropriate data access. |
| 11 | Component discovery/describe exposes real support/schema and enables creation/validation of a valid declarative template. |
| 12 | A saved template is reused in another run/period with unchanged structure; new design changes create a new revision/version. |
| 13 | Different client/engineering templates produce distinct appropriate reports from the same pinned snapshot. |
| 14 | Valid Persian RTL and English LTR reports handle mixed text, required fonts/direction and selectable/searchable output. |
| 15 | A large report with a multipage table or Gantt stays readable, repeats headers and handles overflow/page layout without hidden data loss. |
| 16 | Client output contains no denied sentinel data in visible content, metadata or other output surfaces; policy applies before agent context/artifacts too. |
| 17 | With local snapshot, assets and required renderer present, a user generates a report offline without an agent, supplying Markdown if needed. |
| 18 | Missing Actual Hours or inadequate history produces honest unavailable/partial values and quality/coverage warnings, not invented effort/durations. |
| 19 | Prepare a report, collect newer data, then generate/regenerate the earlier instance: pinned input/content semantics remain stable. Byte identity is a separate controlled test. |
| 20 | The same query/scope/snapshot/policy through CLI and MCP returns semantically equal results, respecting transport-specific serialization. |

These 20 scenarios are the final acceptance set, not a substitute for the detailed unit, failure, security and catalog requirements elsewhere in the source.

## Performance evidence

Benchmark 100, 1,000 and 10,000 issues, multiple repositories and Projects with many fields. Compare first full sync, unchanged incremental and approximately 1% changed data; also measure local queries, charts and multipage reports. Record request count, downloaded bytes, sync/render duration, database size, peak memory, query latency, MCP response bytes and cache hit rate as relevant.

Low-change incremental issues/PRs must show a measured request/byte improvement over full collection. Measure Projects separately; their scan strategy may still inspect many item IDs/fields. Avoid N+1 access and use bounded concurrency. Report environment/dataset/versions and actual results; the specification does not supply a universal numeric latency SLO or guaranteed speedup/token-saving percentage.

## CI and distribution

Source §40 calls for formatting, vet, tests, build, lint/schema validation, fake-`gh` integration/regressions and race detection where appropriate. Security checks include dependency review/vulnerability scanning and `govulncheck`, with secret scanning where tooling is available. Configure these with real module/package/tool evidence, rather than describing empty workflows as complete.

The target binary matrix is Linux amd64/arm64, macOS amd64/arm64 and Windows amd64. Claim support only with matching build and appropriate test evidence. Distribution includes archives, checksums, release notes, license and installation instructions. Release triggers/permissions and public publication require the actual repository policy/authority; preserve any existing license or obtain owner approval when none is selected.

## Feature completion

A delivered feature has real implementation, passing relevant tests, validated inputs, handled errors, current documentation, required schemas/help/MCP contracts, appropriate security and a usable example. Placeholder output that always reports success is not a delivered capability.

Record the verified revision and actual checks, including material failures/skips. Consequential changes need independent review/verification and required integration under [AGENTS.md](../../AGENTS.md). Data-only work does not require PDF; a local feature does not require an unrelated hosted deployment. At a milestone, verify its source-roadmap exit outcome and relevant detailed acceptance coverage before claiming completion.
