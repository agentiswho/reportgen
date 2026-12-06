# Product glossary

Definitions summarize the [master specification](MASTER-IMPLEMENTATION-PROMPT.md). Use these distinctions in schemas, metrics, interfaces and reports.

## Scope and source data

| Term | Meaning |
| --- | --- |
| Workspace | Local configuration, durable database, templates, brands and artifacts, isolated by GitHub host/principal/permitted scope |
| Project context / `project_ref` | A configured business reporting scope that can span repositories and GitHub Projects; several contexts can share a workspace |
| GitHub Project | A source Project with fields, options, items and iterations; independent from a business context or repository |
| Project item / membership | A particular entity's membership in a Project, with its own item ID and field values; one issue can have several |
| WorkItem | A unified analytics/query projection over preserved source entities and memberships; not a replacement for their distinct identities |
| Raw state / normalized status | Source issue state or Project field value versus its configured semantic mapping; closed does not automatically mean completed |
| Issue type / label / priority | Independent source concepts; label fallback for a missing issue type needs an explicit mapping |
| Milestone / iteration | A delivery goal, possibly with a due date, versus a configured work interval; neither is interchangeable with a Project |
| Parent-child / dependency | Structural decomposition versus a blocking relationship; use separate relationships and avoid counting both parent and child work |
| Capability | Observed support/access for a host/account/feature: supported, unsupported, permission denied, disabled or unknown |

## Persistence and analytical evidence

| Term | Meaning |
| --- | --- |
| Checkpoint / watermark | Per-resource/scope successful-sync state and conservative change boundary; advance only with the corresponding committed work |
| Overlap / reconciliation | Re-fetching a time window near a watermark versus periodically checking complete identity/membership state; both address missed changes |
| Tombstone / unavailable | Confirmed deletion evidence versus data that cannot currently be read; 403/404 alone does not prove deletion |
| Snapshot | A pinned selection of retained resource versions with completeness/freshness information, not an ID for a mutable database or an atomic view of all GitHub |
| Baseline | A named comparison reference including snapshot, scope, estimates/dates and metric definitions; an approved baseline is not updated automatically |
| `occurred_at` / `observed_at` | A trustworthy source event time versus when ReportGen saw the state/change; observation alone cannot supply an exact occurrence time |
| Provenance / coverage | Where/when/how a result was derived versus how much eligible input has trustworthy required data; coverage is specific to the result |
| Estimated / allocated / actual / remaining effort | Separate recorded planning, assignment, labor and remaining-work quantities; missing actual effort stays null |
| Lead time / cycle time / active duration | Creation-to-completion, reliable start-to-completion and time in mapped active states; these elapsed durations do not measure actual human labor |
| Story point | A separate estimation unit; no implicit conversion to hours |
| Metric version | The versioned formula/scope/missing-data contract needed to interpret and compare a computed value |

## Document and interface artifacts

| Term | Meaning |
| --- | --- |
| Product template | Versioned declarative report structure, queries, components, narrative slots and design rules; `.agents/templates/` separately holds engineering record forms |
| Component / descriptor | A trusted renderable document building block and its versioned schema/data/layout/renderer-support description |
| Brand profile | Independent versioned identity, tokens, local assets and fonts; not inferred from the GitHub organization or report audience |
| Narrative slot / binding | A constrained place for Markdown analysis versus a limited reference filled from declared computed metrics/queries |
| Report instance / resolved document | A particular run's pinned inputs/data/narrative versus the compiled semantic document ready for layout/rendering |
| Manifest / artifact | Provenance, versions, diagnostics/references and checksums versus an actual generated output file |
| Reporting period / data as of / generated at | The analyzed interval, source-data observation reference and rendering time; these three times can differ |
| Publication policy / export profile | Authorization/redaction rules versus output detail/volume; `full` does not bypass publication policy |
| Agent package | A policy-filtered portable data export with schemas, metric definitions, history/chart data and missing-data guidance |
| MCP | Model Context Protocol; a local stdio adapter to shared services in MVP, with resources as optional discovery support |
| Regeneration | Re-rendering a retained report instance from its pinned inputs; a new report against fresh data is a separate operation |

Operating terms such as role ownership and handoff are defined by the [agent protocols](../README.md); they do not create product permissions.
