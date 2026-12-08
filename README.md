# ReportGen

ReportGen is an early-stage, local-first CLI for GitHub project intelligence and reusable reports. The current implementation provides help, version metadata, Bash completion, versioned configuration validation, local workspaces, permitted repository discovery, and collection and local queries for one configured repository's issues on supported Linux systems. Pull-request and review collection is available as an explicitly partial local slice. Metrics and reports are not yet implemented.

## Build and run

Go 1.27.4 or newer is required. Dependencies are pinned in `go.mod` and `go.sum`. From a checkout:

```sh
go build -o bin/reportgen ./cmd/reportgen
./bin/reportgen --help
./bin/reportgen version --format json
./bin/reportgen completion --help
./bin/reportgen config schema --format json
./bin/reportgen init --workspace ./example --owner example --owner-type organization --repo app
./bin/reportgen workspace show --workspace ./example --format json
./bin/reportgen collect --workspace ./example --resource repositories --dry-run --format json
./bin/reportgen collect --workspace ./example --resource repositories --format json
./bin/reportgen query repositories --workspace ./example --format json
./bin/reportgen collect --workspace ./example --repo app --format json
./bin/reportgen query issues --workspace ./example --repo app --limit 50 --format json
```

Version metadata uses Go's embedded build information when available; missing commit or schema versions are explicitly reported as unavailable. Release builds can set `github.com/agentiswho/reportgen/internal/version.Release` using `-ldflags -X`. JSON results go to stdout; structured error logs go to stderr. Invalid commands and arguments return exit code 2, output failures return 1, and cancellation returns 130. Shell completion currently supports Bash.

## Development checks

```sh
test -z "$(gofmt -l cmd internal)"
go test ./...
go vet ./...
go build -o bin/reportgen ./cmd/reportgen
```

The CLI and future MCP adapter are intended to call shared application services; product logic should not be duplicated in either adapter. See [.agents/docs/README.md](.agents/docs/README.md) for product and architecture requirements. Collection requires an existing GitHub CLI login and a configured workspace; local queries do not need GitHub or PDF software.

See [configuration](docs/configuration.md) for supported fields, precedence, security restrictions and examples.
See [workspaces](docs/workspaces.md) for local storage, recovery and platform limits.
See [repository discovery](docs/repositories.md) for selection and dry-run behavior.
See [partial pull-request collection](docs/pull-requests.md) for its outstanding scope and delivery gates.
See [issue collection](docs/issues.md) for authentication, completeness, snapshots and privacy defaults.
See [component discovery](docs/component-discovery.md) for report component contracts and current renderer limitations.
