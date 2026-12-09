# Reusable templates and report generation

Source: [master specification](MASTER-IMPLEMENTATION-PROMPT.md), §§7.1, 22–27, 34. This is the intended reporting contract. Here, a product template defines a report; the separate `.agents/templates/` directory contains engineering record forms.

## The artifacts and their roles

| Artifact | Contains |
| --- | --- |
| Template | Declarative YAML/JSON structure, ordered components, layout, audience/purpose, parameters, queries/metrics, narrative slots, brand reference and missing-data rules |
| Component descriptor | Versioned ID, description/category, properties/schema, required data, layout constraints, supported renderers and example |
| Brand package | Independent versioned identity/tokens, colors, typography, logos/local assets, font licenses and document/chart conventions |
| Narrative | Human/agent Markdown for declared slots, tied to the report/context/snapshot and constrained bindings |
| Report instance | Particular run's template version, snapshot, actual parameters, resolved data/metrics/brand, narrative and artifact references |
| Resolved document | Compiled semantic document built from pinned data and validated inputs, ready for layout/rendering without live GitHub |
| Manifest | Input versions/hashes, reporting period/as-of/generation time, engine/renderer, diagnostics/omissions and output paths/checksums |

A template is reusable across periods; report-specific values belong in the instance. Template schema version, template version and engine version are distinct compatibility concepts.

## Template lifecycle and validation

Templates have `builtin`, `global` or `workspace` scope, with lifecycle states `draft`, `validated`, `approved`, `deprecated`. Built-ins are read-only; customization creates a global/workspace copy. An approved version is immutable. A change creates a revision/version, retains its predecessor and detects conflicts by hash/version; writes are atomic.

Discovery filters by project, audience, purpose, language, frequency, brand and approval status. Reuse an existing appropriate approved template. Schema validation checks structure/types; semantic validation checks registered components, references and the relevant contract; data-level validation evaluates its required inputs for the selected context/snapshot. Source §§22/30 contain the actual sample formats and operation contracts.

Saving requires schema and semantic validation, safe paths and conflict checks. A saved agent template remains a draft; final approval in MVP is an explicit user CLI action. Preview is labeled Draft/Preview and discloses placeholder narratives. Validation, preview, save and generation never confer automatic approval.

Templates use bounded declarative conditions, never executable code. Every conditional section is already defined by the template; record condition/data-driven omissions in the manifest. Missing-data modes are `error`, `show_notice`, `hide`, `fallback`. A fallback must be declared and semantically honest: estimated effort cannot silently appear under an Actual Hours label.

## Components and brand

The source component families are document, text, metric, chart, data and layout (§23). Examples include cover/metadata, Markdown/callouts, progress/comparison metrics, charts, tables/timelines and stacks/grids/page breaks. Discover short IDs/descriptions first, then request complete descriptors only for selected components. A descriptor must truthfully identify the renderer capabilities that trusted code implements.

Branding is independent from GitHub ownership and report structure. Support default, client, contractor, co-brand and white-label use. Keep the publisher/brand under user control; a ReportGen logo is not mandatory in every user's report. Use official Agent Is Who assets when supplied; otherwise use a neutral professional theme without claiming official branding. The target default uses readable typography, a grid, regular spacing, zero border radius and clear charts. Distribute fonts only with the appropriate license.

## Narrative and numeric bindings

A slot defines its ID, requiredness, language, word limit, source queries/instructions and missing-data behavior. Preparation returns only that slot's necessary permitted context. The writer supplies Markdown; ReportGen supplies trusted computed numbers through limited bindings such as:

```text
{{ metric:progress.count }}
{{ metric:issues.completed }}
{{ metric:effort.remaining }}
```

Bindings access only declared queries/metrics. Validate slot/report/snapshot association and required content; reject unsafe Markdown/HTML and unrestricted file/code references. Preserve the difference between facts, estimates, analysis, assumptions and recommendations. Schema validity cannot establish the truth of every analytical sentence; sensitive reports may need human review.

AI is optional. A person can provide Markdown, or use a template that needs no required narrative. The renderer never needs an AI provider to calculate metrics or lay out a saved template.

## Prepare, generate and regenerate

