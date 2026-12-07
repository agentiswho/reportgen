# Restricted local agent defaults

New Codex sessions that load this trusted project's configuration select `reportgen-local`: common runtime files are readable, workspace and temporary files are writable, shell networking is disabled, hosted search is disabled, and apps are disabled by default. Local environment files and private agent runtime directories are denied. Git metadata and operating-policy/configuration paths are read-only to the sandboxed workload.

This profile supplies local isolation defaults, not a content-aware publisher. Changes to protected policy/configuration, Git mutation and publication require a separately authorized operation with the [security protocol](../.agents/protocols/security.md). Core offline work remains in the workspace; verified tools or dependencies outside the minimal runtime may need narrowly scoped, owner-approved access.

Project configuration is loaded only for trusted projects and can be superseded by higher-precedence settings. It does not retrofit an already running session launched with broader permissions. It does not disable arbitrary direct MCP servers configured elsewhere, browser automation, delegated hosts or tools outside the shell sandbox. App defaults can also be overridden per app. Do not claim a universal outbound gate from this file.

Environment-file denies include nested directories. Glob handling can use startup snapshots and platform-specific scan-depth limits; test the actual worker and newly created files before relying on those denies. Temporary roots are shared operating-system locations, not isolation from other processes running as the same user. Confidential jobs need a dedicated worker and host-controlled private temporary storage, with credentials kept outside its readable roots.

Before enabling autonomous publication, an administrator must enforce the selected profile and approval limits outside the agent-writable workspace, audit direct MCP/browser capabilities, keep write credentials in a trusted scoped publisher, and verify exact-payload classification/scanning and denial of alternate paths. Keep owner-only runtime audit data out of shared configuration. This change does not install managed requirements, move credentials or change global settings.

Use the installed CLI's `codex sandbox --help` to test an explicit `reportgen-local` profile with synthetic files and a local test endpoint. Verify workspace writes succeed while private runtime reads, out-of-workspace reads, policy writes and network connections fail. Report unsupported environments or unexecuted tests rather than weakening the profile.

The syntax and limits follow OpenAI's [permission profiles](https://learn.chatgpt.com/docs/permissions) and [configuration reference](https://learn.chatgpt.com/docs/config-file/config-reference). The tested local CLI version is recorded in executed verification evidence, not assumed for every client.
