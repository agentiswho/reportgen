# Pull requests and reviews (partial)

The initial pull-request collector is not yet a complete implementation of Issue #8. It collects PR state, draft and merge facts, labels, assignees, individual review records and current review requests for one permitted repository. Every source page carries and verifies the viewer and repository identity. PR, review and issue identities use distinct kinds. Review bodies, comments, commits, files and diffs are not fetched.

```sh
reportgen collect --workspace ./example --resource pull_requests --repo app --format json
reportgen query pull-requests --workspace ./example --repo app --format json
```

A successful partial collection exits with code 7 and reports `status: partial`. Querying an existing local snapshot works without GitHub. Review-request timeline events and their timestamps are retained when collected. The time of a current request remains `not_collected`: the API does not link the current request ID to a timeline event, and concurrent changes can make a reviewer-only match incorrect. Older snapshots explicitly mark timeline history as `not_collected`. Aggregate review-decision time is marked `not_collected`; individual review creation and submission times are retained when present. Closing Issue links are explicitly `not_collected`: GitHub's direct relation may expose references outside the configured repository scope. This requirement remains open in Issue #8. Service-level disclosure policy and the reusable query-kernel registration remain gated by #18.

Snapshots preserve earlier review states and use a versioned partial dataset schema in `internal/pullrequests/dataset.schema.json`. Results are limited to 500 records; continuation is planned in #18. Existing workspaces require `reportgen workspace upgrade --workspace ./example` to reach database schema version 5 before using this draft implementation.
