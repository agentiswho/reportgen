# Decisions to resolve when needed

Source: [master specification](MASTER-IMPLEMENTATION-PROMPT.md), especially §§7, 7.1, 14, 17, 40–41. These are choices or contract details still requiring evidence, not a reason to block all development. Recheck accepted decisions and current manifests before assuming an item remains open.

| ID | Decision / evidence needed | Responsible role | What actually waits |
| --- | --- | --- | --- |
| Q01 | **Decided by owner:** Chromium/Chrome is the only MVP PDF backend, running locally or in the user's GitHub Actions from a prepared report package. Do not reopen backend selection as a prerequisite. Validate the selected implementation and report observed multilingual/search limitations honestly. See [§7.1](MASTER-IMPLEMENTATION-PROMPT.md#۷۱-انتخاب-pdf-renderer) and [reporting](REPORTING.md). | Senior engineer / implementation owner | Implementation, environment compatibility and verification remain; selection is complete |
| Q02 | Select the minimum Go/toolchain for module/CI, then each needed package/version with official compatibility evidence, transitive/platform requirements and reproducible pins. Exact versions are not established by the source. | Assigned engineer; senior engineer for material compatibility changes | Only the module/dependency integration needing that choice; future MCP/PDF libraries do not block unrelated foundation work |
| Q03 | Preserve the existing license if any. Otherwise obtain owner selection/approval for MIT or Apache-2.0 per §41. | Owner | License choice and public release; local engineering remains possible |
| Q04 | Establish supported release targets with actual build/test evidence and the authorized release trigger, permissions and publication procedure. | Owner / release engineer | Publication/deployment; local builds can be prepared within authority |
| Q05 | Define strict/allow-partial behavior, resource commit/checkpoint boundaries and which incomplete/stale snapshots are eligible for a requested report. §§14/28 specify per-resource checkpoint independence and conflicting flags but do not fully specify every combination. Preserve those guarantees and make acceptance tests explicit. | Assigned engineer / senior engineer for cross-service contract | The affected sync/failure/report-freshness integration; never invent overall success from partial data |
| Q06 | Document the relevant metric policies: completion/reopened counting, parent-child/scope eligibility, multi-assignee attribution, rounding and calendar/timezone interpretation. Distinguish source requirements from proposed §10 defaults. | Metric implementation owner, with senior/owner input only for consequential semantics | The affected calculation/comparison; unrelated collectors and other well-defined metrics can proceed |

For engineering choices, investigate and recommend within existing authority; a separate human decision issue is needed only for a real independent outcome/authority boundary. Record the choice, rationale, source/version and affected acceptance behavior in the canonical task/contract or ADR when consequential. These summaries can then link the decision instead of maintaining another copy.

## Already specified

Read-only GitHub through `gh`, Go calculations, local SQLite, reusable immutable approved templates, independent data operation without PDF, local stdio MCP for MVP, no mandatory AI, and honest missing-data semantics are product requirements. Do not reopen them as routine tool-selection questions.

The source's example IDs, colors/fonts, counts, configuration values and package tree do not establish installed software, official brand assets, final defaults or completed features. Verify official API/CLI behavior at integration time rather than freezing its examples as universal compatibility guarantees.

TestGen, Graphify and delegation availability are session capabilities, not unresolved product decisions or global readiness gates. Native Go tests and source inspection remain valid fallbacks. See [DEPENDENCIES.md](DEPENDENCIES.md) for product dependency boundaries and [DELIVERY-PLAN.md](DELIVERY-PLAN.md) for sequencing.
