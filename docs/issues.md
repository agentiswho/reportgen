# Issue collection and local queries

Initialize a workspace with an allowed repository, then collect its issues:

```sh
reportgen init --workspace ./example --owner example --owner-type organization --repo app
reportgen collect --workspace ./example --repo app --format json
reportgen query issues --workspace ./example --repo app --limit 50 --format json
```

Collection uses the existing `gh` login. Its transport currently requires Linux and the supported static `gh` version 2.106.1; it does not install `gh`. The client checks the authenticated account and verifies that every GraphQL issue or relation response contains that same viewer and the selected repository identity. If the account, scope, cursor or requested data cannot be verified, collection fails and does not commit an observation with missing pages. A change of token or access level for the same account is not independently identifiable. GitHub may change while pages are fetched, so even a fully paginated collection is an observation over time rather than a server-wide atomic view. GitHub redirects retain the behavior documented for the transport.

Only repositories selected in the workspace include patterns and not excluded by its patterns may be collected or queried. This command handles issues, not other datasets. Issue, label, assignee, milestone and available type identities and relationships are retained; missing type is reported as `unknown`, not inferred from labels. When the type field is specifically denied, collection verifies the partial response's identity and retries without that field; the dataset capability is `permission_denied`, and individual types remain `unknown`. A server that does not support the field produces an explicit `SOURCE_ISSUE_TYPE_UNSUPPORTED` error; collecting its issues is not yet available. Milestone counters are source values, not calculated metrics. Errors, unsupported access and incomplete responses do not become empty successful collections.

Issue bodies are not stored by default. A workspace owner can opt in by setting:

```yaml
collection:
  include_issue_bodies: true
```

An explicit `false` in a higher configuration layer cannot be weakened by a lower layer. Even when stored, bodies and comments are omitted from this query's output. No automatic installation or public export is performed.

Optionally map exact label names to fallback issue types:

```yaml
mapping:
  issue_type_fallback:
    bug: defect
```

The raw type remains unchanged; `mapped_issue_type` contains the configured fallback only when the raw type is unavailable. Conflicting matching mappings fail collection. Editing a mapping changes future observations, not previously retained input.

The JSON envelope has a versioned schema in `internal/issues/dataset.schema.json`. Queries default to the most recently observed content and can select a retained content snapshot with `--snapshot`; `--limit` accepts 1–500 and `has_more` indicates additional local rows. This initial query does not yet provide a way to continue beyond that limit. `observed_at` records the first observation of that immutable content snapshot, including when identical content is observed again. A repeated collection reuses identical snapshot content while recording a separate observation; changed label names and other relations do not modify older snapshots. All issue query results are marked `partial`: full and incremental pagination are non-atomic and cannot prove an exact point-in-time view. This remains true when snapshot content is reused. A future report service must not treat this quality as complete without an explicit policy. Querying requires no GitHub request and works after restarting the program.

Workspaces created before the current database schema version require `reportgen workspace upgrade --workspace ./example`. Upgrade backs up the existing database and runs migrations transactionally; see [workspace recovery](workspaces.md).
