# CLI, MCP and agent workflows

Source: [master specification](MASTER-IMPLEMENTATION-PROMPT.md), §§28–33, 37. Commands and tool names below are the **planned interface**. Exact flags, input/output examples and constraints live in §§28/30 and must be reconciled with implemented schemas/help. This is not a claim that the binary/server is available.

## Common service behavior

Both adapters invoke the same Go application services. Validate inputs and enforce workspace/publication permissions there, preserving consistent query, metric, missing-data and error semantics. Equivalent requests use equivalent scope/snapshot/policy even if their transport envelopes differ.

Operations that collect, save templates, prepare/render reports or export artifacts change local state. Their read-only GitHub behavior does not make them side-effect-free locally. Respect configured permissions and cancellation; no arbitrary agent SQL, shell or GraphQL executes.

## CLI surface

Global options include workspace/config paths, response format, log level, timeout, color/quiet/verbose settings. `--format text|json` selects the CLI response; `--type` selects an output artifact's kind. For example, `reportgen export --type json --format json` requests a JSON export and a machine-readable command result.

| Purpose | Target commands |
| --- | --- |
| Initialize and inspect | `init`, `doctor`, `config show/validate/schema`, `workspace show` |
| Collect and inspect sync | `collect`, `sync status/history/show` |
| Access data/definitions | `query`, `metrics list/describe/get` |
| Compare time/history | `history`, `baseline create/list/show`, `diff` |
| Visual data and export | `chart list/get`, `export` |
| Components and brands | `component list/describe/schema`, `brand list/show/validate/import` |
| Template lifecycle | `template list/show/import/validate/preview/approve/clone/schema` |
| Report lifecycle | `report prepare/generate/list/show/validate/preview/regenerate` |
| Integration and maintenance | `mcp serve/tools/config`, `clean`, `version`, `completion` |

stdout contains the primary result; logs/progress go to stderr. JSON mode has no banners/logs mixed into its payload. Reject invalid flags; support non-interactive use and explicit overwrite intent. `doctor` checks `all`, `collect`, `query`, `mcp` or `pdf` independently so an optional prerequisite does not disable unrelated work. Redact sensitive `config show` output.

`collect` supports `auto`, `full`, `incremental`, `reconcile`, scoped resource selection and raw-retention/strict/partial/dry-run controls. `--strict` conflicts with `--allow-partial`. Dry-run shows the plan without changing the database. Queries use bounded filters/select/sort/cursor or a structured input file. `clean` targets temp/cache/expired artifacts, never the main database/history/baselines/templates/reports by default.

## MCP transport and target catalog

MVP requires local stdio using the official Go SDK:

```bash
reportgen --workspace /path/to/project mcp serve --stdio
```

Use the actual binary/workspace paths when configuring a client; client configuration formats differ. Protocol stdout contains only MCP messages. Logs go to stderr, supported progress goes through the protocol/diagnostics, and EOF/cancellation shuts the server down cleanly. Remote MCP is advanced work.

| Group | Tool names from §30 |
| --- | --- |
| Workspace/health/freshness | `get_workspace`, `doctor`, `get_sync_status` |
| Collection | `collect_data` |
| Data and metrics | `query_data`, `list_metrics`, `describe_metrics`, `get_metrics` |
| History/comparison | `get_history`, `compare_snapshots` |
| Chart data/export | `get_chart_data`, `export_data` |
| Component/brand discovery | `list_components`, `describe_components`, `list_brands` |
| Templates | `list_templates`, `get_template`, `get_template_schema`, `validate_template`, `save_template`, `preview_template` |
| Reports | `prepare_report`, `generate_report`, `get_report` |

Register only implemented tools and real schemas. Discovery returns small lists; describe supplies full selected definitions and a diagnostic for each requested unsupported/missing item. Template approval is an explicit user CLI action in MVP, not an automatically callable approval tool. Files produced by export/report tools remain inside permitted locations.

