# Diagnosing prerequisites

Run `reportgen doctor --workspace ./project --feature all --format json` to inspect the current workspace and feature prerequisites. `--feature` accepts `all`, `collect`, `query`, `mcp`, or `pdf`. The text and JSON formats report the selected feature and the same independent check IDs, statuses, severities, messages and suggestions. An exit status of 1 means a required check is unavailable or failed; warnings alone do not make a feature unavailable.

Workspace inspection validates configuration, database identity and schema without initializing storage, recovering journals or changing files. If a journal is present, doctor reports that normal workspace opening may be needed to recover it. A busy database, invalid configuration and unsupported workspace platform are reported separately.

Issue and repository collection and query services currently require Linux; on other platforms their individual service checks report unavailable rather than ready.

The collect diagnostic checks the installed `gh` version. Active authentication remains unknown because the available CLI probes cannot guarantee both a fixed initial host and unchanged credentials. This diagnostic does not collect repository data or verify repository and Project permissions; their access remains unknown. Local issue and repository queries and collection services are available. Query readiness does not require GitHub. Doctor warns when no repository inclusion pattern is configured; it does not guarantee that exclusions allow a specific repository or that a requested snapshot exists. MCP is not implemented. The PDF backend has not been selected or configured and is reported as an optional warning for `all` and an error for `pdf`. Doctor never installs dependencies.
