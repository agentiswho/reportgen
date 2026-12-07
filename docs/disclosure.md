# Disclosure policy (in progress)

The disclosure evaluator and configuration parser are under development for Issue #17. They do not yet filter retained records or authorize an external destination. Do not treat them as active protection for an agent, export, report or Git operation.

A `security.disclosure` layer is closed-world: missing audiences, operations and fields deny. An absent layer imposes no additional restriction; explicitly configuring an empty layer denies all. Global, workspace and explicit override layers are intersected. A layer cannot grant what another configured layer denies. External-publication approval is required if any configured layer requires it. Detail grants must be nested: `summary` is a subset of `standard`, which is a subset of `full`.

```yaml
security:
  disclosure:
    require_external_approval: true
    audiences:
      internal:
        query:
          allowed: true
          private_repositories: false
          fields:
            summary: [issue.id]
            standard: [issue.id, issue.title]
            full: [issue.id, issue.title]
```

Until service enforcement is integrated, explicitly configuring any disclosure policy causes existing issue and repository data operations, backups and workspace upgrades to fail with `DISCLOSURE_ENFORCEMENT_UNAVAILABLE`. This prevents the existing unfiltered paths from ignoring the configured policy. Redacted workspace metadata remains available. The guard uses the policy observed when an operation begins; it does not revoke an operation already in progress after a concurrent configuration change. Existing workspaces without a configured disclosure policy retain the current internal-only query behavior.

The remaining integration must bind principal, repository identity, membership and visibility to trusted storage, classify destinations independently of caller-selected presentation, enforce field restrictions before results or artifacts, and isolate cached results. Those checks are not implemented by the configuration parser or evaluator alone.
