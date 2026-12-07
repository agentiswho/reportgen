# Durable knowledge

Apply the [agent security protocol](security.md) before retaining or sharing knowledge. Classify each record; tracked memory must be approved public-safe durable knowledge with repository-relative references and sanitized excerpts. Keep restricted runtime state outside the repository or in approved ignored storage with access controls and retention; it is not a second task tracker. Never retain raw environment, session or machine context, personal paths, transcripts or secret-bearing output.

Update memory only when a verified fact, decision or lesson would save a future session meaningful investigation. No entry is required for every task, test run or handoff.

- `memory/DECISIONS.md`: consequential accepted decisions, their rationale and tradeoff. Use an existing ADR as the canonical record and link it; avoid a second full copy.
- `memory/LESSONS.md`: non-obvious failure/recovery patterns and how to avoid recurrence.
- `memory/STATE.md`: useful verified project checkpoints, not a second issue tracker. Date observations that can become stale.
- `memory/profiles/<role>.md`: knowledge unique to that role. Do not repeat shared entries in every profile.

A short entry needs the fact/decision, why it matters and a source/revision; include a real date for time-sensitive observations. Mark proposals and unknowns explicitly. Supersede stale decisions with the reason and replacement reference rather than silently rewriting history. Current source and verified task evidence take precedence over stale memory; flag genuine conflicts with requirements before acting.

Never store credentials, full conversations, raw logs or unsupported conclusions. An issue update or final answer is sufficient when nothing durable was learned.
