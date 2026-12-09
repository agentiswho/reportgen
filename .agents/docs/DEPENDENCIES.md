# Technology and dependency decisions

Source: [master specification](MASTER-IMPLEMENTATION-PROMPT.md), §§7, 35, 38–40, 46. This is a target-stack/reference index, not an installed manifest or a claim that versions were checked in this documentation revision. Inspect actual manifests/CI and verify official documentation before introducing a dependency.

## Target stack and choice boundaries

| Area | Source choice/candidate | What to verify at first use |
| --- | --- | --- |
| Core/toolchain | Go and standard library: `os/exec`, `encoding/json`, `log/slog`, `html/template`, `embed`, `testing` | Minimum Go/toolchain, module target and supported OS/architecture; [Go docs](https://go.dev/doc/) |
| CLI | Cobra | Compatible stable version and CLI conventions; [official repository](https://github.com/spf13/cobra) |
| Durable storage | SQLite with a pure Go driver, such as `modernc.org/sqlite` | Driver/Go/platform/transitive compatibility, migrations and SQL behavior; [package reference](https://pkg.go.dev/modernc.org/sqlite) |
| Config/templates | YAML parser plus JSON Schema and Go semantic validation | Chosen schema draft/parser/validator, safe limits/alias handling, deterministic types and actual validation schemas |
| MCP | Official `github.com/modelcontextprotocol/go-sdk` | Compatible SDK, Go and supported protocol features; [official SDK compatibility](https://github.com/modelcontextprotocol/go-sdk#version-compatibility) |
| Narrative | Goldmark or a compatible Markdown parser | Restricted features, sanitization and binding contract; [official repository](https://github.com/yuin/goldmark) |
| GitHub transport | Installed GitHub CLI, requests through `gh api` | Current flags/headers/auth behavior, host API/schema/capabilities and read-only least-privilege queries; [CLI reference](https://cli.github.com/manual/gh_api) |
| Charts/HTML/assets | Go-generated SVG, trusted `html/template`, embedded/local assets | Safe SVG/HTML generation, font licensing and offline asset availability |
| PDF | Chromium/Chrome, selected by the owner as the sole MVP backend | Installed local browser or user-selected GitHub Actions environment, pinned compatible versions, fonts, sandboxing, offline rendering and reproduction controls |
| CI/distribution | GitHub Actions; GoReleaser or equivalent release workflow | Reproducible pins, checks, target-platform evidence, permissions and authorized release trigger |

The source does not select exact package versions or a YAML/JSON Schema library. The owner selected Chromium/Chrome for PDF; the implementation and version remain to be verified. Protocol compatibility is separate from the SDK's Go/runtime compatibility. Official links are references to consult for the affected implementation; no current-version recommendation is implied here.

## Add dependencies with the feature

Choose the Go baseline while setting up the module/CI, then add/pin only the libraries required by the current task. Check official release/module documentation and transitive/platform compatibility; record the reason and actual build/test evidence. A routine compatible version choice belongs in the task. Escalate a consequential architecture/compatibility departure with evidence instead of silently changing the source target.

Keep `go.mod`/`go.sum`, build configuration and supported-tool documentation consistent once they exist. A complete choice of all future rendering/MCP libraries is not a prerequisite for the first CLI/workspace slice. Do not install every candidate package during documentation/planning.

## User runtime prerequisites

- `gh` and valid authorized authentication are needed for collection. ReportGen provides diagnostics/guidance; it does not install `gh`, extract tokens or automatically expand auth scopes.
- Existing local queries, exports and template/report data remain independent of live GitHub. PDF needs its selected local backend and fonts/assets; their absence does not disable the data-only product.
- Renderers/assets are installed/imported within user authority; no silent software download or default remote font/image/CSS dependency. No AI SDK/account, central service, Docker or Kubernetes is required for core operation.

Source §46 contains additional official GitHub REST/GraphQL/pagination, SQLite, Typst and JSON Schema references. [TESTING.md](TESTING.md) defines evidence for target platforms, performance and release; [OPEN-QUESTIONS.md](OPEN-QUESTIONS.md) identifies only the decisions that affect a particular next step.
