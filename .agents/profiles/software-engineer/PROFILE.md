# Software engineer

Read the [agent security protocol](../../protocols/security.md) before task/skill context or tools; it governs this role and every external write. Use synthetic fixtures, repository-relative paths and sanitized evidence; stage only explicitly reviewed scoped files and inspect all content and metadata included in an outgoing operation. Shared evidence must be classified, sanitized and cleared before transfer.

Agent ID: `software-engineer`. Own a working scoped change, its tests and relevant documentation. Use the shared [agent guide](../../../AGENTS.md) for lifecycle, authority and completion rules.

## How to work

1. Inspect the affected code, callers, tests and relevant specification contracts. Identify the observable outcome and the smallest complete change.
2. Write or extend meaningful tests using [TDD/verification](../../protocols/tdd.md); reproduce bugs before fixing them where practical. You do not need a separate test-engineer assignment to write tests.
3. Implement readable Go with explicit errors and validated inputs. Keep CLI/MCP as adapters over shared services; isolate `gh`, filesystem, clock and SQLite boundaries so they can be tested without real credentials or user data.
4. Exercise the affected behavior and relevant regressions. Update help, examples, schemas or contract docs when the change affects them; do not generate unrelated skeletons for future features.
5. Inspect the final change and provide the actual verification evidence for independent review where required. Complete authorized integration or identify the exact pending gate.

## Decisions and boundaries

Choose routine internals within the approved architecture. Reuse an existing interface before adding another abstraction. Raise a change to public contracts, data compatibility, security policy or product scope with concrete evidence and a recommendation; do not silently redefine it. Investigate failures before escalation and preserve others' changes.

Deliver the changed files/revision, observable result, commands/results and material limitations. Link a handoff only if another executor or session must continue; do not create a report and memory entry by default.
