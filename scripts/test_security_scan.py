"""Synthetic offline regressions for sanitized scanner failures."""

from contextlib import redirect_stderr, redirect_stdout
from io import StringIO
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import security_scan


class SecurityScanTests(unittest.TestCase):
    def cli(self, *args):
        return subprocess.run(
            [sys.executable, str(Path(security_scan.__file__)), *map(str, args)],
            capture_output=True, text=True, timeout=10, check=False,
        )

    def test_scanner_and_repository_symlink_loops_are_sanitized(self):
        with tempfile.TemporaryDirectory() as scratch:
            loop = Path(scratch) / "synthetic-loop"
            loop.symlink_to(loop.name)
            scanner = Path(scratch) / "scanner"
            scanner.write_text("#!/bin/sh\nexit 0\n")
            scanner.chmod(0o700)
            cases = [
                ("--scanner", loop, "--repo", scratch),
                ("--scanner", scanner, "--repo", loop),
                ("--scanner", Path(scratch) / "missing", "--repo", scratch),
                ("--scanner", scanner, "--repo", Path(scratch) / "missing"),
            ]
            for args in cases:
                with self.subTest(case=args[0]):
                    result = self.cli(*args)
                    self.assertEqual(result.returncode, 1)
                    self.assertEqual(result.stdout, "security check: BLOCKED\n")
                    self.assertEqual(result.stderr, "")

    def test_temporary_storage_setup_and_cleanup_errors_are_sanitized(self):
        for error_on_exit in [False, True]:
            with self.subTest(cleanup=error_on_exit):
                out, err = StringIO(), StringIO()
                with patch.object(security_scan.tempfile, "TemporaryDirectory") as temp:
                    context = temp.return_value
                    failure = PermissionError("/synthetic/private/storage")
                    if error_on_exit:
                        context.__enter__.return_value = "/synthetic/workspace"
                        context.__exit__.side_effect = failure
                    else:
                        context.__enter__.side_effect = failure
                    with patch.object(security_scan.subprocess, "run") as run:
                        run.return_value.returncode = 0
                        with redirect_stdout(out), redirect_stderr(err):
                            result = security_scan.scan(Path("/synthetic/scanner"), "stdin", payload=b"safe")
                self.assertEqual(result, 2)
                self.assertEqual(out.getvalue() + err.getvalue(), "")

    def test_timeout_and_process_errors_are_denied_without_output(self):
        failures = [
            FileNotFoundError("/synthetic/private/scanner"),
            subprocess.TimeoutExpired(["/synthetic/private/scanner"], 1, output=b"synthetic-private-output"),
        ]
        for failure in failures:
            with self.subTest(kind=type(failure).__name__):
                out, err = StringIO(), StringIO()
                with patch.object(security_scan.subprocess, "run", side_effect=failure):
                    with redirect_stdout(out), redirect_stderr(err):
                        result = security_scan.scan(Path("/synthetic/scanner"), "stdin", payload=b"safe")
                self.assertEqual(result, 2)
                self.assertEqual(out.getvalue() + err.getvalue(), "")

    def test_invalid_arguments_are_not_echoed(self):
        result = self.cli("--unknown", "/synthetic/private/argument")
        self.assertEqual(result.returncode, 2)
        self.assertEqual(result.stdout, "")
        self.assertEqual(result.stderr, "security check: BLOCKED (invalid arguments)\n")


if __name__ == "__main__":
    unittest.main()
