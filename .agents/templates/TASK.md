# [Action verb + deliverable]

<!-- Before shared use, apply the [agent security protocol](../protocols/security.md). Classify the record and audience, use repository-relative paths and sanitized minimum evidence, and clear the exact payload through the outbound gate. Keep restricted runtime evidence outside tracked records; never include raw environment, session or machine context. This template does not grant publication authority. -->

Use this form to author a GitHub Issue; omit irrelevant sections. The following metadata block is for drafting only: apply its values as GitHub labels/milestone and omit it from the published body.

## Authoring metadata

- **Type:** `type:[type]`
- **Priority:** `priority:[P0|P1|P2|P3]`
- **Status:** `status:[backlog|planning|ready|blocked]`
- **Executor:** `executor:[agent|human-optional|human-required]`
- **Agent:** `agent:[profile-id]`
- **Component:** `component:[area]`
- **Milestone:** [Current milestone, if applicable]

## Objective

[Describe the required outcome, why it matters, and who benefits.]

## Scope

- [Required behavior or implementation step.]
- [Relevant module, approved technology, interface, or constraint.]

## Inputs and outputs

- **Inputs:** [Required data, parameters, files, or starting conditions.]
- **Outputs:** [Expected behavior, artifact, response, or decision.]

## Acceptance criteria

- [ ] Given [condition or input], [observable expected result].
- [ ] [Relevant failure, edge case, or regression behavior, if applicable.]

## Verification

[Focused test command, manual procedure, or other reproducible evidence, including expected results and any required environment.]

## Dependencies / blockers

- **Start:** [Issue link or decision — artifact/access required before work can begin.]
- **Delivery gate:** [Issue link — later integration/acceptance needed before delivery; does not prevent useful work from starting.]

## Planning and execution

- **Size / refinement:** [Behavioral scope, complexity, integration and verification risks; unresolved execution choices to settle near Ready.]
- **Estimate:** [Record before execution: range/unit, assumptions, uncertainty and comparable measured history, or state no history exists. Backlog forecasts may remain unset.]
- **Actual / learning:** [After execution, record measured effort/elapsed/blocked time only where measured, preserve the original estimate and explain comparable variance. Missing timing remains unknown.]

## Human action

- **Action:** [What the human should do and why.]
- **Requirements:** [Required access, tools, or environment.]
- **Return:** [Expected result or sanitized evidence.]
- **Verification:** [Who checks the returned result, and how.]
- **Continuation:** [Which work can resume or who receives the result.]

## References / out of scope

- **References:** [Relevant source files, requirements, or approved decisions.]
- **Out of scope:** [Adjacent work explicitly excluded.]
