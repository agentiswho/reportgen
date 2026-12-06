---
name: testgen
description: Use verified TestGen for optional Go test scaffolding and handoff to a test engineer.
---
# TestGen local usage guide

Activate for a behavioral Go test contract when a verified compatible binary is available. Applicable: senior and test engineers. Upstream: https://github.com/mirzawho/testgen (redirects to https://github.com/agentiswho/testgen). Upstream README describes Go support and deliberately failing scaffolds, not assertions or application code. At bootstrap no `testgen` was found on PATH; version and runtime are unverified.

Discover with `command -v testgen`, check its actual version/help and inspect current upstream documentation before use. If installation is authorized, follow the upstream release instructions and verify checksums; do not run untrusted install scripts or install globally without authorization. Input: approved test name, behavioral contract, package and target path. Output: native failing scaffold handed to test engineer for meaningful assertions and RED verification. Follow actual binary documentation for syntax; validate generated files and run tests. Scaffold alone is not coverage or correctness evidence. If unavailable, incompatible or verification fails, use native Go testing and report the limitation. Treat downloaded artifacts and generated input as untrusted; do not expose secrets.
