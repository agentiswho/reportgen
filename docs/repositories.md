# Repository discovery

A workspace must explicitly include repository names or patterns; an empty include list permits none. This example selects names beginning with `app`:

```sh
reportgen init --workspace ./example --owner example --owner-type organization --repo 'app*'
reportgen collect --workspace ./example --resource repositories --dry-run --format json
reportgen collect --workspace ./example --resource repositories --format json
reportgen query repositories --workspace ./example --format json
```

Discovery checks the authenticated viewer and selected owner in every GraphQL response. It obtains only names and source identifiers for scope selection, then requests metadata individually for permitted names. With unrestricted `*` selection and no exclusions it also checks all public REST list pages against the authenticated listing. This public-only cross-check prevents a change of credentials from exposing private repository metadata through an unbound REST page. For a filtered scope, the owner-wide REST endpoint is not called because it would return full metadata for excluded repositories. Account type, owner ID and pagination evidence must remain consistent; a denied, mismatched or incomplete response fails the operation rather than recording an empty or complete result.

Dry-run validates the workspace and performs the same read-only GitHub discovery without modifying its database, binding an account or recovering a journal. If a rollback journal is present it reports that recovery is required; opening the workspace normally can perform SQLite recovery. The GitHub CLI may refresh its own authentication as described in [the transport documentation](github-transport.md).

A successful collection records a complete observation with source, owner and observation time. Stable repository IDs survive renames; previously retained repository runs and issue snapshots keep their historical names. A repository absent from a later complete observation is marked absent from the current view, not declared deleted; ReportGen does not follow transfers outside the configured owner scope. Use `--run` to query an earlier retained run. Results are limited to 500 records, and `has_more` indicates additional records; continuation is planned in #18. The JSON dataset schema is in `internal/repositories/dataset.schema.json`.

Repository discovery requires the current database schema. Upgrade an older workspace with `reportgen workspace upgrade --workspace ./example` before collecting or querying; upgrade creates a backup and applies migrations transactionally.
