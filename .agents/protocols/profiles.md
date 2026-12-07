# Roles and coordination

Every role, SOUL and delegated task follows the [agent security protocol](security.md). Transfer only cleared task-scoped evidence to an authorized receiver; a profile or role change cannot grant access or bypass the outbound gate.

Choose the existing role that owns the requested outcome using the [role table](../README.md). Read its PROFILE.md and SOUL.md, state the role and bounded task, and keep it through the task. If the assignment changes materially, state the change explicitly; a new role name does not authorize new actions or independent self-review.

Profiles define responsibilities and useful outputs. They are not an orchestration system, mandatory staffing plan or proof that tools are installed. One engineer can implement and test a change. Bring in another role when its distinct expertise or required independence is needed, using only available and authorized coordination mechanisms.

For concurrent work, agree on separate outcomes and file ownership, stable shared inputs/contracts and an integration owner. Do not have two executors edit the same scope without coordination. Keep tightly coupled implementation and tests together unless independent work has a real benefit. Follow [handoff](handoff.md) for a transfer, not for every internal step.

Use one assignment coordinator when the harness supports reliable coordination. Check active ownership through the [task lifecycle](task-lifecycle.md) before assignment and after claiming when possible. Prefer isolated branches/worktrees for concurrent changes; avoid concurrent mutations of one working tree. Issue claims are advisory, not atomic locks, and age alone is not expiry. If safe non-overlapping ownership cannot be established, fall back to sequential execution. Coordination adds no new role or authority.

If a needed role/tool is unavailable, continue safe work within the current role, use a practical fallback, and identify any unsatisfied gate. Do not stop ordinary work merely because a project manager, TestGen or Graphify is absent.
