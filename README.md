# ReportGen

ReportGen is an early-stage, local-first CLI for GitHub project intelligence and reusable reports. The current implementation provides help, version metadata, Bash completion, versioned configuration validation and local workspace initialization on supported Linux systems. Collection, metrics and reports are not yet implemented.

## Build and run

Go 1.27.4 or newer is required. Dependencies are pinned in `go.mod` and `go.sum`. From a checkout:

```sh
go build -o bin/reportgen ./cmd/reportgen
./bin/reportgen --help
./bin/reportgen version --format json
./bin/reportgen completion --help
./bin/reportgen config schema --format json
./bin/reportgen init --workspace ./example --owner example --owner-type organization
./bin/reportgen workspace show --workspace ./example --format json
```

Version metadata uses Go's embedded build information when available; missing commit or schema versions are explicitly reported as unavailable. Release builds can set `github.com/agentiswho/reportgen/internal/version.Release` using `-ldflags -X`. JSON results go to stdout; structured error logs go to stderr. Invalid commands and arguments return exit code 2, output failures return 1, and cancellation returns 130. Shell completion currently supports Bash.

## Development checks

```sh
test -z "$(gofmt -l cmd internal)"
go test ./...
go vet ./...
go build -o bin/reportgen ./cmd/reportgen
```

The CLI and future MCP adapter are intended to call shared application services; product logic should not be duplicated in either adapter. See [.agents/docs/README.md](.agents/docs/README.md) for product and architecture requirements. The commands above do not need a GitHub login, a workspace or PDF software.

See [configuration](docs/configuration.md) for supported fields, precedence, security restrictions and examples.
See [workspaces](docs/workspaces.md) for local storage, recovery and platform limits.
See [feature diagnostics](docs/doctor.md) for independent prerequisite checks.
