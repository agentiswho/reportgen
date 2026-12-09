# Configuration

ReportGen reads version 1 YAML configuration. `reportgen config schema` prints the actual JSON Schema; `config validate` checks the effective configuration and `config show` prints a redacted view. Because free-text values and numbers can contain credentials in arbitrary formats, `show` replaces them with `[REDACTED]`; schema-constrained enum values, the schema version and booleans remain visible. Use `--format json` for compact JSON; text mode prints the same information as indented JSON. Validation errors produce a nonzero exit code and structured diagnostics without repeating input values.

```yaml
schema_version: 1
workspace:
  id: example
  name: Example workspace
  timezone: UTC
source:
  provider: github
  host: github.com
  owner: {type: organization, login: example}
  repositories:
    include: ["app-*"]
    exclude: ["private-*"]
  projects:
    - {owner: example, owner_type: organization, number: 7}
project_contexts:
  - id: main
    name: Main project
    project_numbers: [7]
    default_brand: default
mapping:
  default_project_fields:
    status: {id: example-field-id, name: Status}
  project_overrides:
    - owner: example
      number: 7
      fields:
        status: {name: Project status}
  statuses:
    backlog: [Todo]
    active: [In Progress]
    completed: [Done]
```

Select files with `config validate --global <file> --file <file>`; the same options work with `show`. Without explicit options the global file is `reportgen/reportgen.yaml` under the operating system's user configuration directory, and the workspace file is `reportgen.yaml` in the current directory. These default files are optional. An explicit path, or a path supplied in `REPORTGEN_CONFIG`, must exist and name a regular file; symbolic links are rejected. Each file must specify `schema_version: 1`.

Precedence from lowest to highest is built-in defaults, global file, workspace file, approved environment settings and explicit CLI overrides. Objects merge recursively; arrays and scalar values replace the lower layer. Partial objects may be completed by higher layers. The environment settings are `REPORTGEN_WORKSPACE_NAME`, `REPORTGEN_SOURCE_HOST`, `REPORTGEN_ALLOW_EXTERNAL_PATHS`, `REPORTGEN_ALLOW_REMOTE_ASSETS` and `REPORTGEN_INCLUDE_PRIVATE_COMMENTS`; the last three accept boolean values. Corresponding CLI overrides are `--workspace-name`, `--source-host`, `--allow-external-paths`, `--allow-remote-assets` and `--include-private-comments`.

The built-in defaults use GitHub at `github.com`, UTC, minute-based effort with hour display, a five-second SQLite busy timeout, a `default` brand profile, and disable remote assets, external paths, private comments and comment collection. Set `storage.busy_timeout` to a whole number of milliseconds from zero to one minute, expressed as a Go duration such as `250ms` or `5s`. When a global or workspace file explicitly sets a security allowance to false, a higher-precedence layer cannot change it to true. A Project-specific field selector overrides the default selector; within a selector, an ID takes precedence over a name. Context IDs, declared Project references, brand profiles, mappings, supported effort units and contradictory status/repository mappings are validated.

The current comment transport fails closed for all comment-body requests until public-only access can be enforced at the request boundary. The retained private-comment setting does not authorize fetching private comments. Public comment collection is not yet available through this draft transport.

The schema lists the fields supported now. Other fields from the broader product specification are not yet accepted. Declaring settings does not implement collection, reporting, branding assets or access controls in those future features. Repository patterns are filters; their matches cannot be verified until source discovery is implemented.

Configuration files are limited to 1 MiB and bounded nesting and node counts. Duplicate keys, anchors, aliases, custom tags and multiple YAML documents are rejected. Credentials must never be stored in configuration; recognized credential keys, credential-bearing URLs and common credential formats are rejected without echoing their values. Use the existing GitHub CLI authentication for future collection operations.
