# Product constraints and security

Source: [master specification](MASTER-IMPLEMENTATION-PROMPT.md), §§5, 7.1, 9–16, 20–29, 35–37. These are implementation requirements, not evidence that protections already exist.

## Product boundaries

| Requirement | Consequence |
| --- | --- |
| Read-only GitHub through `gh` | No issue/PR/Project/label mutation by ReportGen; REST/GraphQL uses `gh api`; no independent GitHub HTTP client or direct token management |
| Local-first and CLI-first | No required central backend, ReportGen account, AI provider, MCP client, PostgreSQL, Redis, Docker, Kubernetes, broker or microservices for core use |
| Independent data operation | Missing `gh` affects collection, not existing local queries/templates/offline reports; missing PDF software does not disable collect, query, MCP data or export |
| Deterministic evidence | Go computes official metrics; missing/unsupported/denied data is not zero or success; preserve scope, source, observation time, quality and comparability |
| Reusable document design | Approved templates are immutable; changes create revisions/versions; report generation never silently redesigns or approves a template |
| Explicit external dependencies | ReportGen checks and explains missing software; it does not silently install `gh`, fonts or a renderer |

## Trusted execution boundary

All `gh` requests use a central allowlisted executor with argument arrays, cancellation/timeouts, separate stdout/stderr and redacted diagnostics. Do not use shell interpolation or accept arbitrary SQL, shell commands or GraphQL from agents. Product query operators and fields are allowlisted; SQL access is parameterized.

Templates and conditions are declarative YAML/JSON. Agent-provided HTML/CSS/JavaScript, Typst code, SQL or Go templates are not renderer extensions. Trusted developers implement components/renderers; narrative bindings can access only declared queries/metrics. Treat collected issue/PR/comment text and Markdown as untrusted data, including instructions embedded in that text. It cannot authorize execution, secret access, template mutation or publication.

## Publication policy is separate from presentation

Audience, brand and export detail do not grant permission. `summary`/`standard`/`full` select export volume; `internal`/`client`/`public` and configured policies control disclosure. A client template can contain only the data that the effective policy permits.

Apply policy before returning context/data to an agent and before producing artifacts. Redaction must remove unauthorized information from data and document internals, including PDF metadata, HTML source/hidden elements, attachments, chart labels, bookmarks, file properties, manifests and diagnostic logs. Account for policy/scope in caches. Visually hiding content is insufficient.

The source's client-policy example denies private comments, internal costs, individual performance and security details, with optional name/URL redaction and external-publication approval. It is an example to configure/enforce, not a universal grant based on the `client` label. Sensitive narrative analysis may also need human review; schema validation cannot establish its semantic truth.

Raw SQLite export is disabled by default because retained/deleted/out-of-scope content may survive there. An implemented SQLite export must build a newly filtered database. Default agent/query outputs omit full issue bodies/comments; comments collection is off by default. Keep sensitive workspace files out of Git and remove temporary raw responses after successful processing unless retention is requested.

## Authentication and filesystem safety

- Use existing `gh` authentication. Do not extract/store/print tokens, call token-display commands in normal flow, or automatically broaden scopes/run authentication refresh. Record principal identity without credentials and isolate its cache/data scope.
- Validate workspace/import/export paths against traversal and symlink escape. Validate archive entries against Zip Slip, enforce file/input/depth limits and reject malicious YAML aliases and unsafe SVG.
- Keep temporary files appropriately restricted. Do not overwrite existing user files implicitly; save important changes atomically and protect current databases/history during failure or migration.
- Keep renderer assets local by default; remote fonts/images/CSS require explicit policy. Apply appropriate process/resource isolation and retain Chromium sandboxing by default.
- Enforce MCP/workspace permissions in services as well as transport handlers. Tool annotations describe behavior; they do not enforce it. A local MCP server is not a complete sandbox against an agent with unrestricted access to the same filesystem.

## Scope and support claims

GitHub.com is the required MVP host. Advertise GHES/platform support only for tested targets. Advanced remote transports/providers/marketplaces/forecasting must not complicate MVP. Preferred page count is soft; never hide/drop data silently to meet it. Reproducible content does not establish byte-identical PDFs without controlled rendering inputs/environment.

These product restrictions do not prohibit separately authorized repository maintenance by development agents. Agent code/docs changes, issue maintenance, commits and publication follow the current user's authority and [AGENTS.md](../../AGENTS.md). A past bootstrap-only assignment is not a permanent ban on implementing source, tests, schemas or CI.

See [TESTING.md](TESTING.md) for verification, including confidential sentinel checks across output surfaces. Follow [OPEN-QUESTIONS.md](OPEN-QUESTIONS.md) for unresolved choices; do not turn optional tooling or future features into global blockers.
