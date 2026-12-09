# Project schema collection (in progress)

Configure the GitHub Project in `source.projects`, then select its owner, owner type and number explicitly:

```sh
reportgen collect --workspace ./example --resource projects --project-owner example --project-owner-type user --project-number 7 --format json
```

Project numbers must be between 1 and 2,147,483,647, the range accepted by GitHub GraphQL's `Int` input. Configuration and direct collection reject larger numbers before contacting GitHub.

The GitHub connection needs permission to read the selected Project. Collection verifies the configured scope and source principal, and stores immutable schema observations locally. Single-select options and iteration configurations include their source identities; iteration end dates are exclusive. On github.com, multi-select option identities, names, colors and descriptions are collected as well. Other hosts keep the prior query until their multi-select capability is verified; a multi-select field without its options remains partial. The receipt reports `status: partial` and the command exits with code 7 when a field type is unsupported. On github.com, unsupported fields that implement the common field interface retain their ID, name, data type and timestamps; their type-specific definitions are not yet retained. Other hosts can report unsupported types without those common fields. Offline Project queries are not yet available. Collection errors, including missing permissions or partial GraphQL errors, do not produce a successful schema snapshot.

The receipt and newly retained snapshots report `observation_consistency: non_atomic`. GitHub can change the Project while the source pages are being read, so this does not establish a point-in-time schema or prove that no field was missed. `status: complete` describes recognized field types and completed pagination only. Older retained snapshots without this field have unknown consistency. Older readers may discard the added observation metadata and should not be used to rewrite it.

If GitHub adds an unrecognized data type to the known `ProjectV2Field` type, the collector retains its common metadata and reports partial coverage. It does not assume how to interpret the field. Older normalizers that predate this behavior reject such a snapshot.

For new collections, the effective per-Project field selectors and their resolution are stored locally with the individual schema observation. Different selector configurations can refer to the same immutable source schema snapshot without changing earlier observations. A difference in effective field selectors detected when the store is opened aborts the collection; this is a point-in-time comparison, not a lock on the configuration file through commit. Older observations have unknown mapping provenance. The internal resolver distinguishes an ID observed on an unsupported field from an ID absent from an incomplete snapshot; an unsupported match is not a usable field definition. Status-category mappings and other configuration are not captured by this field-selector record. Mapping queries and policy-filtered disclosure are not yet available.

Snapshot compatibility is one-way: the newer collector can normalize previously retained partial multi-select snapshots, but older versions do not recognize a complete multi-select field produced by this collector. An older version fails explicitly when normalizing such a snapshot; downgrading does not make the new snapshot readable by that version.

Select fields store their options in ID order and separately record option IDs in the order observed in the GraphQL response, with source `graphql_response`. That observation is not a guarantee of GitHub UI order. Older snapshots have no order observation; their option order remains unknown. A change only to observed order changes the snapshot content digest. Older readers may ignore the added order metadata and must not be used to preserve it on a new collection.

This feature is still being integrated with the workspace disclosure policy. It must not be exposed through an external or MCP adapter until that integration and policy-filtered queries are complete.
