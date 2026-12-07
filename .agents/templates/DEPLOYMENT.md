# Deployment — [Deployment ID / service / version]

<!-- Before shared use, apply the [agent security protocol](../protocols/security.md). Classify the record and audience, use repository-relative paths and sanitized minimum evidence, and clear the exact payload through the outbound gate. Keep restricted runtime evidence outside tracked records; never include raw environment, session or machine context. This template does not grant publication authority. -->

- **Change / release:** [Task, PR or release reference]
- **Target:** [Environment, service, cluster/namespace or equivalent deployment destination]
- **Deployer:** [Agent profile ID or human]
- **Authorization:** [Approval or applicable authorized deployment policy; otherwise NOT AUTHORIZED]
- **Artifact:** [Version, source commit, immutable image digest or artifact checksum, and provenance link]
- **Previous state:** [Previously deployed revision and observed health; none for a first deployment]

## Preflight and go/no-go

| Required check | Result | Evidence / limitation |
| --- | --- | --- |
| [Artifact integrity / required CI and review / access / configuration / target health or migration readiness] | [PASS / FAIL / NOT_RUN / N/A] | [Observed evidence or reason] |

- **Decision:** [GO | NO-GO | PENDING] — [Reason; reference approval when needed.]
- **Configuration changes:** [Relevant non-secret differences and configuration/secret reference names where safe.]

## Execution plan

- [Exact target-scoped procedure or link to a versioned runbook; specify order, migration or traffic changes, and expected observable result.]

## Recovery / rollback plan

- **Trigger:** [Failure condition or verification deadline requiring recovery.]
- **Recovery target and procedure:** [Prior immutable artifact or approved forward recovery, state/data compatibility, safe commands/runbook and relevant backup evidence.]
- **Authority and verification:** [Who may execute recovery, required approval, and how restored service/data will be verified.]

## Execution record

- **Started / ended (UTC):** [Actual timestamps; not started if still planning.]
- [Performed step / command (sanitized) → observed result — timestamp/evidence; record failures, retries and deviations.]

## Post-deployment verification

| Check | Result | Evidence |
| --- | --- | --- |
| [Running artifact matches intended version / readiness / user-facing smoke test / relevant data or monitoring check] | [PASS / FAIL / NOT_RUN / N/A] | [Observed target, time and result] |

## Outcome

- **State:** [NOT_STARTED | IN_PROGRESS | ABORTED | FAILED | PARTIAL | DEPLOYED_UNVERIFIED | VERIFIED | ROLLED_BACK]
- **Observed final state:** [Actual running version(s), target health and known user/data impact; unknown if not checked.]
- **Incident / follow-up:** [Outstanding risk, escalation or corrective action with owner, if any.]

<!--
AUTHORING RULES
- This is a plan and execution record for one deployment attempt and target. If a release was only built or published, do not claim deployment. For multiple environments, use distinct records or clearly separated attempts.
- Before execution, complete target, deployer, authorization, exact artifact, previous state, applicable preflight, execution and recovery plans. A GO decision does not itself grant authority. Do not execute if required approvals, checks or recovery conditions are missing. Record NO-GO or PENDING and the reason.
- Check artifact identity/provenance, required CI/review evidence, correct target/access, configuration, secret references, health and capacity, and compatibility/migrations as applicable. Record N/A only with a reason where material. Never include secret values or copy environment dumps.
- For a destructive or irreversible change, document the risk, approved recovery strategy and required backup/restore evidence before proceeding. Do not promise rollback where it is impossible; use an explicitly approved alternative or stop. On first deployment, define safe cleanup and recovery, rather than inventing a prior revision.
- Execution and verification are observed facts, not planned commands. Record failed, skipped or unexecuted checks truthfully. Mark a rollout VERIFIED only if the intended running artifact and all required target checks, including a relevant functional smoke test, are confirmed. Process readiness alone does not establish user-facing success.
- DEPLOYED_UNVERIFIED: rollout occurred but required verification is incomplete. PARTIAL: only part of the intended target/change is applied. FAILED: attempted deployment failed; record current state and recovery status. ABORTED: stopped without completing the attempt; disclose any changes. ROLLED_BACK: recovery was performed and restoration verified. If recovery is attempted but not verified, record FAILED/PARTIAL as appropriate and escalate.
- Link existing runbooks, review and CI evidence rather than copying them. Keep minimal actual timing and evidence sufficient to investigate or reproduce results. Never claim authority from the template itself.
- Remove unused placeholders and authoring instructions from the completed record; retain unknowns and material failures explicitly.
-->
