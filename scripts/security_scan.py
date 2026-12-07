#!/usr/bin/env python3
"""Offline secret-pattern checks; not the agent's mandatory outbound gate."""

import argparse
import os
from pathlib import Path
import subprocess
import tempfile


def scan(scanner, mode, target=None, payload=None):
    # Do not inherit credentials, scanner overrides, or repository ignore files.
    try:
        with tempfile.TemporaryDirectory(prefix="reportgen-scan-") as scratch:
            command = [
                str(scanner), mode, "--no-banner", "--no-color", "--redact=100",
                "--log-level=error", "--validation=false", "--ignore-gitleaks-allow",
                "--gitleaks-ignore-path", scratch, "--timeout=120",
            ]
            if mode == "git":
                command.append("--log-opts=--all")
            if target is not None:
                command.append(str(target))
            result = subprocess.run(
                command, input=payload, stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL, timeout=130,
                cwd=scratch, env={"PATH": os.defpath}, check=False,
            )
        return result.returncode
    except (OSError, RuntimeError, subprocess.TimeoutExpired):
        return 2


def self_test(scanner):
    safe = b"Verification: PASS; internal/metrics/service.go:42\n"
    # Synthetic format canary assembled here; never validated against an API.
    canary = ("token = " + "ghp_" + "Ab3dE6fG9hJ2kL5mN8pQ1rS4tV7wX0yZ3aB6").encode()
    cases = [
        ("safe evidence", scan(scanner, "stdin", payload=safe) == 0),
        ("synthetic credential", scan(scanner, "stdin", payload=canary) == 1),
        ("inline suppression denied", scan(scanner, "stdin", payload=canary + b" # gitleaks:allow") == 1),
        ("missing scanner denied", scan(scanner.parent / "missing-scanner", "stdin", payload=safe) == 2),
    ]
    for label, passed in cases:
        print(f"{label}: {'PASS' if passed else 'FAIL'}")
    return all(passed for _, passed in cases)


class SafeArgumentParser(argparse.ArgumentParser):
    def error(self, message):
        # argparse's default error can echo arbitrary user-supplied arguments.
        self.exit(2, "security check: BLOCKED (invalid arguments)\n")


def main():
    parser = SafeArgumentParser(prog="security_scan.py", description=__doc__)
    parser.add_argument("--scanner", required=True, type=Path)
    parser.add_argument("--self-test", action="store_true")
    parser.add_argument("--repo", type=Path)
    args = parser.parse_args()
    try:
        # strict resolution rejects missing paths and symlink loops consistently
        # across Python versions, including Python 3.14's non-strict behavior.
        scanner = args.scanner.resolve(strict=True)
        if args.self_test:
            return 0 if self_test(scanner) else 1
        if args.repo is None:
            parser.error("--repo or --self-test is required")
        result = scan(scanner, "git", target=args.repo.resolve(strict=True))
    except (OSError, RuntimeError):
        print("security check: BLOCKED")
        return 1
    # Never echo scanner output, matches, metadata, or absolute paths.
    print("reachable Git history: " + ("PASS" if result == 0 else "BLOCKED"))
    return 0 if result == 0 else 1


if __name__ == "__main__":
    raise SystemExit(main())
