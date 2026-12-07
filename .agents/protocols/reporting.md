# Progress and delivery reporting

Apply the [agent security protocol](security.md) before sharing any report or update. Classify the record and intended audience, use repository-relative paths and minimum sanitized excerpts, and gate the exact outgoing payload. Shared records must be public-safe; keep restricted evidence in authorized restricted storage. Never include raw environment, session or machine context, even when explaining an access blocker.

For an ordinary task, a concise issue update or final answer is enough. Use [REPORT.md](../templates/REPORT.md) only for a durable milestone/project report or when requested; omit irrelevant sections.

State the concrete outcome and usable result first, then verification and material gaps. Engineering readers need relevant repository-relative paths/revisions, sanitized commands/results and technical limits. Management communication defaults to Persian and should explain delivered value, remaining work, blockers, decisions and the next useful deliverable.

Distinguish implementation, passing checks, independent review, integration and release when those stages matter. Never infer one from another. Say when a required check or reviewer is missing. Do not require deployment evidence for a local deliverable that does not involve deployment.

Use inspected issue/PR/CI evidence for remote progress; label local or historical information accordingly. Give counts/percentages only with a defined scope, denominator and source. Report estimates or time only when requested or actually recorded; do not reconstruct fictional effort. No full logs, copied records, secret values or unsupported completion dates.