1. Select the template/version and resolve its project/period parameters.
2. Check freshness, resolve/pin the snapshot and brand version, and apply publication policy before disclosure.
3. Execute permitted template queries and deterministic metrics; materialize the inputs required for reproduction.
4. Create a report ID and the necessary narrative context/slots.
5. Receive narrative, validate required slots and their pinned context, and check final-mode template approval and policy.
6. Compile the resolved document, render trusted components, apply brand and paginate.
7. Validate artifacts, record diagnostics/omitted sections and save the manifest/output metadata.

Preparation does not silently sync GitHub. If freshness is insufficient, make that visible and require an explicit collection request. Generation consumes the prepared instance and never changes the template or switches to new source data. If a new collect occurs between prepare and generate, the original report still uses its pinned snapshot.

Regenerate uses the retained instance/inputs; producing a new report against fresh data is a separate operation. Check cache keys against snapshot, queries/metric versions, template/brand, narrative/context, renderer and publication policy before reuse.

Keep these time concepts separate:

- **Reporting period:** the analyzed interval, internally preferably `[from, to_exclusive)`.
- **Data as of:** the source observation reference, with resource-consistency limitations retained.
- **Generated at:** the actual artifact creation time.

Explicitly convert user-local dates/timezone to the internal range. Preserve inputs and versions for reproducible content; claim byte-identical PDFs only with controlled renderer, fonts, metadata and timestamps.

## HTML/PDF quality and offline operation

PDF/HTML are designed documents with cover, hierarchy, header/footer/page numbers, readable legends, vector charts, valid links, data-as-of/metadata, branding and selectable/searchable text. Persian RTL and English LTR include mixed-script text, repository/issue identifiers, fonts, table direction, dates/timezones, numeral choices and appropriate timeline direction. A Persian calendar is an extension with its own conversion tests.

The owner selected Chromium/Chrome as the sole MVP PDF backend. ReportGen prepares a self-contained HTML/CSS report package with permitted local fonts, images and other assets; a common renderer consumes it locally using an installed browser or in the user's explicitly selected GitHub Actions workflow, which returns the PDF as an artifact. Pin compatible Actions dependencies and browser versions, and render the prepared package without network access. Local execution accepts a configured browser path and diagnoses a missing browser without silently installing it. A cloud run transfers the package and PDF into the user's GitHub Actions and artifact environment, so it requires an explicit user choice and must respect publication policy.

Verify the selected backend with mixed Persian/English, multipage table, SVG, wide Gantt, header/footer/page numbers, licensed custom font/logo and selectable/searchable RTL text. Inspect all pages and test extraction, selection and search in representative viewers; report observed limitations honestly. The backend decision is final, but successful rendering or universal viewer behavior has not yet been established.

Repeat table headers across pages, keep headings with following content, split large Gantt/Kanban sensibly and use landscape when allowed. Handle long titles/names, overflow, oversized legends and widow/orphan text without unreadable font shrinking. Preferred page count is soft. A hard page budget that cannot fit requires diagnostics; shortening/hiding data must follow explicit template policy and remain visible in the manifest.

Required assets must already be in allowed local locations at prepare/import time. Remote fonts/images/CSS are off by default. Rendering uses resource/process isolation and keeps Chromium sandboxing by default. Missing PDF software produces an actionable diagnostic without disabling data-only capabilities.

## Target built-in reports

| Template | Audience and characteristic content |
| --- | --- |
| Client Weekly | Plain management summary, progress, delivered work, milestones, permitted risks, next actions and client decisions |
| Engineering Weekly | Engineering metrics, Kanban/Gantt, issue distribution, PR/review state, dependencies, cycle time, technical risks and appendix |
| Executive Monthly | KPIs, progress trends, delivery outlook, strategic risks and decisions |
| Sprint Review | Scope, completed/remaining work, burn-down, velocity, scope changes and blockers |
| Milestone Report | Progress/due date, complete/remaining work, delay risks and dependencies |

These are required target designs, not claims that template packages currently exist. Release-readiness, handover, final-delivery, risk, scope-change, effort-analysis and organization-overview templates are future additions from §34.

Use [INTERFACES.md](INTERFACES.md) for operations, [CONSTRAINTS.md](CONSTRAINTS.md) for publication protection and [TESTING.md](TESTING.md) for artifact, RTL, confidentiality and reproduction evidence.