Use structured content and input/output schemas where the protocol version supports them. The application payload convention is:

```json
{"schema_version":1,"ok":true,"data":{},"warnings":[],"meta":{}}
```

```json
{"schema_version":1,"ok":false,"error":{"code":"TEMPLATE_NOT_FOUND","message":"Requested template does not exist.","retryable":false},"warnings":[]}
```

These illustrate the source envelope, not fake successful implementations. Source §30 examples show the inner `data` for brevity. Set the appropriate MCP tool execution error indication as well; application JSON does not replace MCP/JSON-RPC protocol errors.

Optional resources such as `reportgen://workspace`, schema/catalog URIs and versioned template/brand/report manifests support discovery. Essential information remains available through tools when the client lacks resource support. Do not load every resource/schema during initialization.

## Small responses and artifact access

Default to summary detail, selected fields, bounded record/byte counts and stable cursor pagination. Batch metric requests and return only a narrative slot's necessary context. Large data uses valid continuation/artifact metadata rather than truncated JSON or raw API dumps. Disclose chart downsampling. Do not claim exact token savings without a model/client benchmark.

Local artifact paths are useful only to clients sharing that filesystem. Return file metadata/references without base64-encoding a large PDF unnecessarily. Authorized remote artifact access belongs to future remote design, not an assumed feature of local stdio.

## Intended workflows

| User goal | Sequence and boundary |
| --- | --- |
| Ask about progress/blockers | `get_workspace` → `get_sync_status` → `get_metrics` / `query_data`; collect only for a needed/requested refresh |
| Draw an interactive chart | Obtain bounded `get_chart_data`; the agent renders in its own environment |
| Design a first template | Discover templates/brands/components/metrics → describe selected items → get schema → validate/save draft → preview → explicit user approval |
| Produce the next report | Reuse an approved template → check freshness/explicitly collect if needed → prepare → provide required narratives → generate |
| Change an approved template | Read it → change a new revision/version → validate/save/preview → obtain approval; retain the old version |
| Work without an agent | Run the equivalent CLI operations; supply Markdown manually if required |

For example, the following target command assumes a configured business context `main` and an already populated local workspace:

```bash
reportgen --workspace ./atlas query issues \
  --project main --status active --limit 20 --format json
```

A target prepare request can select the reporting interval and resolve `latest` once to a fixed snapshot:

```bash
reportgen report prepare \
  --template client-weekly@1.0.0 --project main \
  --from 2026-12-01 --to 2026-12-07 --snapshot latest --format json
```

Here `--to` is exclusive. Use the returned report ID/context to supply narratives and generate the report; a later collect must not replace its pinned input. These examples have not been executed as product commands in this documentation revision.

## Diagnostics and exit behavior

Diagnostics use a stable machine code, `info`/`warning`/`error` severity, human message, relevant path, retryability and useful suggestions. The source code catalog includes GitHub/auth/rate-limit failures, workspace/config/database problems, partial sync/incomplete snapshots, metric/query limits, template/brand/narrative conflicts, rendering/layout errors and policy/path denial (§37). Distinguish missing data and partial success from generic failures.

The source's **proposed** CLI exit codes are:

| Code | Meaning | Code | Meaning |
| --- | --- | --- | --- |
| 0 | Success | 6 | Network/API failure |
| 1 | General error | 7 | Partial collection |
| 2 | Invalid arguments/configuration | 8 | Validation failure |
| 3 | Missing dependency | 9 | Rendering failure |
| 4 | Authentication failure | 10 | Workspace busy |
| 5 | Permission denied | | |

Document cancellation behavior for the selected platforms instead of inventing a universal exit code. See [TESTING.md](TESTING.md) for parity, limits and failure checks, [REPORTING.md](REPORTING.md) for report state and [CONSTRAINTS.md](CONSTRAINTS.md) for permissions.
