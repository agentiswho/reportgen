# Handoff

Leave a handoff when work moves to another person, agent or session, or must resume after a pause. An ordinary edit or completed task does not require a separate handoff file.

Use the issue/PR when it holds the continuation context. If a local record is needed, use [HANDOFF.md](../templates/HANDOFF.md) under `.agents/handoffs/`; omit irrelevant sections. Include:

- The task and accessible work state: exact revision, branch, or uncommitted paths and where they can be obtained.
- What is verified, what remains, and commands/results or links sufficient to check it.
- The next concrete action and intended receiver, without implying they are already assigned or running.
- Any actual blocker, decision or constraint affecting that action, with the party who can resolve it.

The receiver inspects the actual state, scope and evidence before continuing. Missing optional fields do not block work; inaccessible changes or a missing essential contract do. Update ownership in the authoritative task when authorized and avoid competing active executors. A handoff does not grant new authority or prove completion.
