# Project schema collection (in progress)

Configure the GitHub Project in `source.projects`, then select its owner, owner type and number explicitly:

```sh
reportgen collect --workspace ./example --resource projects --project-owner example --project-owner-type user --project-number 7 --format json
```

The GitHub connection needs permission to read the selected Project. Collection verifies the configured scope and source principal, and stores immutable schema observations locally. Single-select options and iteration configurations include their source identities; iteration end dates are exclusive. The receipt reports `status: partial` and the command exits with code 7 when a field type is unsupported. Unsupported raw field definitions are not yet retained, and offline Project queries are not yet available. Collection errors, including missing permissions or partial GraphQL errors, do not produce a successful schema snapshot.

This feature is still being integrated with the workspace disclosure policy. It must not be exposed through an external or MCP adapter until that integration and policy-filtered queries are complete.
