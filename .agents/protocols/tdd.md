# Tests and verification

Apply the [agent security protocol](security.md) to fixtures, test output and artifacts before storing or sharing evidence. Use only synthetic credentials, identities, paths and malicious instructions for security tests, with fake publishers or authorized isolated private targets. Check exact payloads, artifact contents/metadata, fail-closed errors, alternate output paths and unchanged remote state on denial. Keep matched values out of logs; mark absent runtime protection `NOT_IMPLEMENTED` or `NOT_VERIFIED`. A documentation check is not evidence that these runtime acceptance tests passed.

The change owner is responsible for relevant tests. A separate test task or test engineer is useful for independent acceptance, complex failure scenarios or specialist verification; it is not a prerequisite for every edit. [TestGen](../skills/testgen/SKILL.md) is optional scaffolding, never a substitute for assertions.

## Behavioral changes

1. Derive tests from observable acceptance criteria. For a bug, reproduce the failure. Cover the relevant error/boundary case, not every hypothetical variation.
2. Run the focused test before implementation where practical. RED must fail because behavior is missing/wrong; missing Go, a missing module or broken setup is not meaningful RED. If reproducing first is impractical, state why and provide another regression check.
3. Implement the smallest correct change, run the focused test to GREEN, then relevant regression checks. Do not weaken assertions, change expected results merely to pass, or fake successful behavior.
4. Record commands, actual results and material skips. If failures predate the change, establish that with evidence; do not label them unrelated by assumption.

Once a Go module exists, use the repository's configured commands. Typical checks are `gofmt` on changed Go files, `go test ./internal/<affected-package>/...`, then `go test ./...`, `go vet ./...` and `go build ./cmd/reportgen` as applicable. Run race checks for concurrency changes where supported. Inspect actual paths and build tags first; these examples are not claims that a module or commands currently work. Do not run broad checks repeatedly without new changes or unresolved failures.

## ReportGen-specific test boundaries

- Ordinary tests run offline without real GitHub credentials. Use fake `gh`, fixtures and temporary workspaces/databases. Test pagination, partial responses, retries and cancellation when touching that boundary.
- Metrics use small datasets with independently calculable expected values, including missing versus zero. Sync/storage changes need relevant idempotency, transaction, migration and recovery cases.
- CLI/MCP changes verify their machine-readable contracts and semantic consistency through shared services. Rendering/policy changes verify extracted content, confidentiality and relevant visual/RTL/pagination behavior; file existence alone is insufficient.

## Documentation and bootstrap changes

Do not invent RED/GREEN evidence or add tests that merely mirror prose. Review the content against the request and product specification, check local links/paths and cross-document consistency, and inspect the final changed files for scope and accidental overwrites. For a low-impact nonbehavioral change, use the relevant direct check instead. Report which checks ran; no application test is required when application behavior did not change. Independent review still applies to consequential rules or contract changes.

A separately assigned test artifact can be accepted with meaningful RED evidence and a usable handoff on a working branch. Do not merge deliberately failing tests to the default branch. The delivery change must integrate those same tests with GREEN evidence.
