# Pull requests and reviews (partial)

The initial pull-request collector is not yet a complete implementation of Issue #8. It collects PR state, draft and merge facts, labels, assignees, individual review records and current review requests for one permitted repository. Every source page carries and verifies the viewer and repository identity. PR, review and issue identities use distinct kinds. Review bodies, comments, commits, files and diffs are not fetched.

```sh
reportgen collect --workspace ./example --resource pull_requests --repo app --format json
reportgen query pull-requests --workspace ./example --repo app --format json
```

A successful partial collection exits with code 7 and reports `status: partial`. Querying an existing local snapshot works without GitHub. Review-request timeline events and their timestamps are retained when collected. The time of a current request remains `not_collected`: the API does not link the current request ID to a timeline event, and concurrent changes can make a reviewer-only match incorrect. Older snapshots explicitly mark timeline history as `not_collected`. Aggregate review-decision time is marked `not_collected`; individual review creation and submission times are retained when present. Closing Issue links are explicitly `not_collected`: GitHub's direct relation may expose references outside the configured repository scope. This requirement remains open in Issue #8. Service-level disclosure policy and the reusable query-kernel registration remain gated by #18.

Snapshots preserve earlier review states and use the version 2 partial dataset schema in `internal/pullrequests/dataset.schema.json`; the earlier output contract remains available in `internal/pullrequests/dataset.v1.schema.json`. Version 2 adds dismissal events and their history status, including `not_collected` for older snapshots. A dismissal is evidence about an individual review, not the timestamp of the overall review decision. The query now emits version 2; clients validating the earlier closed version 1 schema must upgrade. Results are limited to 500 records; continuation is planned in #18. Existing workspaces require `reportgen workspace upgrade --workspace ./example` to reach database schema version 5 before using this draft implementation.

Each stored PR core is bounded to 1 MiB. New snapshots exceeding that limit are rejected with `SOURCE_LIMIT` and the transaction leaves prior snapshots intact; dismissal events count toward this bound. The existing reader already rejected oversized PR cores with `DATABASE_ERROR`, so a previously stored oversized core remains unreadable and is not repaired automatically. Normal earlier collectors bounded the scalar core fields and stored review relations separately.
