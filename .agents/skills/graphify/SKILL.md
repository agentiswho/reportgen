---
name: graphify
description: Use a verified Graphify installation to explore repository relationships when useful.
---
# Graphify local usage guide

Applicable to senior engineers and reviewers for cross-module discovery and impact analysis. Upstream: https://github.com/Graphify-Labs/graphify. Bootstrap discovery found `graphify` on PATH and `graphify --version` returned `0.9.100`; graph generation, integration and project compatibility were not verified. Other sessions may differ.

Before use, discover the executable and inspect its version and current upstream documentation or local help; installation is optional and requires appropriate authorization. Input: a scoped repository/worktree and question; output: derived graph or navigational results. Associate graph artifacts with repository state, refresh when stale, and verify conclusions against source. Do not send sensitive content to external services without authorization; review tool settings and output destinations. If unavailable or inappropriate, use normal file listing, `rg`, source reads and Git history. Do not invent flags or MCP endpoints or require MCP.
