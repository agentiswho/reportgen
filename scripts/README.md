# Repository security checks

`security_scan.py` runs offline secret-pattern checks with an explicitly supplied Betterleaks binary. It does not install software, contact validation APIs, publish findings or implement the agent's mandatory outbound gate. Follow the [security protocol](../.agents/protocols/security.md) before sharing any content.

The CI workflow pins Betterleaks v1.10.1 by release archive SHA-256 and checkout by commit SHA, uses a read-only token without persisting credentials, and runs on ordinary `pull_request` events and pushes to `main`. No privileged `pull_request_target` job or raw scan artifact is used. Download/integrity errors, scanner errors, timeouts and findings fail the job. Scanner output is discarded; only fixed check names and results are printed.

After obtaining and verifying the pinned binary through an authorized channel, run from the repository root:

```sh
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts -p 'test_*scan.py'
python3 scripts/security_scan.py --scanner <verified-binary> --self-test
python3 scripts/security_scan.py --scanner <verified-binary> --repo .
```

Exit zero means the requested check passed; nonzero blocks that check. The self-test accepts safe repository-relative evidence and rejects a synthetic credential, inline suppression and an unavailable scanner. Git scanning covers reachable local refs, including removed historical content. It does not fetch missing refs or scan uncommitted changes. Callers' scanner configuration overrides and repository ignore lists are not inherited. Live credential validation stays disabled.

This is a second layer after content reaches GitHub. Default pattern detection does not establish that all paths, personal data, commit identities/messages, binary metadata, unsupported artifacts or confidential context were cleared. It covers neither Issue/PR text nor alternate API/MCP/shell publication channels. It cannot revoke ambient credentials or prevent bypass outside this job. Independent review protects changes to this workflow and scanner; register the observed `Secret scan` status as required only after verifying a real run. Local checks do not prove GitHub Actions passed.

Tool choice: upstream [Gitleaks](https://github.com/gitleaks/gitleaks) states that it is feature complete with security fixes only and points to [Betterleaks](https://github.com/betterleaks/betterleaks). The pinned [Betterleaks release](https://github.com/betterleaks/betterleaks/releases/tag/v1.10.1) provides native binaries, explicit offline operation, redaction and default embedded detection rules. This bounded choice supplies a maintained pattern-scanning layer; it does not select or claim a complete disclosure-control runtime. Review upstream changes and revalidate synthetic detection, privacy and integrity before updating the pin.

## Privacy-pattern checks

`privacy_scan.py` complements secret detection with personal home/mount paths, non-approved email domains, credential-bearing URLs, restricted runtime/key filenames, and inspectability checks. It examines HTML/URL/common Unicode and JSON escape forms without printing matches. Approved synthetic example domains, `.invalid` domains, GitHub users' noreply metadata and the exact public service identity noreply@github.com are permitted; other addresses at `github.com` are not exempt. Placeholder home paths containing `<local-user>` stay usable in operating documentation.

```sh
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts -p 'test_*scan.py'
PYTHONDONTWRITEBYTECODE=1 python3 scripts/privacy_scan.py --payload-file <exact-text-payload>
PYTHONDONTWRITEBYTECODE=1 python3 scripts/privacy_scan.py --repo . --staged
PYTHONDONTWRITEBYTECODE=1 python3 scripts/privacy_scan.py --repo . --base <verified-base-commit-sha>
```

The outgoing-range check inspects full trees, filenames, commit messages and author/committer identities of every commit after a verified SHA-1 or SHA-256 ancestor base, including content removed before the current head. CI takes its base SHA from the GitHub event. Git transports and partial-clone lazy fetch are disabled; a missing object blocks inspection without fetching. Replacement objects, grafts and commit-graph optimization are disabled for the history walk. Signature display/verification and filesystem-monitor helpers are disabled so these reads cannot invoke repository-configured helpers. The staged mode checks the full index; it cannot establish future commit metadata. Zero means no selected rule matched; nonzero means blocked. Errors, invalid bases, binary/non-UTF-8 content, unsupported archive/document/image/database/font formats, LFS pointers, symlinks/submodules, oversized input and unresolved index entries block inspection. A narrowly defined SVG subset is described below; all other SVG remains blocked. Payload reads reject non-regular files without waiting on FIFOs. Output contains fixed rule identifiers only. No raw scanner reports are uploaded.

These are bounded pattern checks, not authorization or data-classification enforcement. They do not prove that private source, confidential context, every encoding, archive/image/PDF metadata or alternate publication tools are safe. Unsupported formats need separate trusted inspection and explicit review rather than blanket exclusions. The caller must supply the authorized payload and verified outgoing base; arbitrary caller control is not a trusted approval binding. Existing public commit identity history remains an owner decision and is not rewritten by these checks.


### Restricted static SVG inspection

A `.svg` file can be structurally inspected only if it is UTF-8, at most
64 KiB, and uses the SVG namespace with no declarations, comments, entities,
other namespaces, external references, CSS, scripts, metadata or embedded
assets. At most 128 elements and 12 levels are accepted. The root must provide
`width`, `height` and `viewBox`; supported children are bare groups, rectangles,
circles, paths and at most one plain text element. Attribute sets are exact;
numbers, path commands and colors use a limited grammar. Paths accept only
`M`, `L`, `H`, `V` and `Z` commands. Text is printable, at most 80 characters
and cannot contain percent or backslash escapes. Shape bounds, path vertices
and text origins must lie within the declared viewBox. Any unsupported or ambiguous
construct is blocked. A name alone is never sufficient for inspection, and
SVG-like content under a different extension is blocked. The same rules apply
to payloads, staged files and every outgoing commit tree, including aliases
sharing one Git blob.

This limited parser and pattern scanner **do not** determine whether an image
is public or reveal every meaning or encoding in its geometry. A passing scan
does not authorize publication: independently classify and visually inspect
the actual image and all transitive content, run the required pinned secret
scanner on exact bytes, and bind approval to the payload, destination and
operation. If visual or content inspection is uncertain, block and use the
security protocol's exact-payload human-review fallback. No runtime-wide
enforcement is supplied by these scripts.
