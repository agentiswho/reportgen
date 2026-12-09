# Issue timeline collection (in progress)

Collect events for one Issue already retained in an allowed repository:

```sh
reportgen collect --workspace ./example --resource events --repo app --issue 10 --format json
reportgen collect --workspace ./example --resource events --repo app --issue 10 --since 2026-01-01T00:00:00Z --format json
```

The command verifies the retained Issue before contacting GitHub, then binds collection and storage to the verified source principal and checks the Issue again. It requests selected close, reopen, assignment, label and milestone events. It does not fetch comments, bodies, actors or cross-repository references. The stored occurrence timestamp is the exact timestamp returned by GitHub; the run observation time records collection completion, not the time of each individual source request. Milestone events contain a title rather than a stable milestone ID when that is all the source exposes.

The receipt reports `coverage: selected_types_only` and exits with code 7 (`SOURCE_PARTIAL`): other timeline types and full historical coverage have not been established. `--since` limits the source request and does not by itself establish complete prior history or a synchronization checkpoint. Repeated observations retain historical event versions. The current service does not yet expose an events query or derive observed-only changes.

If cancellation or a deadline occurs while validating the collected events, the operation returns no normalized result and does not begin persistence. Individual JSON encoding, decoding and sorting operations cannot be interrupted mid-operation; cancellation is checked around them.

This draft must be integrated with disclosure policy and the bounded query service before delivery or use by MCP or external adapters. Its storage function accepts caller-supplied evidence and is restricted to the trusted collection path; it does not independently authenticate a caller.
