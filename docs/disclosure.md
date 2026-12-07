# Disclosure policy (in progress)

The disclosure service is under development for Issue #17. A configured policy can filter the local issue query as described below. Agent context, export, report and external publication enforcement are not yet implemented; the evaluator alone is not protection for those operations.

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
            full: [issue.id, issue.number, issue.title, repository.name, repository.id, repository.owner]
```

With an explicitly configured policy, `query issues` uses a fixed internal, local, full-detail query and returns the versioned partial schema in `internal/workspace/policy_issues.schema.json`. It omits denied fields before writing output and verifies retained issue ownership against the workspace and repository. The query requires grants for repository name, ID and owner, and issue ID and number before lookup. These fields select and verify the source and determine ordering and page membership. Raw snapshot identifiers and observation times are withheld because a raw snapshot can change when a denied field changes; specifying a raw snapshot identifier is denied in this projection. Issue snapshots do not currently establish repository visibility: the query therefore requires explicit permission for private repositories and otherwise returns `POLICY_VISIBILITY_UNKNOWN`. The source host is not disclosed in this initial projection. Allowed result content is subject to an 8 MiB serialized-size budget; `QUERY_LIMIT` indicates that the caller should reduce the item limit. Denied issue fields are not read into the projection or used for field validation.

With a configured policy, `query repositories` uses the versioned partial schema in `internal/workspace/policy_repositories.schema.json`. A retained public observation does not establish current visibility: this local query therefore requires private-repository permission and otherwise returns `POLICY_VISIBILITY_UNKNOWN` before checking a run. The query requires repository ID, name and owner grants for membership, provenance and ordering. URL, visibility and archive values are read only when permitted. Run identifiers and observation times are withheld, and raw run selection is denied; returned visibility describes the retained observation, not a live check. The same 8 MiB result budget applies.

With a configured policy, local collection requires an explicit `audiences.internal.collect` grant with both `allowed: true` and `private_repositories: true`; otherwise it fails before source collection. The stored source principal is checked again before a write. A collection grant permits retaining the configured raw source data, including issue bodies only when body collection is separately enabled; field grants control disclosed query projections rather than selectively filtering storage. The collection receipt reports only successful completion; snapshot identifiers, reuse and repository counts are withheld. Raw repository dry-run previews, backups and workspace upgrades remain unavailable while a policy is configured. This prevents those unfiltered paths from ignoring the policy. Redacted workspace metadata remains available. The service uses the policy observed when an operation begins; it does not revoke an operation already in progress after a concurrent configuration change. Existing workspaces without a configured disclosure policy retain the current internal-only query behavior.

The remaining integration must bind snapshot visibility and authenticated adapter identity, classify destinations independently of caller-selected presentation, enforce field restrictions across all results and artifacts, and isolate cached results. The local query relies on the workspace directory being owned by the current OS user; it is not an authentication mechanism for a caller. The stored GitHub principal identifies the collection source and does not authenticate the caller. This local path must not be exposed as authorization for a future MCP or external adapter.

No results are cached by this local query. Any future cache must bind the verified repository and retained snapshot or observation as well as the policy and principal scope.
