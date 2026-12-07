# Release and deployment

Apply the [agent security protocol](security.md) to release/deployment tools, logs, notes and artifacts before any transfer. Inspect visible and embedded data, archive paths, debug/source paths and metadata using synthetic checks where appropriate; minimize scoped authentication without exposing values. Uninspectable artifacts, protected data or an unavailable required gate block publication. Share only cleared evidence with repository-relative references.

ReportGen is distributed as a local CLI binary; a hosted service is not assumed. Apply this protocol when preparing/publishing a release or deploying to an explicitly identified target. It is not a gate for ordinary local implementation.

## Prepare before execution

- Identify the authorized operation, target/version and source revision. Distinguish building locally, publishing downloadable artifacts and installing/deploying them.
- Verify applicable acceptance checks, CI and independent review for that revision. Confirm license/publication decisions and release trigger/policy before public release.
- Build only claimed supported platforms with corresponding verification. Check archive contents, checksums, version/help and installation/smoke behavior as appropriate; never advertise an untested platform as verified.
- Check configuration and secret references without exposing values. For upgrades that change workspaces or SQLite, establish migration compatibility, backup/recovery and required verification before changing user data.
- Use the actual configured workflow/runbook. Define a safe recovery appropriate to the operation: an earlier binary may not undo a database migration. Do not invent infrastructure, commands or rollback guarantees.

## Execute and verify

Complete the preparation and reviewable artifacts before seeking a missing final authorization. Do not ask again if the user or approved policy already authorized the operation. Without publication/deployment authority, stop at the prepared artifact and explain the exact remaining action.

Perform only authorized steps, then verify the published artifact or actual installed version and relevant smoke behavior. A successful build/upload is not evidence that a running installation works. On failure, stop dependent steps, record the observed state and recover only within authority; preserve useful evidence without secrets.

Use the native release/deployment record or [DEPLOYMENT.md](../templates/DEPLOYMENT.md) for an actual deployment attempt. A binary-only release can use concise release/check evidence without filling environment/cluster fields. Report incomplete verification plainly and do not claim rollback until restoration is observed.
