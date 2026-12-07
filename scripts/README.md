# Repository security checks

`security_scan.py` runs offline secret-pattern checks with an explicitly supplied Betterleaks binary. It does not install software, contact validation APIs, publish findings or implement the agent's mandatory outbound gate. Follow the [security protocol](../.agents/protocols/security.md) before sharing any content.

The CI workflow pins Betterleaks v1.10.1 by release archive SHA-256 and checkout by commit SHA, uses a read-only token without persisting credentials, and runs on ordinary `pull_request` events and pushes to `main`. No privileged `pull_request_target` job or raw scan artifact is used. Download/integrity errors, scanner errors, timeouts and findings fail the job. Scanner output is discarded; only fixed check names and results are printed.

After obtaining and verifying the pinned binary through an authorized channel, run from the repository root:

```sh
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts -p 'test_security_scan.py'
python3 scripts/security_scan.py --scanner <verified-binary> --self-test
python3 scripts/security_scan.py --scanner <verified-binary> --repo .
```

Exit zero means the requested check passed; nonzero blocks that check. The self-test accepts safe repository-relative evidence and rejects a synthetic credential, inline suppression and an unavailable scanner. Git scanning covers reachable local refs, including removed historical content. It does not fetch missing refs or scan uncommitted changes. Callers' scanner configuration overrides and repository ignore lists are not inherited. Live credential validation stays disabled.

This is a second layer after content reaches GitHub. Default pattern detection does not establish that all paths, personal data, commit identities/messages, binary metadata, unsupported artifacts or confidential context were cleared. It covers neither Issue/PR text nor alternate API/MCP/shell publication channels. It cannot revoke ambient credentials or prevent bypass outside this job. Independent review protects changes to this workflow and scanner; register the observed `Secret scan` status as required only after verifying a real run. Local checks do not prove GitHub Actions passed.

Tool choice: upstream [Gitleaks](https://github.com/gitleaks/gitleaks) states that it is feature complete with security fixes only and points to [Betterleaks](https://github.com/betterleaks/betterleaks). The pinned [Betterleaks release](https://github.com/betterleaks/betterleaks/releases/tag/v1.10.1) provides native binaries, explicit offline operation, redaction and default embedded detection rules. This bounded choice supplies a maintained pattern-scanning layer; it does not select or claim a complete disclosure-control runtime. Review upstream changes and revalidate synthetic detection, privacy and integrity before updating the pin.
